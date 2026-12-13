"use client";

import { useRouter } from "next/navigation";
import { useCallback, useEffect, useState } from "react";
import { errorText, supabase } from "@/lib/supabase";
import { roleLabel } from "@/lib/labels";
import type { GroupCtx } from "./page";

export interface Member {
  user_id: string;
  role: "owner" | "admin" | "member";
  can_host: boolean;
  profiles: { username: string } | null;
}

interface PendingInvite {
  invite_id: string;
  invitee_username: string;
  created_at: string;
}

export function Access({ ctx }: { ctx: GroupCtx }) {
  const router = useRouter();
  const isAdmin = ctx.myRole !== "member";
  const [username, setUsername] = useState("");
  const [pending, setPending] = useState<PendingInvite[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const loadInvites = useCallback(async () => {
    if (!isAdmin) return;
    const { data } = await supabase().rpc("group_pending_invites", { p_group: ctx.groupId });
    setPending((data as PendingInvite[]) ?? []);
  }, [ctx.groupId, isAdmin]);

  useEffect(() => {
    void Promise.resolve().then(loadInvites);
  }, [loadInvites]);

  async function run(p: PromiseLike<{ error: unknown }>, ok?: string) {
    setError(null);
    setNotice(null);
    const { error } = await p;
    if (error) setError(errorText(error));
    else if (ok) setNotice(ok);
    await Promise.all([ctx.reload(), loadInvites()]);
  }

  const canRemove = (m: Member) =>
    m.role !== "owner" && m.user_id !== ctx.me && (ctx.myRole === "owner" || (ctx.myRole === "admin" && m.role === "member"));

  return (
    <section className="card" aria-labelledby="members-h">
      <h2 id="members-h">Erişim</h2>
      <p className="muted">
        Arkadaşlarını kullanıcı adlarıyla ekle. <b>Sunucuyu açabilir</b> işaretli olanlar sunucuyu kendi bilgisayarında
        başlatabilir; diğerleri yalnızca oynar.
      </p>
      <table className="table">
        <thead>
          <tr>
            <th>Kullanıcı</th>
            <th>Rol</th>
            <th>Sunucuyu açabilir</th>
            <th />
          </tr>
        </thead>
        <tbody>
          {ctx.members.map((m) => (
            <tr key={m.user_id}>
              <td>
                {m.profiles?.username}
                {m.user_id === ctx.me && <span className="muted"> (sen)</span>}
              </td>
              <td>
                {ctx.myRole === "owner" && m.role !== "owner" ? (
                  <select
                    aria-label={`${m.profiles?.username} rolü`}
                    value={m.role}
                    onChange={(e) =>
                      run(supabase().rpc("set_member_role", { p_group: ctx.groupId, p_user: m.user_id, p_role: e.target.value }))
                    }
                  >
                    <option value="admin">Yönetici</option>
                    <option value="member">Üye</option>
                  </select>
                ) : (
                  roleLabel(m.role)
                )}
              </td>
              <td>
                {m.role === "owner" ? (
                  "Evet"
                ) : isAdmin ? (
                  <input
                    type="checkbox"
                    aria-label={`${m.profiles?.username} sunucuyu açabilir`}
                    checked={m.can_host}
                    onChange={(e) =>
                      run(
                        supabase().rpc("set_can_host", {
                          p_group: ctx.groupId,
                          p_user: m.user_id,
                          p_can_host: e.target.checked,
                        }),
                      )
                    }
                  />
                ) : m.can_host ? (
                  "Evet"
                ) : (
                  "Hayır"
                )}
              </td>
              <td>
                {canRemove(m) && (
                  <button
                    className="button danger"
                    onClick={() =>
                      confirm(`${m.profiles?.username} sunucudan çıkarılsın mı?`) &&
                      run(supabase().rpc("remove_member", { p_group: ctx.groupId, p_user: m.user_id }))
                    }
                  >
                    Çıkar
                  </button>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>

      {isAdmin && (
        <>
          <form
            className="row"
            onSubmit={(e) => {
              e.preventDefault();
              run(
                supabase().rpc("invite_user", { p_group: ctx.groupId, p_username: username }),
                `${username} kullanıcısına davet gönderildi. Kabul edince listede görünür.`,
              ).then(() => setUsername(""));
            }}
          >
            <input
              aria-label="Davet edilecek kullanıcı adı"
              placeholder="Arkadaşının kullanıcı adı"
              value={username}
              onChange={(e) => setUsername(e.target.value.toLowerCase())}
              required
            />
            <button className="button primary">Arkadaş ekle</button>
          </form>
          {pending.length > 0 && (
            <>
              <h3 style={{ marginTop: 20 }}>Bekleyen davetler</h3>
              <ul className="list">
                {pending.map((p) => (
                  <li key={p.invite_id}>
                    <span>
                      {p.invitee_username}{" "}
                      <span className="muted">· {new Date(p.created_at).toLocaleString("tr-TR")}</span>
                    </span>
                    <button
                      className="button"
                      onClick={() => run(supabase().rpc("cancel_invite", { p_invite: p.invite_id }))}
                    >
                      İptal et
                    </button>
                  </li>
                ))}
              </ul>
            </>
          )}
        </>
      )}
      {ctx.myRole !== "owner" && (
        <button
          className="button danger"
          onClick={() =>
            confirm("Bu sunucudan ayrılmak istiyor musun?") &&
            run(supabase().rpc("remove_member", { p_group: ctx.groupId, p_user: ctx.me })).then(() =>
              router.push("/sunucular"),
            )
          }
        >
          Sunucudan ayrıl
        </button>
      )}
      {error && <p className="bad" role="alert">{error}</p>}
      {notice && <p className="good" role="status">{notice}</p>}
    </section>
  );
}
