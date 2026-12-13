// Web paneli ile yerel ajan arasındaki komut protokolü.
// Go tarafındaki karşılığı: apps/agent/internal/protocol. İkisi de
// test-vectors.json ile aynı imzayı ürettiklerini doğrular.

export const COMMAND_KINDS = ["start", "stop", "console", "settings", "quit"] as const;
export type CommandKind = (typeof COMMAND_KINDS)[number];

/** Grup yerine bilgisayarın kendisine verilen komutlar (groupId boş). */
export const isAgentLevel = (kind: CommandKind) => kind === "settings" || kind === "quit";
/** Argümanı imzaya giren komutlar. */
export const hasArg = (kind: CommandKind) => kind === "console" || kind === "settings";

/** Komutun geçerli sayıldığı en büyük saat farkı. */
export const COMMAND_MAX_SKEW_MS = 5 * 60 * 1000;

export interface CommandFields {
  id: string;
  agentId: string;
  /** "settings" ve "quit" için boş dize. */
  groupId: string;
  kind: CommandKind;
  allowOld: boolean;
  nonce: string;
  issuedAtMs: number;
  /** "console": sunucu konsoluna yazılacak Minecraft komutu; "settings": "ram=<MB>&disk=<MB>". */
  arg?: string;
}

export function canonicalCommand(c: CommandFields): string {
  return [
    "mcrota-cmd-v1",
    c.id,
    c.agentId,
    c.groupId,
    c.kind,
    c.allowOld ? "1" : "0",
    c.nonce,
    String(c.issuedAtMs),
    ...(hasArg(c.kind) ? [c.arg ?? ""] : []),
  ].join("\n");
}

const hex = (buf: ArrayBuffer | Uint8Array) =>
  Array.from(buf instanceof Uint8Array ? buf : new Uint8Array(buf), (b) =>
    b.toString(16).padStart(2, "0"),
  ).join("");

export async function signCommand(pairingKey: Uint8Array, c: CommandFields): Promise<string> {
  const key = await crypto.subtle.importKey(
    "raw",
    pairingKey as BufferSource,
    { name: "HMAC", hash: "SHA-256" },
    false,
    ["sign"],
  );
  const sig = await crypto.subtle.sign("HMAC", key, new TextEncoder().encode(canonicalCommand(c)));
  return hex(sig);
}

export function randomNonce(): string {
  return hex(crypto.getRandomValues(new Uint8Array(16)));
}

/**
 * Eşleştirme kodu: "<agentId>.<base64url(32 bayt anahtar)>".
 * Ajan kurulumda üretir, kullanıcı web paneline bir kez girer.
 */
export function parsePairingCode(code: string): { agentId: string; key: Uint8Array } {
  const m = /^([0-9a-f-]{36})\.([A-Za-z0-9_-]{43})$/.exec(code.trim());
  if (!m) throw new Error("invalid_pairing_code");
  const b64 = m[2].replace(/-/g, "+").replace(/_/g, "/") + "=";
  const key = Uint8Array.from(atob(b64), (ch) => ch.charCodeAt(0));
  if (key.length !== 32) throw new Error("invalid_pairing_code");
  return { agentId: m[1], key };
}
