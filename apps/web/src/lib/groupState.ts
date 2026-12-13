"use client";

import { useCallback, useEffect, useState } from "react";
import { supabase } from "./supabase";

/** Panel ve ajan aynı eşiği kullanır: son 60 sn içinde görülen ajan çevrimiçidir. */
export const isOnline = (lastSeen: string | null | undefined) =>
  !!lastSeen && Date.now() - new Date(lastSeen).getTime() < 60_000;

export interface Lease {
  agent_id: string;
  user_id: string;
  state: "starting" | "running" | "stopping";
  address: string | null;
  base_version: number;
  acquired_at: string;
  profiles: { username: string } | null;
}

export interface Replica {
  agent_id: string;
  agents: { name: string; last_seen: string | null; owner_id: string; profiles: { username: string } | null } | null;
}

export interface Version {
  id: string;
  version_no: number;
  size_bytes: number;
  created_at: string;
  profiles: { username: string } | null;
  world_replicas: Replica[];
}

export interface MyAgent {
  id: string;
  name: string;
  last_seen: string | null;
}

export interface GroupState {
  lease: Lease | null;
  versions: Version[];
  myAgents: MyAgent[];
}

/** Lease, dünya sürümleri (ve kopyaların kimde olduğu) ile kendi ajanlarını canlı tutar. */
export function useGroupState(groupId: string, me: string) {
  const [state, setState] = useState<GroupState | null>(null);

  const load = useCallback(async () => {
    const db = supabase();
    const [l, v, a] = await Promise.all([
      db
        .from("group_leases")
        .select("agent_id, user_id, state, address, base_version, acquired_at, profiles(username)")
        .eq("group_id", groupId)
        .maybeSingle(),
      db
        .from("world_versions")
        .select(
          "id, version_no, size_bytes, created_at, profiles(username), world_replicas(agent_id, agents(name, last_seen, owner_id, profiles(username)))",
        )
        .eq("group_id", groupId)
        .order("version_no", { ascending: false })
        .limit(10),
      db.from("agents").select("id, name, last_seen").eq("owner_id", me).order("created_at"),
    ]);
    setState({
      lease: (l.data as unknown as Lease) ?? null,
      versions: (v.data as unknown as Version[]) ?? [],
      myAgents: (a.data as MyAgent[]) ?? [],
    });
  }, [groupId, me]);

  useEffect(() => {
    void Promise.resolve().then(load);
    const filter = `group_id=eq.${groupId}`;
    const ch = supabase()
      .channel(`state-${groupId}-${crypto.randomUUID()}`)
      .on("postgres_changes", { event: "*", schema: "public", table: "group_leases", filter }, load)
      .on("postgres_changes", { event: "*", schema: "public", table: "world_versions", filter }, load)
      .on("postgres_changes", { event: "*", schema: "public", table: "world_replicas" }, load)
      .subscribe();
    // Çevrimiçi durumu (last_seen) zamanla değiştiği için ayrıca yoklanır.
    const t = setInterval(load, 15_000);
    return () => {
      clearInterval(t);
      supabase().removeChannel(ch);
    };
  }, [groupId, load]);

  return { state, reload: load };
}

/** En güncel sürümün kopyası olan diğer üyeler: çevrimiçi olanlar ve tüm sahiplerin adları. */
export function latestAvailability(versions: Version[], myAgentIds: string[]) {
  const latest = versions[0];
  if (!latest) return { latest: 0, mine: true, onlineHolders: [] as string[], holders: [] as string[] };
  const reps = latest.world_replicas.filter((r) => r.agents);
  const mine = reps.some((r) => myAgentIds.includes(r.agent_id));
  const others = reps.filter((r) => !myAgentIds.includes(r.agent_id));
  const names = (rs: Replica[]) => [...new Set(rs.map((r) => r.agents!.profiles?.username ?? r.agents!.name))];
  return {
    latest: latest.version_no,
    mine,
    onlineHolders: names(others.filter((r) => isOnline(r.agents!.last_seen))),
    holders: names(others),
  };
}
