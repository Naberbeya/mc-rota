"use client";

import { ServerProfile } from "./ServerProfile";
import type { GroupCtx } from "./page";

export function Settings({ ctx }: { ctx: GroupCtx }) {
  return <ServerProfile ctx={ctx} latestVersion={0} part="settings" />;
}
