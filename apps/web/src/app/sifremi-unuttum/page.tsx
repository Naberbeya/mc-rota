"use client";

import Link from "next/link";
import { useState } from "react";
import { errorText, supabase } from "@/lib/supabase";

export default function ForgotPage() {
  const [email, setEmail] = useState("");
  const [sent, setSent] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const { error } = await supabase().auth.resetPasswordForEmail(email, {
      redirectTo: `${location.origin}/sifre-yenile`,
    });
    setBusy(false);
    // Güvenlik gereği adres kayıtlı olmasa da aynı mesaj gösterilir.
    if (error) setError(errorText(error));
    else setSent(true);
  }

  return (
    <section className="card narrow" aria-labelledby="forgot-h">
      <h1 id="forgot-h">Şifremi unuttum</h1>
      {sent ? (
        <>
          <p className="muted">
            <b>{email}</b> adresine kayıtlı bir hesap varsa şifre yenileme bağlantısı gönderdik. Gelen kutunu (ve spam
            klasörünü) kontrol et.
          </p>
          <Link href="/giris">Girişe dön</Link>
        </>
      ) : (
        <form className="stack" onSubmit={submit}>
          <p className="muted" style={{ margin: 0 }}>
            Hesabının e-posta adresini yaz, sana yeni şifre belirleme bağlantısı gönderelim.
          </p>
          <label>
            E-posta
            <input type="email" value={email} onChange={(e) => setEmail(e.target.value.trim())} required autoComplete="email" />
          </label>
          {error && (
            <p className="bad" role="alert" style={{ margin: 0 }}>
              {error}
            </p>
          )}
          <button className="button primary" disabled={busy}>
            Bağlantı gönder
          </button>
          <Link href="/giris" className="center small">
            Girişe dön
          </Link>
        </form>
      )}
    </section>
  );
}
