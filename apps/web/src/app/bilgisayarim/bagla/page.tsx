"use client";

import { LINK_CODE_RE, linkCodeHash, parsePairingCode, sealLink } from "@mc-rota/shared";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useState } from "react";
import { PasswordInput } from "@/components/PasswordInput";
import { SetupSteps } from "@/components/SetupSteps";
import { isOnline } from "@/lib/groupState";
import { savePairing } from "@/lib/pairing";
import { errorText, isolatedClient, supabase } from "@/lib/supabase";
import { useSession } from "@/lib/useSession";

// MC Rota uygulaması ilk açılışta bu sayfayı açar:
//   /bilgisayarim/bagla#c=<bağlantı kodu>&eslestir=<eşleştirme kodu>&ad=<bilgisayar adı>&ram=<toplam MB>
// Her şey adres parçasında (#) gelir: sunucuya ve günlüklere gitmez. Girişe gidip dönülürse
// kaybolmasın diye yalnızca bu sekmenin oturum belleğinde tutulur.
const STORE = "mcrota.link";
const WAIT_MS = 10 * 60_000;

interface LinkRequest {
  c: string;
  eslestir: string;
  ad: string;
  ram: number;
}

function readRequest(): LinkRequest | null {
  const h = new URLSearchParams(location.hash.slice(1));
  if (h.get("c")) {
    sessionStorage.setItem(
      STORE,
      JSON.stringify({ c: h.get("c"), eslestir: h.get("eslestir"), ad: h.get("ad"), ram: Number(h.get("ram")) }),
    );
    history.replaceState(null, "", location.pathname);
  }
  try {
    const r = JSON.parse(sessionStorage.getItem(STORE) ?? "null") as LinkRequest | null;
    if (!r || !LINK_CODE_RE.test(r.c)) return null;
    parsePairingCode(r.eslestir);
    return { ...r, ad: String(r.ad ?? "").slice(0, 40) || "Bu bilgisayar", ram: Number.isFinite(r.ram) ? r.ram : 0 };
  } catch {
    return null;
  }
}

/** Önerilen bellek: işletim sistemine en az 1 GB kalır, en çok 4 GB önerilir. */
const suggestedGB = (totalMB: number) => Math.max(1, Math.min(4, Math.floor((totalMB - 1024) / 2 / 1024)));

export default function LinkComputerPage() {
  const session = useSession();
  const router = useRouter();
  const [req, setReq] = useState<LinkRequest | null | undefined>(undefined);

  useEffect(() => {
    const r = readRequest();
    void Promise.resolve().then(() => setReq(r));
  }, []);

  useEffect(() => {
    if (session === null) {
      sessionStorage.setItem("mcrota.after-login", "/bilgisayarim/bagla");
      router.replace("/giris");
    }
  }, [session, router]);

  if (!session || req === undefined) return null;
  if (req === null) {
    return (
      <section className="card narrow" aria-labelledby="link-h">
        <h1 id="link-h">Bu bilgisayarı bağla</h1>
        <p className="muted">
          Bu sayfa MC Rota uygulaması açılınca kendiliğinden gelir. Uygulamayı indirip aç; gerisini site gösterir.
        </p>
        <SetupSteps />
      </section>
    );
  }
  return <LinkForm req={req} email={session.user.email ?? ""} userId={session.user.id} />;
}

function LinkForm({ req, email, userId }: { req: LinkRequest; email: string; userId: string }) {
  const maxGB = Math.max(1, Math.floor((req.ram || 4096) / 1024) - 1);
  const [password, setPassword] = useState("");
  const [ramGB, setRamGB] = useState(suggestedGB(req.ram || 4096));
  const [diskGB, setDiskGB] = useState(10);
  const [eula, setEula] = useState(false);
  const [autostart, setAutostart] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [phase, setPhase] = useState<"form" | "waiting" | "done" | "timeout">("form");
  const agentId = parsePairingCode(req.eslestir).agentId;

  useEffect(() => {
    if (phase !== "waiting") return;
    const started = Date.now();
    const t = setInterval(async () => {
      const { data } = await supabase().from("agents").select("last_seen").eq("id", agentId).maybeSingle();
      if (data && isOnline(data.last_seen)) {
        setPhase("done");
      } else if (Date.now() - started > WAIT_MS) {
        setPhase("timeout");
      }
    }, 2000);
    return () => clearInterval(t);
  }, [phase, agentId]);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!eula) return setError("Devam etmek için Minecraft EULA'sını kabul etmelisin.");
    setBusy(true);
    try {
      // Bu bilgisayar için ayrı bir oturum: tarayıcıdaki oturum etkilenmez, şifre uygulamaya gitmez.
      const { data, error: signInError } = await isolatedClient().auth.signInWithPassword({ email, password });
      if (signInError) throw signInError;
      if (data.user.id !== userId || !data.session) throw new Error("forbidden");
      const sealed = await sealLink(req.c, {
        v: 1,
        user_id: userId,
        refresh_token: data.session.refresh_token,
        ram_mb: ramGB * 1024,
        disk_mb: diskGB * 1024,
        autostart,
        eula: true,
      });
      const { error: rpcError } = await supabase().rpc("create_agent_link", {
        p_code_hash: await linkCodeHash(req.c),
        p_payload: sealed,
      });
      if (rpcError) throw rpcError;
      savePairing(req.eslestir);
      sessionStorage.removeItem(STORE);
      setPhase("waiting");
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }

  if (phase === "done") {
    return (
      <section className="card narrow center" aria-labelledby="link-h">
        <h1 id="link-h">Bilgisayarın bağlandı</h1>
        <p className="muted">
          <b>{req.ad}</b> artık sunucu açabilir. MC Rota menü çubuğunda (Windows&apos;ta sağ altta) çalışır; kapatmak
          için oradaki <b>Çık</b>&apos;ı kullan.
        </p>
        <Link className="button primary" href="/sunucular">
          Sunucularıma git
        </Link>
      </section>
    );
  }

  if (phase === "waiting" || phase === "timeout") {
    return (
      <section className="card narrow center" aria-labelledby="link-h">
        <h1 id="link-h">{phase === "waiting" ? "Bağlanıyor…" : "Uygulama bağlanmadı"}</h1>
        {phase === "waiting" ? (
          <p className="muted" role="status">
            MC Rota&apos;nın bağlanması bekleniyor. Uygulama açık kalsın; bu birkaç saniye sürer.
          </p>
        ) : (
          <p className="bad" role="alert">
            10 dakika içinde bağlanmadı. MC Rota&apos;yı kapatıp yeniden aç; site bu sayfayı tekrar açar.
          </p>
        )}
      </section>
    );
  }

  return (
    <section className="card narrow" aria-labelledby="link-h">
      <h1 id="link-h">Bu bilgisayarı bağla</h1>
      <p className="muted">
        <b>{req.ad}</b> bilgisayarındaki MC Rota uygulaması hesabına bağlanacak. Sunucuyu bu bilgisayarda açtığında
        bellek, işlemci ve disk buradan kullanılır.
      </p>
      <form className="stack" onSubmit={submit}>
        <p className="small muted" style={{ margin: 0 }}>
          Hesap: <b>{email}</b>
        </p>
        <PasswordInput
          label="Güvenlik için şifren"
          value={password}
          onChange={setPassword}
          autoComplete="current-password"
        />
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
            Bu bilgisayarda {Math.round((req.ram || 0) / 1024) || "?"} GB bellek var. Önerilen {suggestedGB(req.ram || 4096)}{" "}
            GB: 4–6 arkadaşlı modsuz bir sunucuya yeter, modlu sunucular daha fazlasını ister.
          </small>
        </label>
        <label>
          Disk sınırı (GB)
          <input type="number" min={1} max={2000} value={diskGB} onChange={(e) => setDiskGB(Math.max(1, Number(e.target.value)))} />
        </label>
        <label className="check">
          <input type="checkbox" checked={autostart} onChange={(e) => setAutostart(e.target.checked)} />
          <span>
            Bilgisayar açılınca MC Rota arka planda başlasın{" "}
            <small className="muted">(dünyanın kopyası arkadaşlarına sen oyunda değilken de ulaşır)</small>
          </span>
        </label>
        <label className="check">
          <input type="checkbox" checked={eula} onChange={(e) => setEula(e.target.checked)} />
          <span>
            <a href="https://www.minecraft.net/eula" target="_blank" rel="noreferrer">
              Minecraft EULA
            </a>
            &apos;sını kabul ediyorum
          </span>
        </label>
        {error && (
          <p className="bad" role="alert" style={{ margin: 0 }}>
            {error}
          </p>
        )}
        <button className="button primary" disabled={busy}>
          {busy ? "Bağlanıyor…" : "Bu bilgisayarı bağla"}
        </button>
      </form>
    </section>
  );
}
