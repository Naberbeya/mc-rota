"use client";

import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { supabase } from "@/lib/supabase";
import { useSession } from "@/lib/useSession";

export function Header() {
  const session = useSession();
  const router = useRouter();
  const path = usePathname();
  const cur = (p: string) => (path.startsWith(p) ? "page" : undefined);
  return (
    <header className="topbar">
      <Link href={session ? "/sunucular" : "/"} className="brand" aria-label="MC Rota">
        <span className="brand-mark" aria-hidden /> <span className="brand-text">MC Rota</span>
      </Link>
      <nav>
        {session ? (
          <>
            <Link href="/sunucular" aria-current={cur("/sunucu")}>
              Sunucularım
            </Link>
            <Link href="/bilgisayarim" aria-current={cur("/bilgisayarim")}>
              Bilgisayarım
            </Link>
            <Link href="/hesap" aria-current={cur("/hesap")}>
              Hesabım
            </Link>
            <button
              className="link"
              onClick={async () => {
                await supabase().auth.signOut();
                router.replace("/giris");
              }}
            >
              Çıkış
            </button>
          </>
        ) : session === null ? (
          <Link href="/giris">Giriş yap</Link>
        ) : null}
      </nav>
    </header>
  );
}
