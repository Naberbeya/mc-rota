"use client";

import { parsePairingCode } from "@mc-rota/shared";

// Eşleştirme anahtarı yalnızca bu tarayıcıda tutulur; backend'e gönderilmez.
const KEY = (agentId: string) => `mcrota.pairing.${agentId}`;

export function savePairing(code: string): string {
  const { agentId } = parsePairingCode(code);
  localStorage.setItem(KEY(agentId), code.trim());
  return agentId;
}

export function pairingKey(agentId: string): Uint8Array | null {
  const code = localStorage.getItem(KEY(agentId));
  return code ? parsePairingCode(code).key : null;
}

export function forgetPairing(agentId: string) {
  localStorage.removeItem(KEY(agentId));
}
