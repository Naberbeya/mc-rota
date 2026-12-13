"use client";

import { ServerProfile } from "./ServerProfile";
import type { GroupCtx } from "./page";

export function Mods({ ctx, latestVersion }: { ctx: GroupCtx; latestVersion: number }) {
  return <ServerProfile ctx={ctx} latestVersion={latestVersion} part="mods" />;
}
