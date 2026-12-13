"use client";

import { useEffect, useRef, useState } from "react";
import { sendCommand, watchCommand } from "@/lib/commands";
import type { GroupState } from "@/lib/groupState";
import { pairingKey } from "@/lib/pairing";
import { errorText, supabase } from "@/lib/supabase";
import type { GroupCtx } from "./page";

interface Line {
  id: number;
  line: string;
}

/** Aternos'taki gibi konsol: canlı log ve (sunucuyu açan kişi için) komut satırı. */
export function Console({ ctx, state }: { ctx: GroupCtx; state: GroupState }) {
  const [lines, setLines] = useState<Line[]>([]);
  const [input, setInput] = useState("");
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const ref = useRef<HTMLPreElement>(null);
  const lease = state.lease;
  const mine = lease && state.myAgents.some((a) => a.id === lease.agent_id) && pairingKey(lease.agent_id);
  const canType = !!mine && lease?.state === "running";

  useEffect(() => {
    const db = supabase();
    db.from("server_logs")
      .select("id, line")
      .eq("group_id", ctx.groupId)
      .order("id", { ascending: false })
      .limit(300)
      .then(({ data }) => setLines(((data as Line[]) ?? []).reverse()));
    const ch = db
      .channel(`logs-${ctx.groupId}-${crypto.randomUUID()}`)
      .on(
        "postgres_changes",
        { event: "INSERT", schema: "public", table: "server_logs", filter: `group_id=eq.${ctx.groupId}` },
        (p) => setLines((prev) => [...prev, p.new as Line].slice(-500)),
      )
      .subscribe();
    return () => {
      db.removeChannel(ch);
    };
  }, [ctx.groupId]);

  useEffect(() => {
    const el = ref.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [lines]);

  async function send(e: React.FormEvent) {
    e.preventDefault();
    if (!lease || !input.trim()) return;
    const arg = input.trim().replace(/^\//, "");
    setInput("");
    setMsg(null);
    try {
      const id = await sendCommand({ agentId: lease.agent_id, groupId: ctx.groupId, kind: "console", allowOld: false, arg });
      watchCommand(id, (status, result) => {
        if (status === "rejected" || status === "failed") setMsg({ ok: false, text: result ?? "Komut çalıştırılamadı." });
      });
    } catch (err) {
      setMsg({ ok: false, text: errorText(err) });
    }
  }

  return (
    <section className="card" aria-labelledby="console-h">
      <h2 id="console-h">Konsol</h2>
      <pre className="log" ref={ref} data-testid="live-log">
        {lines.length === 0 ? "Henüz kayıt yok. Sunucu açılınca burada görünür." : lines.map((l) => l.line).join("\n")}
      </pre>
      <form className="console-input" onSubmit={send}>
        <input
          aria-label="Konsol komutu"
          placeholder={canType ? "Komut yaz, ör. op OyuncuAdın" : "Komutlar, sunucuyu açan kişinin tarayıcısından yazılır"}
          value={input}
          onChange={(e) => setInput(e.target.value)}
          disabled={!canType}
          maxLength={256}
        />
        <button className="button primary" disabled={!canType || !input.trim()}>
          Gönder
        </button>
      </form>
      {msg && (
        <p className={msg.ok ? "good" : "bad"} role="alert">
          {msg.text}
        </p>
      )}
      <p className="muted small" style={{ marginTop: 10 }}>
        Sık kullanılanlar: <code>op OyuncuAdı</code> (yönetici yap) · <code>whitelist add OyuncuAdı</code> ·{" "}
        <code>gamemode creative OyuncuAdı</code> · <code>time set day</code>
      </p>
    </section>
  );
}
