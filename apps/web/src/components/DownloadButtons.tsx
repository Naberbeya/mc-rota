"use client";

import { useEffect, useState } from "react";

type OS = "mac" | "windows" | "linux";

const FILES: Record<OS, { file: string; label: string; hint: string }> = {
  mac: {
    file: "/indir/MC-Rota-macOS.zip",
    label: "macOS için indir",
    hint: "İndirilen dosyayı aç, çıkan MC Rota uygulamasına sağ tıklayıp Aç'ı seç (ilk açılışta Mac sorar).",
  },
  windows: {
    file: "/indir/MC-Rota-Windows.exe",
    label: "Windows için indir",
    hint: "İndirilen dosyaya çift tıkla. Windows uyarı verirse Ek bilgi → Yine de çalıştır.",
  },
  linux: {
    file: "/indir/MC-Rota-Linux",
    label: "Linux için indir",
    hint: "Dosyaya sağ tıkla → Özellikler → Çalıştırılabilir yap, sonra çift tıkla.",
  },
};

function detect(): OS {
  const ua = navigator.userAgent;
  return /Windows/.test(ua) ? "windows" : /Mac/.test(ua) ? "mac" : "linux";
}

export function DownloadButtons() {
  const [os, setOs] = useState<OS>("windows");
  useEffect(() => {
    void Promise.resolve().then(() => setOs(detect()));
  }, []);
  const main = FILES[os];
  return (
    <div style={{ marginTop: 8 }}>
      <a className="button primary" href={main.file} download>
        {main.label}
      </a>
      <p className="muted small" style={{ margin: "6px 0 0" }}>
        {main.hint}{" "}
        {(Object.keys(FILES) as OS[])
          .filter((o) => o !== os)
          .map((o) => (
            <a key={o} href={FILES[o].file} download style={{ marginRight: 8 }}>
              {FILES[o].label}
            </a>
          ))}
      </p>
    </div>
  );
}
