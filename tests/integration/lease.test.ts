import { describe, expect, it } from "vitest";
import { must, newUser, rpcError, type TestUser } from "./helpers";

const SHA = "a".repeat(64);

async function agentOf(u: TestUser, name = "pc") {
  const [row] = await must(u.db.from("agents").insert({ name }).select("id"));
  return row.id as string;
}

/** Sahip A, host yetkili üye B ve yetkisiz üye M ile bir grup. */
async function setup() {
  const a = await newUser("la");
  const b = await newUser("lb");
  const m = await newUser("lm");
  const g: string = await must(a.db.rpc("create_group", { p_name: "Lease" }));
  for (const u of [b, m]) {
    await must(a.db.rpc("invite_user", { p_group: g, p_username: u.username }));
    const [inv] = await must(u.db.rpc("my_pending_invites"));
    await must(u.db.rpc("respond_invite", { p_invite: inv.invite_id, p_accept: true }));
  }
  await must(a.db.rpc("set_can_host", { p_group: g, p_user: b.id, p_can_host: true }));
  return { a, b, m, g, agentA: await agentOf(a), agentB: await agentOf(b), agentM: await agentOf(m) };
}

const acquire = (u: TestUser, g: string, agent: string, base = 0, allowOld = false) =>
  u.db.rpc("acquire_lease", { p_group: g, p_agent: agent, p_base_version: base, p_allow_old: allowOld });

describe("lease: grupta tek host", () => {
  it("aynı anda iki başlatma denemesinden yalnızca biri kazanır", async () => {
    const { a, b, g, agentA, agentB } = await setup();
    const results = await Promise.all([acquire(a, g, agentA), acquire(b, g, agentB)]);
    const ok = results.filter((r) => !r.error);
    const held = results.filter((r) => r.error?.message === "lease_held");
    expect(ok).toHaveLength(1);
    expect(held).toHaveLength(1);
    const leases = await must(a.db.from("group_leases").select("agent_id").eq("group_id", g));
    expect(leases).toHaveLength(1);
  });

  it("host yetkisi olmayan üye ve başkasının ajanı lease alamaz", async () => {
    const { m, g, agentA, agentM } = await setup();
    expect((await acquire(m, g, agentM)).error?.message).toBe("forbidden");
    expect((await acquire(m, g, agentA)).error?.message).toBe("agent_not_found");
  });

  it("lease sahibi olmayan heartbeat atamaz, sürüm yayınlayamaz, lease bırakamaz", async () => {
    const { a, b, g, agentA } = await setup();
    const lease = await must(acquire(a, g, agentA));
    expect(await must(b.db.rpc("heartbeat_lease", { p_lease: lease.lease_id, p_state: "running", p_address: "x:1" }))).toBe(false);
    expect(await rpcError(b.db, "publish_version", { p_lease: lease.lease_id, p_sha256: SHA, p_size: 10 })).toBe(
      "lease_not_held",
    );
    await b.db.rpc("release_lease", { p_lease: lease.lease_id });
    expect(await must(a.db.from("group_leases").select("lease_id").eq("group_id", g))).toHaveLength(1);
    expect(await must(a.db.rpc("heartbeat_lease", { p_lease: lease.lease_id, p_state: "running", p_address: "1.2.3.4:25565" }))).toBe(true);
    const [row] = await must(b.db.from("group_leases").select("state, address").eq("group_id", g));
    expect(row).toEqual({ state: "running", address: "1.2.3.4:25565" });
  });

  it("en güncel sürüm olmadan başlatma reddedilir; açık onayla eski sürüm kabul edilir", async () => {
    const { a, b, g, agentA, agentB } = await setup();
    const lease = await must(acquire(a, g, agentA));
    expect(await must(a.db.rpc("publish_version", { p_lease: lease.lease_id, p_sha256: SHA, p_size: 10 }))).toBe(1);
    await must(a.db.rpc("release_lease", { p_lease: lease.lease_id }));

    expect((await acquire(b, g, agentB, 0)).error?.message).toBe("stale_version");
    expect((await acquire(b, g, agentB, 5)).error?.message).toBe("invalid_version");
    const old = await must(acquire(b, g, agentB, 0, true));
    expect(old.base_version).toBe(0);
    await must(b.db.rpc("release_lease", { p_lease: old.lease_id }));
    const cur = await must(acquire(b, g, agentB, 1));
    expect(cur.base_version).toBe(1);

    // Yayınlayanın kopyası otomatik kaydedilir.
    const [v] = await must(a.db.from("world_versions").select("version_no, world_replicas(agent_id)").eq("group_id", g));
    expect(v).toEqual({ version_no: 1, world_replicas: [{ agent_id: agentA }] });
  });
});

describe("RLS: grup dışındaki kullanıcı", () => {
  it("grubun verisini okuyamaz ve yazamaz", async () => {
    const { a, g, agentA } = await setup();
    const x = await newUser("lx");
    const agentX = await agentOf(x);
    const lease = await must(acquire(a, g, agentA));
    await must(a.db.rpc("publish_version", { p_lease: lease.lease_id, p_sha256: SHA, p_size: 10 }));
    await must(a.db.from("server_logs").insert({ group_id: g, lease_id: lease.lease_id, line: "gizli log" }));

    for (const table of ["groups", "group_members", "server_profiles", "world_versions", "group_leases", "server_logs"]) {
      const col = table === "groups" ? "id" : "group_id";
      expect(await must(x.db.from(table).select("*").eq(col, g)), table).toEqual([]);
    }
    expect(await must(x.db.from("agents").select("id").eq("id", agentA))).toEqual([]);
    expect(await must(x.db.from("world_replicas").select("*").eq("agent_id", agentA))).toEqual([]);

    // Yazma denemeleri.
    const upd = await x.db.from("server_profiles").update({ max_players: 99 }).eq("group_id", g).select();
    expect(upd.data ?? []).toEqual([]);
    const cmd = await x.db.from("agent_commands").insert({
      id: crypto.randomUUID(), agent_id: agentA, group_id: g, kind: "start", nonce: "0".repeat(32),
      issued_at_ms: Date.now(), signature: "0".repeat(64),
    });
    expect(cmd.error).not.toBeNull();
    const ownCmd = await x.db.from("agent_commands").insert({
      id: crypto.randomUUID(), agent_id: agentX, group_id: g, kind: "start", nonce: "0".repeat(32),
      issued_at_ms: Date.now(), signature: "0".repeat(64),
    });
    expect(ownCmd.error).not.toBeNull();
    const sig = await x.db.from("p2p_signals").insert({
      group_id: g, session_id: crypto.randomUUID(), from_agent: agentX, to_agent: agentA, kind: "offer",
      payload: { type: "offer", sdp: "v=0" },
    });
    expect(sig.error).not.toBeNull();
    const [ver] = await must(a.db.from("world_versions").select("id").eq("group_id", g));
    const rep = await x.db.from("world_replicas").insert({ version_id: ver.id, agent_id: agentX });
    expect(rep.error).not.toBeNull();
    const log = await x.db.from("server_logs").insert({ group_id: g, lease_id: lease.lease_id, line: "x" });
    expect(log.error).not.toBeNull();
    expect((await acquire(x, g, agentX)).error?.message).toBe("forbidden");
    expect(await must(x.db.rpc("agent_in_group", { p_agent: agentX, p_group: g }))).toBe(false);
  });

  it("üye başkasının ajanına komut gönderemez ve komutlarını göremez", async () => {
    const { a, b, g, agentA } = await setup();
    const id = crypto.randomUUID();
    await must(
      a.db.from("agent_commands").insert({
        id, agent_id: agentA, group_id: g, kind: "stop", nonce: "1".repeat(32), issued_at_ms: Date.now(),
        signature: "1".repeat(64),
      }),
    );
    expect(await must(b.db.from("agent_commands").select("id").eq("id", id))).toEqual([]);
    const bad = await b.db.from("agent_commands").insert({
      id: crypto.randomUUID(), agent_id: agentA, group_id: g, kind: "stop", nonce: "2".repeat(32),
      issued_at_ms: Date.now(), signature: "2".repeat(64),
    });
    expect(bad.error).not.toBeNull();
    // Komut türü yalnızca start/stop olabilir.
    const other = await a.db.from("agent_commands").insert({
      id: crypto.randomUUID(), agent_id: agentA, group_id: g, kind: "exec", nonce: "3".repeat(32),
      issued_at_ms: Date.now(), signature: "3".repeat(64),
    });
    expect(other.error).not.toBeNull();
  });

  it("bilgisayar komutları (settings/quit): yalnızca sahibi, grupsuz; ayar argümanı zorunlu", async () => {
    const { a, b, g, agentA } = await setup();
    const row = (over: Record<string, unknown>) => ({
      id: crypto.randomUUID(), agent_id: agentA, group_id: null, nonce: "4".repeat(32),
      issued_at_ms: Date.now(), signature: "4".repeat(64), ...over,
    });
    await must(a.db.from("agent_commands").insert(row({ kind: "settings", arg: "ram=2048&disk=10240" })));
    await must(a.db.from("agent_commands").insert(row({ kind: "quit" })));
    // Başka kullanıcı (aynı gruptaki üye bile) başkasının bilgisayarına ayar/kapatma gönderemez.
    expect((await b.db.from("agent_commands").insert(row({ kind: "quit" }))).error).not.toBeNull();
    expect((await b.db.from("agent_commands").insert(row({ kind: "settings", arg: "ram=1&disk=1" }))).error).not.toBeNull();
    // Bilgisayar komutu gruba, grup komutu grupsuz verilemez; ayar argümansız, kapatma argümanlı olamaz.
    expect((await a.db.from("agent_commands").insert(row({ kind: "quit", group_id: g }))).error).not.toBeNull();
    expect((await a.db.from("agent_commands").insert(row({ kind: "stop" }))).error).not.toBeNull();
    expect((await a.db.from("agent_commands").insert(row({ kind: "settings" }))).error).not.toBeNull();
    expect((await a.db.from("agent_commands").insert(row({ kind: "quit", arg: "x" }))).error).not.toBeNull();
  });

  it("ajan toplam belleğini bildirir; eski (3 argümanlı) çağrı toplam belleği silmez", async () => {
    const { a, agentA } = await setup();
    await must(a.db.rpc("agent_heartbeat", { p_agent: agentA, p_ram_mb: 2048, p_disk_mb: 4096, p_total_ram_mb: 16384 }));
    await must(a.db.rpc("agent_heartbeat", { p_agent: agentA, p_ram_mb: 3072, p_disk_mb: 4096 }));
    const [r] = await must(a.db.from("agents").select("ram_mb, total_ram_mb").eq("id", agentA));
    expect(r).toEqual({ ram_mb: 3072, total_ram_mb: 16384 });
  });

  it("ajan kendini çevrimdışı işaretleyebilir; başkasının ajanını işaretleyemez", async () => {
    const { a, b, agentA } = await setup();
    await must(a.db.rpc("agent_heartbeat", { p_agent: agentA, p_ram_mb: 1024, p_disk_mb: 2048 }));
    expect(await rpcError(b.db, "agent_offline", { p_agent: agentA })).toBe("agent_not_found");
    await must(a.db.rpc("agent_offline", { p_agent: agentA }));
    const [row] = await must(a.db.from("agents").select("last_seen").eq("id", agentA));
    expect(row.last_seen).toBeNull();
  });
});
