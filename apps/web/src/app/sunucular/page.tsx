"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useCallback, useEffect, useState } from "react";
import { StatusPill, type LeaseState } from "@/lib/status";
import { errorText, supabase } from "@/lib/supabase";
import { useSession } from "@/lib/useSession";

interface ServerRow {
  role: string;
  groups: {
    id: string;
    name: string;
    server_profiles: { mc_version: string; loader: string } | null;
    group_leases: { state: LeaseState; address: string | null } | null;
  } | null;
}

interface Invite {
  invite_id: string;
  group_name: string;
  inviter_username: string;
}

const LOADER: Record<string, string> = { vanilla: "Vanilla", fabric: "Fabric", neoforge: "NeoForge", forge: "Forge" };

export default function ServersPage() {
  const session = useSession();
  const router = useRouter();
  const [username, setUsername] = useState("");
  const [servers, setServers] = useState<ServerRow[] | null>(null);
  const [invites, setInvites] = useState<Invite[]>([]);
  const [name, setName] = useState("");
  const [creating, setCreating] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    const db = supabase();
    const uid = (await db.auth.getUser()).data.user?.id;
    if (!uid) return;
    const [p, g, i] = await Promise.all([
      db.from("profiles").select("username").eq("id", uid).single(),
      db
        .from("group_members")
        .select("role, groups(id, name, server_profiles(mc_version, loader), group_leases(state, address))")
        .eq("user_id", uid),
      db.rpc("my_pending_invites"),
    ]);
    setUsername(p.data?.username ?? "");
    setServers((g.data as unknown as ServerRow[]) ?? []);
    setInvites((i.data as Invite[]) ?? []);
  }, []);

  useEffect(() => {
    if (session === null) router.replace("/giris");
    if (!session) return;
    void Promise.resolve().then(load);
    const ch = supabase()
      .channel(`servers-${crypto.randomUUID()}`)
      .on("postgres_changes", { event: "*", schema: "public", table: "group_invites" }, load)
      .on("postgres_changes", { event: "*", schema: "public", table: "group_members" }, load)
      .on("postgres_changes", { event: "*", schema: "public", table: "group_leases" }, load)
      .subscribe();
    return () => {
      supabase().removeChannel(ch);
    };
  }, [session, router, load]);

  async function respond(id: string, accept: boolean) {
    setError(null);
    const { error } = await supabase().rpc("respond_invite", { p_invite: id, p_accept: accept });
    if (error) setError(errorText(error));
    await load();
  }

  async function create(e: React.FormEvent) {
    e.preventDefault();
    setCreating(true);
    setError(null);
    const { data, error } = await supabase().rpc("create_group", { p_name: name });
    setCreating(false);
    if (error) return setError(errorText(error));
    router.push(`/sunucu/${data}`);
  }

  if (!session || servers === null) return null;

  return (
    <>
      <h1>Sunucularım</h1>
      <p className="muted">
        Merhaba <b>{username}</b>. Arkadaşların seni <code>{username}</code> kullanıcı adıyla sunucularına ekleyebilir.
      </p>

      {invites.length > 0 && (
        <section className="card" aria-labelledby="inv-h">
          <h2 id="inv-h">Sunucu davetleri</h2>
          <ul className="list">
            {invites.map((inv) => (
              <li key={inv.invite_id}>
                <span>
                  <b>{inv.inviter_username}</b> seni <b>{inv.group_name}</b> sunucusuna davet etti.
                </span>
                <span className="row">
                  <button className="button primary" onClick={() => respond(inv.invite_id, true)}>
                    Katıl
                  </button>
                  <button className="button" onClick={() => respond(inv.invite_id, false)}>
                    Reddet
                  </button>
                </span>
              </li>
            ))}
          </ul>
        </section>
      )}

      <div className="servers">
        {servers.map(
          (s) =>
            s.groups && (
              <Link key={s.groups.id} href={`/sunucu/${s.groups.id}`} className="server-card">
                <h3>{s.groups.name}</h3>
                <StatusPill state={s.groups.group_leases?.state ?? null} />
                <p className="muted small" style={{ marginTop: 10 }}>
                  {s.groups.server_profiles
                    ? `${LOADER[s.groups.server_profiles.loader]} ${s.groups.server_profiles.mc_version}`
                    : ""}
                  {s.groups.group_leases?.address && ` · ${s.groups.group_leases.address}`}
                </p>
              </Link>
            ),
        )}
        <form className="server-card" onSubmit={create} aria-label="Yeni sunucu">
          <h3>Yeni sunucu oluştur</h3>
          <div className="stack">
            <input
              aria-label="Sunucu adı"
              placeholder="Sunucu adı"
              value={name}
              onChange={(e) => setName(e.target.value)}
              minLength={2}
              maxLength={40}
              required
            />
            <button className="button primary" disabled={creating}>
              Oluştur
            </button>
          </div>
        </form>
      </div>
      {error && (
        <p className="bad" role="alert">
          {error}
        </p>
      )}
    </>
  );
}
