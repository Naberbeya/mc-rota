"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect } from "react";
import { useSession } from "@/lib/useSession";

export default function Home() {
  const session = useSession();
  const router = useRouter();
  useEffect(() => {
    if (session) router.replace("/sunucular");
  }, [session, router]);

  return (
    <>
      <section className="hero">
        <h1>Ücretsiz Minecraft sunucusu. Senin bilgisayarında.</h1>
        <p>
          Sunucunu oluştur, arkadaşlarını ekle ve <b>Başlat</b>&apos;a bas. Sunucu, başlatan kişinin bilgisayarında
          çalışır; dünya da sıradaki kişiye kendiliğinden geçer. Kiralık sunucu yok, ücret yok, bekleme sırası yok.
        </p>
        <Link className="button primary" href="/giris?kayit=1">
          Hemen başla
        </Link>
      </section>
      <div className="features">
        <div className="card">
          <span className="step-num">1</span>
          <h3>Sunucunu oluştur</h3>
          <p className="muted">Bir isim ver. Sürüm ve modları istediğin zaman seçersin.</p>
        </div>
        <div className="card">
          <span className="step-num">2</span>
          <h3>Bilgisayarını bağla</h3>
          <p className="muted">MC Rota uygulamasını indir, aç ve hesabınla bağla. Bir kez yapılır.</p>
        </div>
        <div className="card">
          <span className="step-num">3</span>
          <h3>Başlat ve oyna</h3>
          <p className="muted">Çıkan adresi arkadaşlarına ver. Bitince Durdur&apos;a bas, dünya kaydedilir.</p>
        </div>
      </div>
    </>
  );
}
