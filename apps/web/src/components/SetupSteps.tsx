"use client";

import { DownloadButtons } from "./DownloadButtons";

export function SetupSteps() {
  return (
    <ol className="steps-list">
      <li>
        <div>
          <b>MC Rota uygulamasını indir</b>
          <DownloadButtons />
        </div>
      </li>
      <li>
        <div>
          <b>Uygulamayı aç</b>
          <p className="muted small" style={{ margin: "4px 0 0" }}>
            Bu site &quot;Bu bilgisayarı bağla&quot; sayfasıyla kendiliğinden açılır. Şifreni yaz, ne kadar bellek
            ayıracağını seç ve <b>Bu bilgisayarı bağla</b>&apos;ya bas. MC Rota sonra menü çubuğunda (Windows&apos;ta sağ
            altta) çalışır.
          </p>
        </div>
      </li>
      <li>
        <div>
          <b>Sunucuna dön ve Başlat&apos;a bas</b>
          <p className="muted small" style={{ margin: "4px 0 0" }}>
            Uygulama açık kaldığı sürece sunucuyu bu siteden açıp kapatabilirsin.
          </p>
        </div>
      </li>
    </ol>
  );
}
