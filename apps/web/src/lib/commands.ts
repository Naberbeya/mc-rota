"use client";

import { hasArg, randomNonce, signCommand, type CommandKind } from "@mc-rota/shared";
import { pairingKey } from "./pairing";
import { supabase } from "./supabase";

export type CommandStatus = "pending" | "accepted" | "done" | "rejected" | "failed";

/**
 * Komutu bu tarayıcıdaki eşleştirme anahtarıyla imzalayıp kendi ajanına gönderir.
 * Backend anahtarı görmez; ajan imzayı doğrulamadan hiçbir şey yapmaz.
 */
export async function sendCommand(opts: {
  agentId: string;
  /** "settings" ve "quit" bilgisayarın kendisine verilir: null. */
  groupId: string | null;
  kind: CommandKind;
  allowOld: boolean;
  arg?: string;
}) {
  const key = pairingKey(opts.agentId);
  if (!key) throw new Error("not_paired");
  const fields = {
    id: crypto.randomUUID(),
    agentId: opts.agentId,
    groupId: opts.groupId ?? "",
    kind: opts.kind,
    allowOld: opts.allowOld,
    nonce: randomNonce(),
    issuedAtMs: Date.now(),
    arg: hasArg(opts.kind) ? opts.arg : undefined,
  };
  const signature = await signCommand(key, fields);
  const { error } = await supabase().from("agent_commands").insert({
    id: fields.id,
    agent_id: fields.agentId,
    group_id: opts.groupId,
    kind: fields.kind,
    allow_old: fields.allowOld,
    nonce: fields.nonce,
    issued_at_ms: fields.issuedAtMs,
    signature,
    arg: fields.arg ?? null,
  });
  if (error) throw error;
  return fields.id;
}

/** Komutun durumunu izler; sonuçlanınca (done/rejected/failed) durur. */
export function watchCommand(id: string, on: (status: CommandStatus, result: string | null) => void) {
  const db = supabase();
  let stopped = false;
  const check = async () => {
    const { data } = await db.from("agent_commands").select("status, result").eq("id", id).maybeSingle();
    if (!data || stopped) return;
    on(data.status, data.result);
    if (["done", "rejected", "failed"].includes(data.status)) stop();
  };
  const ch = db
    .channel(`cmd-${id}-${crypto.randomUUID()}`)
    .on("postgres_changes", { event: "UPDATE", schema: "public", table: "agent_commands", filter: `id=eq.${id}` }, check)
    .subscribe();
  const t = setInterval(check, 3000);
  function stop() {
    stopped = true;
    clearInterval(t);
    db.removeChannel(ch);
  }
  return stop;
}
