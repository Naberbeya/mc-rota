"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { PasswordInput } from "@/components/PasswordInput";
import { errorText, supabase } from "@/lib/supabase";
import { useSession } from "@/lib/useSession";

const USERNAME_RE = /^[a-z0-9_]{3,20}$/;

export default function LoginPage() {
  const session = useSession();
  const router = useRouter();
  const [mode, setMode] = useState<"login" | "signup">("login");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [password2, setPassword2] = useState("");
  const [username, setUsername] = useState("");
  const [available, setAvailable] = useState<boolean | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [unconfirmed, setUnconfirmed] = useState(false);
  const [sentTo, setSentTo] = useState<string | null>(null);
  const [info, setInfo] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (session) router.replace(sessionStorage.getItem("mcrota.after-login") ?? "/sunucular");
  }, [session, router]);

  useEffect(() => {
    const q = new URLSearchParams(location.search);
    void Promise.resolve().then(() => {
      if (q.has("kayit")) setMode("signup");
      if (q.has("yenilendi")) setInfo("Şifren değiştirildi. Yeni şifrenle giriş yapabilirsin.");
      if (q.has("silindi")) setInfo("Hesabın silindi.");
    });
  }, []);

  useEffect(() => {
    const t = setTimeout(async () => {
      if (mode !== "signup" || !USERNAME_RE.test(username)) {
        setAvailable(null);
        return;
      }
      const { data } = await supabase().rpc("username_available", { p_username: username });
      setAvailable(Boolean(data));
    }, 300);
    return () => clearTimeout(t);
  }, [mode, username]);

  function switchMode(m: "login" | "signup") {
    setMode(m);
    setError(null);
    setUnconfirmed(false);
    setInfo(null);
  }

  async function resend(to: string) {
    setError(null);
    const { error } = await supabase().auth.resend({
      type: "signup",
      email: to,
      options: { emailRedirectTo: `${location.origin}/sunucular` },
    });
    if (error) setError(errorText(error));
    else setInfo("Doğrulama e-postası yeniden gönderildi.");
  }

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    setInfo(null);
    setUnconfirmed(false);
    const auth = supabase().auth;
    if (mode === "signup") {
      if (password !== password2) return setError("Şifreler aynı değil.");
      if (available === false) return setError("Bu kullanıcı adı alınmış.");
      setBusy(true);
      const { error } = await auth.signUp({
        email,
        password,
        options: { data: { username }, emailRedirectTo: `${location.origin}/sunucular` },
      });
      setBusy(false);
      if (error) {
        return setError(error.message.includes("Database error") ? "Bu kullanıcı adı alınmış." : errorText(error));
      }
      return setSentTo(email);
    }
    setBusy(true);
    const { error } = await auth.signInWithPassword({ email, password });
    setBusy(false);
    if (error) {
      if (error.message === "Email not confirmed") setUnconfirmed(true);
      setError(errorText(error));
    }
  }

  if (sentTo) {
    return (
      <section className="card narrow center" aria-labelledby="sent-h">
        <h1 id="sent-h">E-postanı kontrol et</h1>
        <p className="muted">
          <b>{sentTo}</b> adresine bir doğrulama bağlantısı gönderdik. Bağlantıya tıklayınca hesabın açılır ve
          sunucularına yönlendirilirsin.
        </p>
        <p className="muted small">E-posta gelmediyse istenmeyen (spam) klasörüne bak.</p>
        <div className="stack" style={{ marginTop: 16 }}>
          <button className="button" onClick={() => resend(sentTo)}>
            E-postayı yeniden gönder
          </button>
          <button
            className="link"
            onClick={() => {
              setSentTo(null);
              switchMode("login");
            }}
          >
            Girişe dön
          </button>
        </div>
        {info && (
          <p className="good" role="status">
            {info}
          </p>
        )}
        {error && (
          <p className="bad" role="alert">
            {error}
          </p>
        )}
      </section>
    );
  }

  return (
    <section className="card narrow">
      <div className="tabs" role="tablist">
        <button role="tab" aria-selected={mode === "login"} onClick={() => switchMode("login")}>
          Giriş yap
        </button>
        <button role="tab" aria-selected={mode === "signup"} onClick={() => switchMode("signup")}>
          Kayıt ol
        </button>
      </div>
      {info && (
        <p className="notice info" role="status">
          {info}
        </p>
      )}
      <form onSubmit={submit} className="stack">
        {mode === "signup" && (
          <label>
            Kullanıcı adı
            <input
              name="username"
              value={username}
              onChange={(e) => setUsername(e.target.value.toLowerCase())}
              pattern="[a-z0-9_]{3,20}"
              required
              autoComplete="username"
            />
            <small className={available === false ? "bad" : available ? "good" : "muted"}>
              {available === false
                ? "Bu kullanıcı adı alınmış."
                : available
                  ? "Kullanılabilir."
                  : "3–20 karakter: küçük harf, rakam ve _. Arkadaşların seni bu adla ekler."}
            </small>
          </label>
        )}
        <label>
          E-posta
          <input
            name="email"
            type="email"
            value={email}
            onChange={(e) => setEmail(e.target.value.trim())}
            required
            autoComplete="email"
          />
        </label>
        <PasswordInput
          label="Şifre"
          name="password"
          value={password}
          onChange={setPassword}
          autoComplete={mode === "login" ? "current-password" : "new-password"}
        />
        {mode === "signup" && (
          <>
            <PasswordInput label="Şifre (tekrar)" value={password2} onChange={setPassword2} autoComplete="new-password" />
            <small className="muted">En az 8 karakter.</small>
          </>
        )}
        {error && (
          <p className="bad" role="alert" style={{ margin: 0 }}>
            {error}
          </p>
        )}
        {unconfirmed && (
          <button type="button" className="button" onClick={() => resend(email)}>
            Doğrulama e-postasını yeniden gönder
          </button>
        )}
        <button className="button primary" disabled={busy || (mode === "signup" && available === false)}>
          {mode === "login" ? "Giriş yap" : "Hesap oluştur"}
        </button>
        {mode === "login" && (
          <Link href="/sifremi-unuttum" className="center small">
            Şifremi unuttum
          </Link>
        )}
      </form>
    </section>
  );
}
