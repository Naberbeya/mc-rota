"use client";

import Link from "next/link";
import { useCallback, useEffect, useRef, useState } from "react";
import { SetupSteps } from "@/components/SetupSteps";
import { sendCommand, watchCommand, type CommandStatus } from "@/lib/commands";
import { isOnline, latestAvailability, type GroupState } from "@/lib/groupState";
import { pairingKey } from "@/lib/pairing";
import { STATE_TEXT } from "@/lib/status";
import { errorText, supabase } from "@/lib/supabase";
import type { GroupCtx } from "./page";

const LOADER: Record<string, string> = { vanilla: "Vanilla", fabric: "Fabric", neoforge: "NeoForge", forge: "Forge" };

/** Sunucu açıkken loglardan çevrimiçi oyuncuları çıkarır. */
function usePlayers(groupId: string, since: string | null) {
  const [players, setPlayers] = useState<string[]>([]);
  useEffect(() => {
    if (!since) {
      void Promise.resolve().then(() => setPlayers([]));
      return;
    }
    const load = async () => {
      const { data } = await supabase()
        .from("server_logs")
        .select("line")
        .eq("group_id", groupId)
        .gte("created_at", since)
        .or("line.ilike.%joined the game%,line.ilike.%left the game%")
        .order("id");
      const on = new Set<string>();
      for (const { line } of data ?? []) {
        const m = /: (\S+) (joined|left) the game/.exec(line);
        if (m) {
          if (m[2] === "joined") on.add(m[1]);
          else on.delete(m[1]);
        }
      }
      setPlayers([...on]);
    };
    void load();
    const t = setInterval(load, 10_000);
    return () => clearInterval(t);
  }, [groupId, since]);
  return players;
}

export function Overview({ ctx, state, reload }: { ctx: GroupCtx; state: GroupState; reload: () => Promise<void> }) {
  const { lease, versions, myAgents } = state;
  const [profile, setProfile] = useState<{ mc_version: string; loader: string } | null>(null);
  const [cmd, setCmd] = useState<{ status: CommandStatus; result: string | null } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [allowOld, setAllowOld] = useState(false);
  const [dialog, setDialog] = useState(false);
  const [waitingStart, setWaitingStart] = useState(false);
  const stopWatch = useRef<(() => void) | null>(null);
  const players = usePlayers(ctx.groupId, lease?.state === "running" ? lease.acquired_at : null);

  useEffect(() => () => stopWatch.current?.(), []);
  useEffect(() => {
    supabase()
      .from("server_profiles")
      .select("mc_version, loader")
      .eq("group_id", ctx.groupId)
      .single()
      .then(({ data }) => setProfile(data));
  }, [ctx.groupId]);

  const paired = myAgents.filter((a) => pairingKey(a.id));
  const computer = paired.find((a) => isOnline(a.last_seen)) ?? paired[0];
  const ready = !!computer && isOnline(computer.last_seen);
  const avail = latestAvailability(
    versions,
    myAgents.map((a) => a.id),
  );
  const unavailable = avail.latest > 0 && !avail.mine && avail.onlineHolders.length === 0;
  const myLease = lease && myAgents.find((a) => a.id === lease.agent_id);
  const busy = cmd !== null && (cmd.status === "pending" || cmd.status === "accepted");
  const stateKey = lease?.state ?? "offline";

  const run = useCallback(
    async (kind: "start" | "stop", target: string) => {
      setError(null);
      setCmd({ status: "pending", result: null });
      stopWatch.current?.();
      try {
        const id = await sendCommand({ agentId: target, groupId: ctx.groupId, kind, allowOld: kind === "start" && allowOld });
        stopWatch.current = watchCommand(id, (status, result) => {
          setCmd({ status, result });
          if (status !== "pending" && status !== "accepted") void reload();
        });
      } catch (e) {
        setCmd(null);
        setError(errorText(e));
      }
    },
    [ctx.groupId, allowOld, reload],
  );

  // Uygulama açılmayı beklerken bilgisayar çevrimiçi olunca sunucuyu kendiliğinden başlat.
  useEffect(() => {
    if (waitingStart && ready && computer && !lease) {
      void Promise.resolve().then(() => {
        setWaitingStart(false);
        setDialog(false);
        void run("start", computer.id);
      });
    }
  }, [waitingStart, ready, computer, lease, run]);

  function onStart() {
    if (ready && computer) return void run("start", computer.id);
    sessionStorage.setItem("mcrota.return-to", `/sunucu/${ctx.groupId}`);
    setWaitingStart(true);
    setDialog(true);
  }

  let button: React.ReactNode = null;
  if (lease && myLease) {
    button = (
      <button
        className="big-button stop"
        disabled={busy || lease.state !== "running"}
        onClick={() => run("stop", lease.agent_id)}
      >
        {lease.state === "running" ? "Durdur" : STATE_TEXT[lease.state] + "…"}
      </button>
    );
  } else if (!lease) {
    button = (
      <button
        className="big-button"
        disabled={busy || !ctx.canHost || (unavailable && !allowOld)}
        onClick={onStart}
      >
        {busy ? "Başlatılıyor…" : "Başlat"}
      </button>
    );
  }

  return (
    <>
      <section className="card status-card" aria-labelledby="status-h">
        <h1 id="status-h" className="sr-only">
          {ctx.groupName}
        </h1>
        <div className={`big-status ${stateKey}`} data-testid="server-state">
          {STATE_TEXT[stateKey]}
        </div>
        {lease?.address ? (
          <>
            <div className="address-box">
              <span data-testid="server-address">{lease.address}</span>
              <button
                className="link"
                onClick={async () => {
                  await navigator.clipboard.writeText(lease.address!);
                  setCopied(true);
                  setTimeout(() => setCopied(false), 1500);
                }}
              >
                {copied ? "Kopyalandı" : "Kopyala"}
              </button>
            </div>
            <p className="muted small">Minecraft&apos;ta Çok Oyunculu → Sunucu Ekle → bu adresi yapıştır.</p>
          </>
        ) : lease ? (
          <p className="muted">{lease.profiles?.username} kullanıcısının bilgisayarında açılıyor. Bu birkaç dakika sürebilir.</p>
        ) : (
          <p className="muted">Sunucu kapalı. Başlat&apos;a bastığında senin bilgisayarında açılır.</p>
        )}

        {lease && !myLease && (
          <p className="muted">
            Sunucu şu an <b>{lease.profiles?.username}</b> kullanıcısının bilgisayarında çalışıyor. Yalnızca o durdurabilir.
          </p>
        )}

        {!lease && unavailable && (
          <div className="notice" role="note">
            En güncel dünya (sürüm {avail.latest}) {avail.holders.join(", ") || "artık sunucuda olmayan biri"}{" "}
            kullanıcısında ve o şu an çevrimdışı. Onun bilgisayarı açılınca dünya sana kendiliğinden gelir.
            {ctx.canHost && (
              <label className="row" style={{ marginTop: 8, fontWeight: 400 }}>
                <input type="checkbox" checked={allowOld} onChange={(e) => setAllowOld(e.target.checked)} />
                Beklemeden daha eski bir dünyayla başlat (son oynananlar bu oturumda olmaz)
              </label>
            )}
          </div>
        )}
        {!lease && !ctx.canHost && (
          <p className="notice info">Bu sunucuyu açma iznin yok. Sunucu sahibinden Erişim bölümünden izin isteyebilirsin.</p>
        )}

        {button}

        {cmd && cmd.status !== "done" && (
          <p
            className={cmd.status === "rejected" || cmd.status === "failed" ? "bad" : "muted"}
            role="status"
            style={{ marginTop: 16 }}
          >
            {cmd.status === "pending"
              ? "Bilgisayarına haber veriliyor…"
              : cmd.status === "accepted"
                ? "Sunucu hazırlanıyor… İlk açılışta indirmeler yüzünden birkaç dakika sürebilir."
                : `Olmadı: ${cmd.result ?? "bilinmeyen hata"}`}
          </p>
        )}
        {cmd?.status === "done" && (
          <p className="good" role="status" style={{ marginTop: 16 }}>
            {cmd.result?.startsWith("dünya") ? "Sunucu kapandı, dünya kaydedildi." : "Sunucu açıldı!"}
          </p>
        )}
        {error && (
          <p className="bad" role="alert">
            {error}
          </p>
        )}
      </section>

      <dl className="facts">
        <div>
          <dt>Oyuncular</dt>
          <dd>{lease?.state === "running" ? `${players.length}${players.length ? ": " + players.join(", ") : ""}` : "—"}</dd>
        </div>
        <div>
          <dt>Yazılım</dt>
          <dd>{profile ? `${LOADER[profile.loader]} ${profile.mc_version}` : "—"}</dd>
        </div>
        <div>
          <dt>Dünya</dt>
          <dd>{avail.latest === 0 ? "Yeni dünya" : `Sürüm ${avail.latest}`}</dd>
        </div>
        <div>
          <dt>Senin bilgisayarın</dt>
          <dd>
            {computer ? (
              <>
                <span className={ready ? "dot on" : "dot"} aria-hidden />
                {computer.name} · {ready ? "hazır" : "uygulama kapalı"}
              </>
            ) : (
              <Link href="/bilgisayarim">Bağlı değil</Link>
            )}
          </dd>
        </div>
      </dl>

      {dialog && (
        <div className="dialog-backdrop" role="dialog" aria-modal="true" aria-labelledby="dlg-h">
          <div className="dialog">
            {paired.length > 0 ? (
              <>
                <h2 id="dlg-h">MC Rota uygulamasını aç</h2>
                <p className="muted">
                  Sunucu senin bilgisayarında çalışır. Bilgisayarındaki <b>MC Rota</b> uygulamasını aç; açılır açılmaz
                  sunucu kendiliğinden başlayacak.
                </p>
                <p className="muted small">
                  <span className="spinner" style={{ borderColor: "#2fa34a44", borderTopColor: "#2fa34a" }} /> Uygulamanın
                  açılması bekleniyor…
                </p>
              </>
            ) : myAgents.length > 0 ? (
              <>
                <h2 id="dlg-h">Bu tarayıcıyı bilgisayarınla eşle</h2>
                <p className="muted">
                  Bilgisayarındaki <b>MC Rota</b> uygulamasını aç ve <b>Siteye git</b> düğmesine bas. Bu tarayıcı otomatik
                  eşlenir ve buraya dönersin.
                </p>
              </>
            ) : (
              <>
                <h2 id="dlg-h">Önce bilgisayarını bağla</h2>
                <p className="muted">Sunucu senin bilgisayarında çalışır. Bir kez şunları yap:</p>
                <SetupSteps />
              </>
            )}
            <button
              className="button block"
              style={{ marginTop: 18 }}
              onClick={() => {
                setDialog(false);
                setWaitingStart(false);
              }}
            >
              Kapat
            </button>
          </div>
        </div>
      )}
    </>
  );
}
