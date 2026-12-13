import { describe, expect, it } from "vitest";
import { anon, must, newUser, rpcError } from "./helpers";

describe("auth ve kullanıcı adı", () => {
  it("kayıtta kullanıcı adı profile yazılır, aynı ad ikinci kez alınamaz", async () => {
    const a = await newUser("auth");
    const me = await must(a.db.from("profiles").select("username").eq("id", a.id).single());
    expect(me.username).toBe(a.username);

    expect(await must(anon().rpc("username_available", { p_username: a.username }))).toBe(false);
    expect(await must(anon().rpc("username_available", { p_username: "bos_ad_xyz1" }))).toBe(true);

    const { error } = await anon().auth.signUp({
      email: `dup_${Date.now()}@test.local`,
      password: "pw-123456-abc",
      options: { data: { username: a.username } },
    });
    expect(error).not.toBeNull();
  });

  it("geçersiz kullanıcı adıyla kayıt reddedilir", async () => {
    const { error } = await anon().auth.signUp({
      email: `bad_${Date.now()}@test.local`,
      password: "pw-123456-abc",
      options: { data: { username: "Kötü Ad!" } },
    });
    expect(error).not.toBeNull();
  });

  it("kullanıcı listesi dökülmez: yabancı profiller görünmez", async () => {
    const a = await newUser("iso");
    const b = await newUser("iso");
    const rows = await must(a.db.from("profiles").select("id"));
    expect(rows.map((r) => r.id)).toEqual([a.id]);
    expect(rows.find((r) => r.id === b.id)).toBeUndefined();
  });
});

describe("grup ve davet akışı", () => {
  it("A grup kurar, B'yi kullanıcı adıyla davet eder; B kabul edene kadar grubu göremez", async () => {
    const a = await newUser("a");
    const b = await newUser("b");
    const groupId = await must(a.db.rpc("create_group", { p_name: "Hafta Sonu" }));

    const mine = await must(a.db.from("group_members").select("role, can_host").eq("group_id", groupId));
    expect(mine).toEqual([{ role: "owner", can_host: true }]);

    await must(a.db.rpc("invite_user", { p_group: groupId, p_username: b.username }));

    // B daveti görür ama grup verisini göremez.
    const invites = await must(b.db.rpc("my_pending_invites"));
    expect(invites).toHaveLength(1);
    expect(invites[0]).toMatchObject({ group_name: "Hafta Sonu", inviter_username: a.username });
    expect(await must(b.db.from("groups").select("id").eq("id", groupId))).toEqual([]);
    expect(await must(b.db.from("group_members").select("user_id").eq("group_id", groupId))).toEqual([]);
    expect(await must(b.db.from("server_profiles").select("group_id").eq("group_id", groupId))).toEqual([]);
    expect(await must(b.db.from("profiles").select("id").eq("id", a.id))).toEqual([]);

    await must(b.db.rpc("respond_invite", { p_invite: invites[0].invite_id, p_accept: true }));

    expect(await must(b.db.from("groups").select("name").eq("id", groupId))).toEqual([{ name: "Hafta Sonu" }]);
    const members = await must(a.db.from("group_members").select("user_id, role").eq("group_id", groupId));
    expect(members).toContainEqual({ user_id: b.id, role: "member" });
    expect(await must(b.db.rpc("my_pending_invites"))).toEqual([]);
  });

  it("davet reddedilirse üyelik oluşmaz; olmayan kullanıcı adı ve üye olmayan davetçi reddedilir", async () => {
    const a = await newUser("a");
    const b = await newUser("b");
    const c = await newUser("c");
    const g = await must(a.db.rpc("create_group", { p_name: "Grup" }));

    expect(await rpcError(a.db, "invite_user", { p_group: g, p_username: "yok_boyle_biri" })).toBe("user_not_found");
    // Kısmi eşleşme çalışmaz.
    expect(await rpcError(a.db, "invite_user", { p_group: g, p_username: b.username.slice(0, -1) })).toBe(
      "user_not_found",
    );
    expect(await rpcError(c.db, "invite_user", { p_group: g, p_username: b.username })).toBe("forbidden");

    await must(a.db.rpc("invite_user", { p_group: g, p_username: b.username }));
    expect(await rpcError(a.db, "invite_user", { p_group: g, p_username: b.username })).toBe("already_invited");

    const [inv] = await must(b.db.rpc("my_pending_invites"));
    // Başkası B'nin davetini kabul edemez.
    expect(await rpcError(c.db, "respond_invite", { p_invite: inv.invite_id, p_accept: true })).toBe(
      "invite_not_found",
    );
    await must(b.db.rpc("respond_invite", { p_invite: inv.invite_id, p_accept: false }));
    expect(await must(b.db.from("groups").select("id").eq("id", g))).toEqual([]);
  });

  it("yönetici daveti iptal edebilir; iptal edilen davet kabul edilemez", async () => {
    const a = await newUser("a");
    const b = await newUser("b");
    const g = await must(a.db.rpc("create_group", { p_name: "Grup" }));
    const inviteId = await must(a.db.rpc("invite_user", { p_group: g, p_username: b.username }));
    await must(a.db.rpc("cancel_invite", { p_invite: inviteId }));
    expect(await must(b.db.rpc("my_pending_invites"))).toEqual([]);
    expect(await rpcError(b.db, "respond_invite", { p_invite: inviteId, p_accept: true })).toBe("invite_not_found");
  });

  it("roller ve sunucu açma yetkisi", async () => {
    const owner = await newUser("o");
    const adm = await newUser("adm");
    const mem = await newUser("m");
    const g = await must(owner.db.rpc("create_group", { p_name: "Roller" }));
    for (const u of [adm, mem]) {
      await must(owner.db.rpc("invite_user", { p_group: g, p_username: u.username }));
      const [inv] = await must(u.db.rpc("my_pending_invites"));
      await must(u.db.rpc("respond_invite", { p_invite: inv.invite_id, p_accept: true }));
    }

    // Üye rol veremez, yetki veremez, davet atamaz, profili değiştiremez.
    expect(await rpcError(mem.db, "set_member_role", { p_group: g, p_user: adm.id, p_role: "admin" })).toBe(
      "forbidden",
    );
    expect(await rpcError(mem.db, "set_can_host", { p_group: g, p_user: mem.id, p_can_host: true })).toBe(
      "forbidden",
    );
    const upd = await mem.db.from("server_profiles").update({ max_players: 50 }).eq("group_id", g).select();
    expect(upd.data).toEqual([]);

    // Yalnızca sahip yönetici atar.
    await must(owner.db.rpc("set_member_role", { p_group: g, p_user: adm.id, p_role: "admin" }));
    expect(await rpcError(adm.db, "set_member_role", { p_group: g, p_user: mem.id, p_role: "admin" })).toBe(
      "forbidden",
    );
    expect(await rpcError(owner.db, "set_member_role", { p_group: g, p_user: mem.id, p_role: "owner" })).toBe(
      "forbidden",
    );

    // Yönetici host yetkisi verir ve geri alır.
    expect(await must(mem.db.rpc("can_host", { p_group: g }))).toBe(false);
    await must(adm.db.rpc("set_can_host", { p_group: g, p_user: mem.id, p_can_host: true }));
    expect(await must(mem.db.rpc("can_host", { p_group: g }))).toBe(true);
    await must(adm.db.rpc("set_can_host", { p_group: g, p_user: mem.id, p_can_host: false }));
    expect(await must(mem.db.rpc("can_host", { p_group: g }))).toBe(false);

    // Yönetici profili düzenleyebilir.
    const ok = await must(adm.db.from("server_profiles").update({ max_players: 20 }).eq("group_id", g).select());
    expect(ok[0].max_players).toBe(20);

    // Yönetici sahibi ya da başka yöneticiyi çıkaramaz, üyeyi çıkarabilir.
    expect(await rpcError(adm.db, "remove_member", { p_group: g, p_user: owner.id })).toBe("cannot_remove_owner");
    await must(adm.db.rpc("remove_member", { p_group: g, p_user: mem.id }));
    expect(await must(mem.db.from("groups").select("id").eq("id", g))).toEqual([]);
  });

  it("doğrudan tablo yazma kapalı: üyelik ve grup yalnızca RPC ile değişir", async () => {
    const a = await newUser("a");
    const b = await newUser("b");
    const g = await must(a.db.rpc("create_group", { p_name: "Kilit" }));
    const ins = await b.db.from("group_members").insert({ group_id: g, user_id: b.id, role: "owner" });
    expect(ins.error).not.toBeNull();
    const upd = await a.db.from("group_members").update({ role: "admin" }).eq("group_id", g);
    expect(upd.error).not.toBeNull();
  });
});

describe("kapsam dışı", () => {
  it("şemada mesajlaşma tablosu ya da dosya deposu yok", async () => {
    const { data, error } = await anon().from("messages").select("*");
    expect(data).toBeNull();
    expect(error).not.toBeNull();
  });
});
