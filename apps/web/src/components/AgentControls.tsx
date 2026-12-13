"use client";

import { useState } from "react";
import { sendCommand, watchCommand } from "@/lib/commands";
import { errorText } from "@/lib/supabase";

type Msg = { ok: boolean; text: string } | null;

/** Önerilen bellek: 1 GB işletim sistemine kalır, en çok 4 GB önerilir. */
function suggestedGB(totalMB: number) {
  return Math.max(1, Math.min(4, Math.floor((totalMB - 1024) / 2 / 1024)));
}

/**
 * Bu tarayıcıyla eşlenmiş, açık bilgisayarın bellek/disk sınırı ve "MC Rota'yı kapat".
 * Komutlar bu tarayıcıdaki eşleştirme anahtarıyla imzalanır; uygulama imzayı doğrular.
 */
export function AgentControls({
  agentId,
  online,
  ramMB,
  diskMB,
  totalRAMMB,
  onChanged,
}: {
  agentId: string;
  /** Kapalı bilgisayara komut gönderilmez; yalnızca son işlemin sonucu kalır. */
  online: boolean;
  ramMB: number;
  diskMB: number;
  totalRAMMB: number;
  onChanged: () => void;
}) {
  const maxGB = Math.max(1, Math.floor((totalRAMMB || ramMB + 1024) / 1024) - 1);
  const [ramGB, setRamGB] = useState(Math.max(1, Math.round(ramMB / 1024)));
  const [diskGB, setDiskGB] = useState(Math.max(1, Math.round(diskMB / 1024)));
  const [busy, setBusy] = useState<"settings" | "quit" | null>(null);
  const [msg, setMsg] = useState<Msg>(null);

  async function run(kind: "settings" | "quit", arg?: string) {
    setBusy(kind);
    setMsg(null);
    try {
      const id = await sendCommand({ agentId, groupId: null, kind, allowOld: false, arg });
      watchCommand(id, (status, result) => {
        if (status === "pending" || status === "accepted") return;
        setBusy(null);
        if (status === "done") {
          setMsg({ ok: true, text: kind === "quit" ? "MC Rota kapatıldı." : "Kaydedildi. Yeni sınırlar bir sonraki başlatmada geçerli." });
          onChanged();
        } else {
          setMsg({ ok: false, text: `Olmadı: ${result ?? "bilinmeyen hata"}` });
        }
      });
    } catch (e) {
      setBusy(null);
      setMsg({ ok: false, text: errorText(e as Error) });
    }
  }

  const feedback = msg && (
    <p className={msg.ok ? "good" : "bad"} role={msg.ok ? "status" : "alert"} style={{ margin: 0 }}>
      {msg.text}
    </p>
  );
  if (!online) return feedback ? <div style={{ width: "100%" }}>{feedback}</div> : null;

  return (
    <div className="stack" style={{ width: "100%", marginTop: 8 }}>
      <form
        className="stack"
        style={{ maxWidth: 420 }}
        onSubmit={(e) => {
          e.preventDefault();
          void run("settings", `ram=${ramGB * 1024}&disk=${diskGB * 1024}`);
        }}
      >
        <label>
          Sunucuya ayrılacak bellek: {ramGB} GB
          <input
            type="range"
            min={1}
            max={maxGB}
            step={1}
            value={Math.min(ramGB, maxGB)}
            onChange={(e) => setRamGB(Number(e.target.value))}
          />
          <small className="muted">
            Önerilen: {suggestedGB(totalRAMMB || ramMB + 1024)} GB. 4 GB, 4–6 arkadaşlı modsuz bir sunucuya yeter; modlu
            sunucular daha fazlasını ister.
          </small>
        </label>
        <label>
          Disk sınırı (GB)
          <input
            type="number"
            min={1}
            max={2000}
            value={diskGB}
            onChange={(e) => setDiskGB(Math.max(1, Number(e.target.value)))}
          />
        </label>
        <button className="button" disabled={busy !== null}>
          {busy === "settings" ? "Kaydediliyor…" : "Sınırları kaydet"}
        </button>
      </form>
      <div>
        <button className="button ghost-danger" disabled={busy !== null} onClick={() => void run("quit")}>
          {busy === "quit" ? "Kapatılıyor…" : "MC Rota'yı kapat"}
        </button>
        <p className="small muted" style={{ margin: "6px 0 0" }}>
          Sunucu açıksa önce dünya kaydedilir. Uygulamayı yeniden açınca kaldığı yerden devam eder.
        </p>
      </div>
      {feedback}
    </div>
  );
}
