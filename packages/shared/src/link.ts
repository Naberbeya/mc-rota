// "Bu bilgisayarı bağla": site, MC Rota uygulamasına bu bilgisayar için açılan oturumu
// ve ayarları kısa ömürlü, şifreli bir kayıtla iletir. Bağlantı kodu yalnızca uygulamada
// ve adresin # parçasında bulunur; backend yalnızca kodun özetini (SHA-256) ve şifreli
// yükü görür. Go karşılığı: apps/agent/internal/protocol/link.go (test-vectors.json "link").

/** Bağlantı kodu: 32 rastgele baytın base64url hâli (43 karakter). */
export const LINK_CODE_RE = /^[A-Za-z0-9_-]{43}$/;

export interface LinkPayload {
  v: 1;
  user_id: string;
  refresh_token: string;
  ram_mb: number;
  disk_mb: number;
  autostart: boolean;
  eula: true;
}

const enc = new TextEncoder();

const hex = (b: ArrayBuffer | Uint8Array) =>
  Array.from(b instanceof Uint8Array ? b : new Uint8Array(b), (x) => x.toString(16).padStart(2, "0")).join("");

function b64url(b: Uint8Array) {
  let s = "";
  for (const x of b) s += String.fromCharCode(x);
  return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

function unb64url(s: string) {
  const b = atob(s.replace(/-/g, "+").replace(/_/g, "/") + "=".repeat((4 - (s.length % 4)) % 4));
  return Uint8Array.from(b, (c) => c.charCodeAt(0));
}

/** Backend'de kaydın anahtarı: kod metninin SHA-256 özeti (hex). */
export async function linkCodeHash(code: string): Promise<string> {
  return hex(await crypto.subtle.digest("SHA-256", enc.encode(code)));
}

async function linkKey(code: string) {
  const ikm = await crypto.subtle.importKey("raw", unb64url(code) as BufferSource, "HKDF", false, ["deriveKey"]);
  return crypto.subtle.deriveKey(
    { name: "HKDF", hash: "SHA-256", salt: enc.encode("mcrota-link-v1"), info: enc.encode("payload") },
    ikm,
    { name: "AES-GCM", length: 256 },
    false,
    ["encrypt", "decrypt"],
  );
}

/** Yükü koddan türetilen anahtarla AES-256-GCM ile şifreler: base64url(iv ‖ şifreli metin). */
export async function sealLink(code: string, payload: LinkPayload, iv = crypto.getRandomValues(new Uint8Array(12))) {
  if (!LINK_CODE_RE.test(code)) throw new Error("invalid_link_code");
  const ct = await crypto.subtle.encrypt(
    { name: "AES-GCM", iv: iv as BufferSource },
    await linkKey(code),
    enc.encode(JSON.stringify(payload)),
  );
  const out = new Uint8Array(iv.length + ct.byteLength);
  out.set(iv);
  out.set(new Uint8Array(ct), iv.length);
  return b64url(out);
}

export async function openLink(code: string, sealed: string): Promise<LinkPayload> {
  const raw = unb64url(sealed);
  const pt = await crypto.subtle.decrypt(
    { name: "AES-GCM", iv: raw.slice(0, 12) as BufferSource },
    await linkKey(code),
    raw.slice(12) as BufferSource,
  );
  return JSON.parse(new TextDecoder().decode(pt)) as LinkPayload;
}
