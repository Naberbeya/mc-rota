import { addModWithDeps, latestLoaderVersion, resolveMod, searchMods } from "@mc-rota/shared";
import { describe, expect, it } from "vitest";

// Gerçek Modrinth / Fabric / NeoForge API'leri (internet gerekir).
describe("canlı mod ve loader API'leri", () => {
  it("Fabric 1.21.1 için arama sonuçları gelir", async () => {
    const hits = await searchMods("lithium", "fabric", "1.21.1");
    expect(hits.map((h) => h.slug)).toContain("lithium");
  });

  it("modun dosyası Modrinth CDN'inde, SHA-512 ile; bağımlılığı (Fabric API) otomatik eklenir", async () => {
    const { mods, added } = await addModWithDeps([], "appleskin", "fabric", "1.21.1");
    expect(added[0]).toBe("AppleSkin");
    expect(mods.map((m) => m.project_id)).toContain("P7dR8mSH"); // Fabric API
    for (const m of mods) {
      expect(m.url).toMatch(/^https:\/\/cdn\.modrinth\.com\//);
      expect(m.sha512).toMatch(/^[0-9a-f]{128}$/);
    }
    // Dosya gerçekten indirilebilir ve özeti tutar.
    const lithium = (await resolveMod("lithium", "fabric", "1.21.1")).entry;
    const buf = new Uint8Array(await (await fetch(lithium.url)).arrayBuffer());
    const sum = Buffer.from(await crypto.subtle.digest("SHA-512", buf)).toString("hex");
    expect(sum).toBe(lithium.sha512);
  });

  it("loader sürümleri çözülür", async () => {
    expect(await latestLoaderVersion("fabric", "1.21.1")).toMatch(/^0\.\d+\.\d+$/);
    expect(await latestLoaderVersion("neoforge", "1.21.1")).toMatch(/^21\.1\.\d+$/);
    expect(await latestLoaderVersion("forge", "1.21.1")).toBeNull();
  });
});
