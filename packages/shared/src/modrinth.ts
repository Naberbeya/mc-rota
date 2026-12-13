// Sunucu profilindeki mod kaydı ve .mrpack (Modrinth modpack) üretimi.

export type Loader = "vanilla" | "fabric" | "neoforge" | "forge";

export interface ModEntry {
  project_id: string;
  version_id: string;
  name: string;
  filename: string;
  url: string;
  sha1: string;
  sha512: string;
  size: number;
  client_side: "required" | "optional" | "unsupported" | "unknown";
  server_side: "required" | "optional" | "unsupported" | "unknown";
}

export const MODRINTH_API = "https://api.modrinth.com/v2";
export const ALLOWED_MOD_HOST = "cdn.modrinth.com";

export function isAllowedModUrl(url: string): boolean {
  try {
    const u = new URL(url);
    return u.protocol === "https:" && u.hostname === ALLOWED_MOD_HOST;
  } catch {
    return false;
  }
}

const MRPACK_LOADER_KEY: Record<Exclude<Loader, "vanilla">, string> = {
  fabric: "fabric-loader",
  neoforge: "neoforge",
  forge: "forge",
};

const env = (side: ModEntry["client_side"]) =>
  side === "unsupported" ? "unsupported" : side === "required" ? "required" : "optional";

/** modrinth.index.json içeriği. Yalnızca istemcide çalışabilen modlar dahil edilir. */
export function buildMrpackIndex(opts: {
  name: string;
  versionId: string;
  mcVersion: string;
  loader: Loader;
  loaderVersion: string | null;
  mods: ModEntry[];
}) {
  const dependencies: Record<string, string> = { minecraft: opts.mcVersion };
  if (opts.loader !== "vanilla") {
    if (!opts.loaderVersion) throw new Error("loader_version_required");
    dependencies[MRPACK_LOADER_KEY[opts.loader]] = opts.loaderVersion;
  }
  return {
    formatVersion: 1,
    game: "minecraft",
    versionId: opts.versionId,
    name: opts.name,
    files: opts.mods
      .filter((m) => m.client_side !== "unsupported")
      .map((m) => ({
        path: `mods/${m.filename}`,
        hashes: { sha1: m.sha1, sha512: m.sha512 },
        env: { client: env(m.client_side), server: env(m.server_side) },
        downloads: [m.url],
        fileSize: m.size,
      })),
    dependencies,
  };
}

// --- Modrinth API -----------------------------------------------------------------

type Fetch = typeof fetch;
type ModLoader = Exclude<Loader, "vanilla">;
type Side = ModEntry["client_side"];

export interface ModSearchHit {
  project_id: string;
  slug: string;
  title: string;
  description: string;
  icon_url: string | null;
  downloads: number;
  client_side: Side;
  server_side: Side;
}

interface MrProject {
  id: string;
  title: string;
  client_side: Side;
  server_side: Side;
}

interface MrVersion {
  id: string;
  project_id: string;
  version_type: "release" | "beta" | "alpha";
  files: { url: string; filename: string; primary: boolean; size: number; hashes: { sha1: string; sha512: string } }[];
  dependencies: { project_id: string | null; dependency_type: "required" | "optional" | "incompatible" | "embedded" }[];
}

/** Modrinth uyumlu sürüm bulamadı. */
export class ModIncompatibleError extends Error {
  constructor(public readonly title: string) {
    super(`mod_incompatible:${title}`);
  }
}

async function getJSON<T>(f: Fetch, path: string): Promise<T> {
  const res = await f(MODRINTH_API + path);
  if (!res.ok) throw new Error(`modrinth_http_${res.status}`);
  return (await res.json()) as T;
}

const q = (v: unknown) => encodeURIComponent(JSON.stringify(v));

/** Loader ve Minecraft sürümüyle uyumlu modları arar. */
export async function searchMods(query: string, loader: ModLoader, mc: string, f: Fetch = fetch) {
  const facets = [["project_type:mod"], [`categories:${loader}`], [`versions:${mc}`]];
  const res = await getJSON<{ hits: ModSearchHit[] }>(
    f,
    `/search?limit=20&query=${encodeURIComponent(query)}&facets=${q(facets)}`,
  );
  return res.hits;
}

/**
 * Projenin bu loader ve Minecraft sürümüyle uyumlu en yeni sürümünü (tercihen kararlı) bulur.
 * Zorunlu bağımlılıkların proje kimliklerini de döndürür.
 */
export async function resolveMod(projectId: string, loader: ModLoader, mc: string, f: Fetch = fetch) {
  const id = encodeURIComponent(projectId);
  const [project, versions] = await Promise.all([
    getJSON<MrProject>(f, `/project/${id}`),
    getJSON<MrVersion[]>(f, `/project/${id}/version?loaders=${q([loader])}&game_versions=${q([mc])}`),
  ]);
  const v = versions.find((x) => x.version_type === "release") ?? versions[0];
  const file = v && (v.files.find((x) => x.primary) ?? v.files[0]);
  if (!v || !file) throw new ModIncompatibleError(project.title);
  if (!isAllowedModUrl(file.url) || !/^[0-9a-f]{128}$/.test(file.hashes.sha512)) {
    throw new Error("modrinth_invalid_file");
  }
  const entry: ModEntry = {
    project_id: project.id,
    version_id: v.id,
    name: project.title,
    filename: file.filename,
    url: file.url,
    sha1: file.hashes.sha1,
    sha512: file.hashes.sha512,
    size: file.size,
    client_side: project.client_side,
    server_side: project.server_side,
  };
  const deps = v.dependencies
    .filter((d) => d.dependency_type === "required" && d.project_id)
    .map((d) => d.project_id as string);
  return { entry, deps };
}

/** Modu ve zorunlu bağımlılıklarını (özyinelemeli) listeye ekler. Zaten olanlar atlanır. */
export async function addModWithDeps(
  mods: ModEntry[],
  projectId: string,
  loader: ModLoader,
  mc: string,
  f: Fetch = fetch,
): Promise<{ mods: ModEntry[]; added: string[] }> {
  const out = [...mods];
  const added: string[] = [];
  const queue = [projectId];
  while (queue.length > 0) {
    const id = queue.shift()!;
    if (out.some((m) => m.project_id === id)) continue;
    const { entry, deps } = await resolveMod(id, loader, mc, f);
    if (out.some((m) => m.project_id === entry.project_id)) continue;
    out.push(entry);
    added.push(entry.name);
    queue.push(...deps);
  }
  return { mods: out, added };
}

/**
 * Loader ya da Minecraft sürümü değişince her modun yeni sürüme uygun dosyasını bulur.
 * Uyumsuz modların adları ayrıca döner; profil ancak hepsi uyumluysa değiştirilmelidir.
 */
export async function recheckMods(mods: ModEntry[], loader: ModLoader, mc: string, f: Fetch = fetch) {
  const results = await Promise.all(
    mods.map(async (m) => {
      try {
        return { ok: (await resolveMod(m.project_id, loader, mc, f)).entry };
      } catch (e) {
        if (e instanceof ModIncompatibleError) return { bad: m.name };
        throw e;
      }
    }),
  );
  return {
    mods: results.flatMap((r) => (r.ok ? [r.ok] : [])),
    incompatible: results.flatMap((r) => (r.bad ? [r.bad] : [])),
  };
}

/**
 * Fabric ve NeoForge için en yeni kararlı loader sürümü. Forge'un sürüm listesi tarayıcıdan
 * okunamadığı için null döner; o durumda ilk host olan ajan sürümü sabitler.
 */
export async function latestLoaderVersion(loader: Loader, mc: string, f: Fetch = fetch): Promise<string | null> {
  if (loader === "fabric") {
    const res = await f(`https://meta.fabricmc.net/v2/versions/loader/${encodeURIComponent(mc)}`);
    if (!res.ok) throw new Error(`fabric_http_${res.status}`);
    const list = (await res.json()) as { loader: { version: string; stable: boolean } }[];
    return list.find((l) => l.loader.stable)?.loader.version ?? null;
  }
  if (loader === "neoforge") {
    const res = await f("https://maven.neoforged.net/api/maven/versions/releases/net/neoforged/neoforge");
    if (!res.ok) throw new Error(`neoforge_http_${res.status}`);
    const { versions } = (await res.json()) as { versions: string[] };
    const [, minor, patch = "0"] = mc.split(".");
    const prefix = `${minor}.${patch}.`;
    const stable = versions.filter((v) => v.startsWith(prefix) && !/beta|alpha/.test(v));
    return stable.sort(compareVersions).at(-1) ?? null;
  }
  return null;
}

function compareVersions(a: string, b: string) {
  const pa = a.split(/[.-]/).map(Number);
  const pb = b.split(/[.-]/).map(Number);
  for (let i = 0; i < Math.max(pa.length, pb.length); i++) {
    const d = (pa[i] ?? 0) - (pb[i] ?? 0);
    if (d !== 0) return d;
  }
  return 0;
}
