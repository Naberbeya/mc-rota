"use client";

import JSZip from "jszip";
import { buildMrpackIndex, latestLoaderVersion, type Loader, type ModEntry } from "@mc-rota/shared";

/**
 * Oyuncuların aynı mod setini kurması için .mrpack (Modrinth modpack) dosyası üretip indirir.
 * Dosyada modların kendisi değil, Modrinth CDN adresleri ve özetleri bulunur.
 */
export async function downloadMrpack(opts: {
  groupName: string;
  versionLabel: string;
  mcVersion: string;
  loader: Loader;
  loaderVersion: string | null;
  mods: ModEntry[];
}) {
  let loaderVersion = opts.loaderVersion;
  if (!loaderVersion && opts.loader !== "vanilla") {
    loaderVersion = await latestLoaderVersion(opts.loader, opts.mcVersion);
    if (!loaderVersion) throw new Error("loader_version_unknown");
  }
  const index = buildMrpackIndex({
    name: opts.groupName,
    versionId: opts.versionLabel,
    mcVersion: opts.mcVersion,
    loader: opts.loader,
    loaderVersion,
    mods: opts.mods,
  });
  const zip = new JSZip();
  zip.file("modrinth.index.json", JSON.stringify(index, null, 2));
  const blob = await zip.generateAsync({ type: "blob", mimeType: "application/x-modrinth-modpack+zip" });
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = `${opts.groupName.replace(/[^\p{L}\p{N}_-]+/gu, "-")}.mrpack`;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 10_000);
}
