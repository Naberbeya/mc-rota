"use client";

import type { User } from "@supabase/supabase-js";
import { useRouter } from "next/navigation";
import { useEffect, useState } from "react";
import { PasswordInput } from "@/components/PasswordInput";
import { errorText, supabase } from "@/lib/supabase";
import { useSession } from "@/lib/useSession";

type Msg = { ok: boolean; text: string } | null;

function Feedback({ msg }: { msg: Msg }) {
  if (!msg) return null;
  return (
    <p className={msg.ok ? "good" : "bad"} role={msg.ok ? "status" : "alert"} style={{ margin: 0 }}>
      {msg.text}
    </p>
  );
}

// Hesap silinirken/çıkış yapılırken oturumun düşmesi otomatik girişe yönlendirmesin.
const leaving = { current: false };

export default function AccountPage() {
  const session = useSession();
  const router = useRouter();
  const [username, setUsername] = useState("");
  const [user, setUser] = useState<User | null>(null);

  useEffect(() => {
    // Hesap silinirken ya da çıkış yapılırken yönlendirmeyi o işlem yapar.
    if (session === null && !leaving.current) {
      sessionStorage.setItem("mcrota.after-login", "/hesap");
      router.replace("/giris");
    }
    if (!session) return;
    // Oturumdaki kullanıcı bilgisi eski olabilir (ör. e-posta değişikliği onaylandıktan sonra); sunucudan taze al.
    supabase()
      .auth.getUser()
      .then(({ data }) => setUser(data.user));
    supabase()
      .from("profiles")
      .select("username")
      .eq("id", session.user.id)
      .single()
      .then(({ data }) => setUsername(data?.username ?? ""));
  }, [session, router]);

  if (!session || !user) return null;

  return (
    <>
      <h1>Hesabım</h1>
      <section className="card" aria-labelledby="info-h">
        <h2 id="info-h">Bilgilerim</h2>
        <dl className="facts">
          <div>
            <dt>Kullanıcı adı</dt>
            <dd>{username}</dd>
          </div>
          <div>
            <dt>E-posta</dt>
            <dd data-testid="account-email">{user.email}</dd>
          </div>
          <div>
            <dt>Üyelik tarihi</dt>
            <dd>{new Date(user.created_at).toLocaleDateString("tr-TR")}</dd>
          </div>
        </dl>
        {user.new_email && (
          <p className="notice info">
            <b>{user.new_email}</b> adresine geçiş onay bekliyor. Hem eski hem yeni adrese gelen bağlantıya tıkla.
          </p>
        )}
        <p className="muted small" style={{ marginTop: 12 }}>
          Kullanıcı adı değiştirilemez; arkadaşların seni bu adla bulur.
        </p>
      </section>
      <ChangePassword email={user.email ?? ""} />
      <ChangeEmail />
      <Sessions />
      <DeleteAccount username={username} />
    </>
  );
}

function ChangePassword({ email }: { email: string }) {
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [next2, setNext2] = useState("");
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<Msg>(null);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setMsg(null);
    if (next !== next2) return setMsg({ ok: false, text: "Yeni şifreler aynı değil." });
    setBusy(true);
    const auth = supabase().auth;
    // Mevcut şifre doğrulanmadan şifre değiştirilmez (açık bırakılmış oturuma karşı).
    const check = await auth.signInWithPassword({ email, password: current });
    if (check.error) {
      setBusy(false);
      return setMsg({ ok: false, text: "Mevcut şifre hatalı." });
    }
    const { error } = await auth.updateUser({ password: next });
    setBusy(false);
    if (error) return setMsg({ ok: false, text: errorText(error) });
    setCurrent("");
    setNext("");
    setNext2("");
    setMsg({ ok: true, text: "Şifren değiştirildi." });
  }

  return (
    <section className="card" aria-labelledby="pw-h">
      <h2 id="pw-h">Şifre değiştir</h2>
      <form className="stack" onSubmit={submit} style={{ maxWidth: 420 }}>
        <PasswordInput label="Mevcut şifre" value={current} onChange={setCurrent} autoComplete="current-password" />
        <PasswordInput label="Yeni şifre" value={next} onChange={setNext} autoComplete="new-password" />
        <PasswordInput label="Yeni şifre (tekrar)" value={next2} onChange={setNext2} autoComplete="new-password" />
        <Feedback msg={msg} />
        <button className="button primary" disabled={busy}>
          Şifreyi değiştir
        </button>
      </form>
    </section>
  );
}

function ChangeEmail() {
  const [email, setEmail] = useState("");
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<Msg>(null);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setMsg(null);
    const { error } = await supabase().auth.updateUser({ email }, { emailRedirectTo: `${location.origin}/hesap` });
    setBusy(false);
    if (error) return setMsg({ ok: false, text: errorText(error) });
    setMsg({
      ok: true,
      text: "Onay bağlantıları hem eski hem yeni adresine gönderildi. İkisine de tıklayınca e-postan değişir.",
    });
  }

  return (
    <section className="card" aria-labelledby="mail-h">
      <h2 id="mail-h">E-posta değiştir</h2>
      <form className="stack" onSubmit={submit} style={{ maxWidth: 420 }}>
        <label>
          Yeni e-posta
          <input type="email" value={email} onChange={(e) => setEmail(e.target.value.trim())} required autoComplete="email" />
        </label>
        <Feedback msg={msg} />
        <button className="button primary" disabled={busy}>
          E-postayı değiştir
        </button>
      </form>
    </section>
  );
}

function Sessions() {
  const router = useRouter();
  return (
    <section className="card" aria-labelledby="sess-h">
      <h2 id="sess-h">Oturumlar</h2>
      <p className="muted">
        Başka bir bilgisayarda açık unuttuysan tüm cihazlardan çıkış yapabilirsin. Bilgisayarındaki MC Rota uygulamasına
        da yeniden giriş yapman gerekir.
      </p>
      <button
        className="button"
        onClick={async () => {
          leaving.current = true;
          await supabase().auth.signOut({ scope: "global" });
          router.push("/giris");
        }}
      >
        Tüm cihazlardan çıkış yap
      </button>
    </section>
  );
}

function DeleteAccount({ username }: { username: string }) {
  const router = useRouter();
  const [confirm, setConfirm] = useState("");
  const [msg, setMsg] = useState<Msg>(null);
  const [busy, setBusy] = useState(false);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setMsg(null);
    const db = supabase();
    const { error } = await db.rpc("delete_my_account");
    if (error) {
      setBusy(false);
      return setMsg({ ok: false, text: errorText(error) });
    }
    leaving.current = true;
    await db.auth.signOut({ scope: "local" });
    router.replace("/giris?silindi=1");
  }

  return (
    <section className="card" aria-labelledby="del-h">
      <h2 id="del-h" className="bad">
        Hesabı sil
      </h2>
      <p className="muted">
        Hesabın, sahibi olduğun sunucular (sürüm geçmişi dahil) ve bağlı bilgisayar kayıtların kalıcı olarak silinir.
        Arkadaşlarının sunucularından da çıkarılırsın. Bu işlem geri alınamaz.
      </p>
      <form className="stack" onSubmit={submit} style={{ maxWidth: 420 }}>
        <label>
          Onaylamak için kullanıcı adını yaz: <code>{username}</code>
          <input value={confirm} onChange={(e) => setConfirm(e.target.value)} autoComplete="off" />
        </label>
        <Feedback msg={msg} />
        <button className="button danger" disabled={busy || !username || confirm !== username}>
          Hesabımı kalıcı olarak sil
        </button>
      </form>
    </section>
  );
}
