"use client";

import Link from "next/link";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import { Suspense, useCallback, useEffect, useState } from "react";
import { useGroupState } from "@/lib/groupState";
import { supabase } from "@/lib/supabase";
import { useSession } from "@/lib/useSession";
import { Access, type Member } from "./Access";
import { Console } from "./Console";
import { Mods } from "./Mods";
import { Overview } from "./Overview";
import { Settings } from "./Settings";
import { Worlds } from "./Worlds";

export interface GroupCtx {
  groupId: string;
  groupName: string;
  me: string;
  myRole: "owner" | "admin" | "member";
  canHost: boolean;
  members: Member[];
  reload: () => Promise<void>;
}

const TABS = [
  { key: "", label: "Sunucu" },
  { key: "konsol", label: "Konsol" },
  { key: "ayarlar", label: "Ayarlar" },
  { key: "modlar", label: "Modlar" },
  { key: "dunyalar", label: "Dünyalar" },
  { key: "erisim", label: "Erişim" },
] as const;

export default function ServerPage() {
  return (
    <Suspense>
      <ServerPageInner />
    </Suspense>
  );
}

function ServerPageInner() {
  const { id } = useParams<{ id: string }>();
  const tab = useSearchParams().get("s") ?? "";
  const session = useSession();
  const router = useRouter();
  const [data, setData] = useState<Omit<GroupCtx, "reload"> | null>(null);
  const [missing, setMissing] = useState(false);

  const load = useCallback(async () => {
    const db = supabase();
    const me = (await db.auth.getUser()).data.user?.id;
    const [g, m] = await Promise.all([
      db.from("groups").select("name").eq("id", id).maybeSingle(),
      db.from("group_members").select("user_id, role, can_host, profiles(username)").eq("group_id", id),
    ]);
    if (!g.data || !me) {
      setMissing(true);
      return;
    }
    const members = ((m.data ?? []) as unknown as Member[]).sort((a, b) => rank(a.role) - rank(b.role));
    const mine = members.find((x) => x.user_id === me);
    setData({
      groupId: id,
      groupName: g.data.name,
      me,
      myRole: (mine?.role ?? "member") as GroupCtx["myRole"],
      canHost: mine?.role === "owner" || !!mine?.can_host,
      members,
    });
  }, [id]);

  useEffect(() => {
    if (session === null) router.replace("/giris");
    if (!session) return;
    void Promise.resolve().then(load);
    const ch = supabase()
      .channel(`group-${id}-${crypto.randomUUID()}`)
      .on("postgres_changes", { event: "*", schema: "public", table: "group_members", filter: `group_id=eq.${id}` }, load)
      .subscribe();
    return () => {
      supabase().removeChannel(ch);
    };
  }, [session, router, id, load]);

  if (missing)
    return (
      <section className="card narrow">
        <p>Bu sunucu bulunamadı ya da erişimin yok.</p>
        <Link href="/sunucular">Sunucularıma dön</Link>
      </section>
    );
  if (!data) return null;
  return <ServerView ctx={{ ...data, reload: load }} tab={tab} />;
}

function ServerView({ ctx, tab }: { ctx: GroupCtx; tab: string }) {
  const { state, reload } = useGroupState(ctx.groupId, ctx.me);
  const current = TABS.find((t) => t.key === tab) ?? TABS[0];
  return (
    <div className="server-layout">
      <nav className="sidebar" aria-label="Sunucu menüsü">
        <Link href="/sunucular" className="back">
          ← Sunucularım
        </Link>
        <div className="server-name">{ctx.groupName}</div>
        {TABS.map((t) => (
          <Link
            key={t.key}
            href={t.key ? `/sunucu/${ctx.groupId}?s=${t.key}` : `/sunucu/${ctx.groupId}`}
            aria-current={t.key === current.key ? "page" : undefined}
          >
            {t.label}
          </Link>
        ))}
      </nav>
      <div>
        {state &&
          (current.key === "" ? (
            <Overview ctx={ctx} state={state} reload={reload} />
          ) : current.key === "konsol" ? (
            <Console ctx={ctx} state={state} />
          ) : current.key === "ayarlar" ? (
            <Settings ctx={ctx} />
          ) : current.key === "modlar" ? (
            <Mods ctx={ctx} latestVersion={state.versions[0]?.version_no ?? 0} />
          ) : current.key === "dunyalar" ? (
            <Worlds versions={state.versions} />
          ) : (
            <Access ctx={ctx} />
          ))}
      </div>
    </div>
  );
}

const rank = (r: string) => (r === "owner" ? 0 : r === "admin" ? 1 : 2);
