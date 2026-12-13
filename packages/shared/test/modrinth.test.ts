import { describe, expect, it } from "vitest";
import { addModWithDeps, ModIncompatibleError, recheckMods, resolveMod, type ModEntry } from "../src/modrinth";

// Sahte Modrinth: proje -> (mc sürümü -> sürüm listesi).
const projects: Record<string, { title: string; versions: Record<string, object[]> }> = {
  api: { title: "Fabric API", versions: { "1.21.1": [ver("api", "API1", [])], "1.20.1": [ver("api", "API0", [])] } },
  lib: { title: "Lib", versions: { "1.21.1": [ver("lib", "LIB1", ["api"])] } },
  mod: { title: "Mod", versions: { "1.21.1": [ver("mod", "BETA", [], "beta"), ver("mod", "MOD1", ["lib", "api"])] } },
  old: { title: "Eski Mod", versions: { "1.20.1": [ver("old", "OLD", [])] } },
};

function ver(p: string, id: string, deps: string[], type = "release") {
  return {
    id,
    project_id: p,
    version_type: type,
    files: [
      { url: `https://cdn.modrinth.com/data/${p}/x.jar`, filename: `${id}-extra.jar`, primary: false, size: 1, hashes: { sha1: "0".repeat(40), sha512: "0".repeat(128) } },
      { url: `https://cdn.modrinth.com/data/${p}/${id}.jar`, filename: `${id}.jar`, primary: true, size: 5, hashes: { sha1: "1".repeat(40), sha512: "2".repeat(128) } },
    ],
    dependencies: [
      ...deps.map((d) => ({ project_id: d, dependency_type: "required" })),
      { project_id: "opt", dependency_type: "optional" },
    ],
  };
}

const fakeFetch = (async (input: string | URL | Request) => {
  const u = new URL(String(input));
  const m = /^\/v2\/project\/([^/]+)(\/version)?$/.exec(u.pathname);
  const p = m && projects[m[1]];
  if (!p) return new Response("{}", { status: 404 });
  if (!m[2]) return Response.json({ id: m[1], title: p.title, client_side: "optional", server_side: "required" });
  const [mc] = JSON.parse(u.searchParams.get("game_versions")!);
  expect(JSON.parse(u.searchParams.get("loaders")!)).toEqual(["fabric"]);
  return Response.json(p.versions[mc] ?? []);
}) as typeof fetch;

describe("Modrinth mod çözümleme", () => {
  it("uyumlu en yeni kararlı sürümün birincil dosyasını seçer", async () => {
    const { entry, deps } = await resolveMod("mod", "fabric", "1.21.1", fakeFetch);
    expect(entry).toMatchObject({ project_id: "mod", version_id: "MOD1", filename: "MOD1.jar", size: 5, name: "Mod" });
    expect(entry.url).toBe("https://cdn.modrinth.com/data/mod/MOD1.jar");
    expect(deps).toEqual(["lib", "api"]);
  });

  it("uyumsuz sürümde ModIncompatibleError fırlatır", async () => {
    await expect(resolveMod("old", "fabric", "1.21.1", fakeFetch)).rejects.toBeInstanceOf(ModIncompatibleError);
  });

  it("zorunlu bağımlılıkları özyinelemeli ve tekrarsız ekler, isteğe bağlıları eklemez", async () => {
    const { mods, added } = await addModWithDeps([], "mod", "fabric", "1.21.1", fakeFetch);
    expect(mods.map((m) => m.project_id)).toEqual(["mod", "lib", "api"]);
    expect(added).toEqual(["Mod", "Lib", "Fabric API"]);
    const again = await addModWithDeps(mods, "api", "fabric", "1.21.1", fakeFetch);
    expect(again.added).toEqual([]);
  });

  it("sürüm değişince uyumsuz modları bildirir, uyumluların dosyasını yeniler", async () => {
    const { mods } = await addModWithDeps([], "mod", "fabric", "1.21.1", fakeFetch);
    const res = await recheckMods(mods, "fabric", "1.20.1", fakeFetch);
    expect(res.incompatible).toEqual(["Mod", "Lib"]);
    expect(res.mods.map((m: ModEntry) => m.version_id)).toEqual(["API0"]);
  });

  it("Modrinth CDN dışındaki dosya adresini reddeder", async () => {
    const evil = (async (input: string | URL | Request) => {
      const u = new URL(String(input));
      if (u.pathname.endsWith("/version")) {
        const v = ver("x", "X", []);
        v.files[1].url = "https://evil.example/x.jar";
        return Response.json([v]);
      }
      return Response.json({ id: "x", title: "X", client_side: "required", server_side: "required" });
    }) as typeof fetch;
    await expect(resolveMod("x", "fabric", "1.21.1", evil)).rejects.toThrow("modrinth_invalid_file");
  });
});
