"use client";

import { useRouter } from "next/navigation";
import { useCallback, useEffect, useState } from "react";
import { isOnline } from "@/lib/groupState";
import { forgetPairing, pairingKey, savePairing } from "@/lib/pairing";
import { supabase } from "@/lib/supabase";
import { useSession } from "@/lib/useSession";
import { SetupSteps } from "@/components/SetupSteps";
import { AgentControls } from "@/components/AgentControls";

interface Agent {
  id: string;
  name: string;
  platform: string;
  ram_mb: number;
  disk_mb: number;
  total_ram_mb: number;
  last_seen: string | null;
}

export default function ComputerPage() {
  const session = useSession();
  const router = useRouter();
  const [agents, setAgents] = useState<Agent[] | null>(null);
  const [justPaired, setJustPaired] = useState(false);
  const [, force] = useState(0);

  const load = useCallback(async () => {
    const db = supabase();
    const uid = (await db.auth.getUser()).data.user?.id;
    const { data } = await db.from("agents").select("*").eq("owner_id", uid).order("created_at");
    setAgents((data as Agent[]) ?? []);
  }, []);

  useEffect(() => {
    if (session === null) {
      // Uygulamadan gelindiyse girişten sonra buraya (eşleştirme koduyla) dön.
      sessionStorage.setItem("mcrota.after-login", "/bilgisayarim" + location.hash);
      router.replace("/giris");
    }
    if (!session) return;
    // MC Rota uygulaması "Siteye git" ile kodu adres parçasında (#eslestir=) gönderir.
    const m = /eslestir=([^&]+)/.exec(location.hash);
    if (m) {
      try {
        savePairing(decodeURIComponent(m[1]));
        void Promise.resolve().then(() => setJustPaired(true));
      } catch {
        // Bozuk kod: kullanıcı uygulamada yeniden "Siteye git"e basabilir.
      }
      history.replaceState(null, "", "/bilgisayarim");
      sessionStorage.removeItem("mcrota.after-login");
      const back = sessionStorage.getItem("mcrota.return-to");
      if (back) {
        sessionStorage.removeItem("mcrota.return-to");
        router.push(back);
        return;
      }
    }
    void Promise.resolve().then(load);
    const t = setInterval(load, 10_000);
    return () => clearInterval(t);
  }, [session, router, load]);

  if (!session || agents === null) return null;

  return (
    <>
      <h1>Bilgisayarım</h1>
      {justPaired && (
        <p className="notice info" role="status">
          Bilgisayarın bağlandı. Artık sunucu sayfasında <b>Başlat</b>&apos;a basabilirsin.
        </p>
      )}

      <section className="card" aria-labelledby="pcs-h">
        <h2 id="pcs-h">Bağlı bilgisayarlar</h2>
        {agents.length === 0 ? (
          <p className="muted">Henüz bilgisayar bağlamadın. Aşağıdaki adımlarla bir kez bağlaman yeterli.</p>
        ) : (
          <ul className="list">
            {agents.map((a) => (
              <li key={a.id}>
                <span>
                  <span className={isOnline(a.last_seen) ? "dot on" : "dot"} aria-hidden />
                  <b>{a.name}</b>{" "}
                  <span className="muted">
                    · {isOnline(a.last_seen) ? "açık" : "kapalı"} · {a.ram_mb} MB bellek · {Math.round(a.disk_mb / 1024)} GB
                    disk
                  </span>
                  {!pairingKey(a.id) && (
                    <div className="small muted">
                      Bu tarayıcıdan başlatmak için o bilgisayarda MC Rota uygulamasını açıp <b>Siteye git</b>&apos;e bas.
                    </div>
                  )}
                </span>
                {pairingKey(a.id) && (
                  <AgentControls
                    agentId={a.id}
                    online={isOnline(a.last_seen)}
                    ramMB={a.ram_mb}
                    diskMB={a.disk_mb}
                    totalRAMMB={a.total_ram_mb}
                    onChanged={load}
                  />
                )}
                {pairingKey(a.id) && (
                  <button
                    className="button ghost-danger"
                    onClick={() => {
                      forgetPairing(a.id);
                      force((n) => n + 1);
                    }}
                  >
                    Bu tarayıcıdan kaldır
                  </button>
                )}
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="card" aria-labelledby="setup-h">
        <h2 id="setup-h">Bilgisayar bağla</h2>
        <SetupSteps />
      </section>
    </>
  );
}
