"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useState } from "react";
import { PasswordInput } from "@/components/PasswordInput";
import { errorText, supabase } from "@/lib/supabase";

export default function ResetPage() {
  const router = useRouter();
  const [ready, setReady] = useState<boolean | null>(null);
  const [linkError, setLinkError] = useState<string | null>(null);
  const [password, setPassword] = useState("");
  const [password2, setPassword2] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const db = supabase();
    // E-postadaki bağlantı oturumu adres parçasında (#) getirir; supabase-js bunu kendisi işler.
    const hash = new URLSearchParams(location.hash.slice(1));
    if (hash.get("error")) {
      void Promise.resolve().then(() => {
        setLinkError("Bu bağlantı geçersiz ya da süresi dolmuş.");
        setReady(false);
      });
      return;
    }
    const { data } = db.auth.onAuthStateChange((event, session) => {
      if (event === "PASSWORD_RECOVERY" || session) setReady(true);
    });
    const t = setTimeout(async () => {
      const { data: s } = await db.auth.getSession();
      setReady(!!s.session);
    }, 1500);
    return () => {
      clearTimeout(t);
      data.subscription.unsubscribe();
    };
  }, []);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (password !== password2) return setError("Şifreler aynı değil.");
    setBusy(true);
    const db = supabase();
    const { error } = await db.auth.updateUser({ password });
    if (error) {
      setBusy(false);
      return setError(errorText(error));
    }
    // Güvenlik için diğer cihazlardaki oturumlar da kapatılır.
    await db.auth.signOut({ scope: "global" });
    router.replace("/giris?yenilendi=1");
  }

  return (
    <section className="card narrow" aria-labelledby="reset-h">
      <h1 id="reset-h">Yeni şifre belirle</h1>
      {ready === null ? (
        <p className="muted">Bağlantı kontrol ediliyor…</p>
      ) : !ready ? (
        <>
          <p className="bad">{linkError ?? "Bu bağlantı geçersiz ya da süresi dolmuş."}</p>
          <Link href="/sifremi-unuttum">Yeni bağlantı iste</Link>
        </>
      ) : (
        <form className="stack" onSubmit={submit}>
          <PasswordInput label="Yeni şifre" value={password} onChange={setPassword} autoComplete="new-password" />
          <PasswordInput label="Yeni şifre (tekrar)" value={password2} onChange={setPassword2} autoComplete="new-password" />
          <small className="muted">En az 8 karakter. Kaydedince tüm cihazlardan çıkış yapılır.</small>
          {error && (
            <p className="bad" role="alert" style={{ margin: 0 }}>
              {error}
            </p>
          )}
          <button className="button primary" disabled={busy}>
            Şifreyi kaydet
          </button>
        </form>
      )}
    </section>
  );
}
