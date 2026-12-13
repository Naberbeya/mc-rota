import { describe, expect, it } from "vitest";
import vectors from "../test-vectors.json";
import { canonicalCommand, parsePairingCode, signCommand, type CommandFields } from "../src/protocol";
import { buildMrpackIndex, isAllowedModUrl } from "../src/modrinth";
import { linkCodeHash, openLink, sealLink, type LinkPayload } from "../src/link";

const cmd = vectors.command as CommandFields;
// Go tarafı aynı değerleri doğrular (apps/agent/internal/protocol/protocol_test.go).
const SETTINGS_SIG = "e485e05cfcf795f16f90ea93ea207e5bdedb6da7ab366c34507742111e51daa6";
const QUIT_SIG = "511d14e4800f7e97a2c70a3efeb6857f8431827e441212718b0a25ec2138a8bf";

describe("komut imzası", () => {
  it("kanonik metin test vektörüyle aynı", () => {
    expect(canonicalCommand(cmd)).toBe(vectors.canonical);
  });

  it("eşleştirme kodu ve HMAC imzası test vektörüyle aynı", async () => {
    const { agentId, key } = parsePairingCode(vectors.pairingCode);
    expect(agentId).toBe(cmd.agentId);
    expect(Buffer.from(key).toString("hex")).toBe(vectors.keyHex);
    expect(await signCommand(key, cmd)).toBe(vectors.signature);
  });

  it("alan değişirse imza değişir", async () => {
    const { key } = parsePairingCode(vectors.pairingCode);
    expect(await signCommand(key, { ...cmd, kind: "stop" })).not.toBe(vectors.signature);
  });

  it("konsol komutu satırı imzaya dahil; Go ile aynı imza", async () => {
    const { key } = parsePairingCode(vectors.pairingCode);
    const c = { ...cmd, kind: "console" as const, arg: "say merhaba" };
    expect(await signCommand(key, c)).toBe("7b840876644a2629d3ca73ee943e745cc927fcd461138c271319260e69382fe2");
    expect(await signCommand(key, { ...c, arg: "op saldirgan" })).not.toBe("7b840876644a2629d3ca73ee943e745cc927fcd461138c271319260e69382fe2");
  });

  it("bilgisayar komutları (settings/quit) grupsuz; ayar argümanı imzaya dahil; Go ile aynı imza", async () => {
    const { key } = parsePairingCode(vectors.pairingCode);
    const settings = { ...cmd, groupId: "", kind: "settings" as const, arg: "ram=2048&disk=10240" };
    const quit = { ...cmd, groupId: "", kind: "quit" as const };
    expect(canonicalCommand(quit).split("\n")).toHaveLength(8);
    expect(await signCommand(key, settings)).toBe(SETTINGS_SIG);
    expect(await signCommand(key, quit)).toBe(QUIT_SIG);
    expect(await signCommand(key, { ...settings, arg: "ram=9999&disk=10240" })).not.toBe(SETTINGS_SIG);
  });

  it("bozuk eşleştirme kodunu reddeder", () => {
    expect(() => parsePairingCode("abc.def")).toThrow();
  });
});

describe("bilgisayar bağlama kaydı", () => {
  const v = vectors.link;
  const payload = v.payload as LinkPayload;
  const iv = Uint8Array.from(Buffer.from(v.ivHex, "hex"));

  it("özet ve şifreli yük test vektörüyle aynı (Go aynısını çözer)", async () => {
    expect(await linkCodeHash(v.code)).toBe(v.hash);
    expect(await sealLink(v.code, payload, iv)).toBe(v.sealed);
    expect(await openLink(v.code, v.sealed)).toEqual(payload);
  });

  it("başka kodla ya da değiştirilmiş yükle çözülmez; her şifrelemede iv farklı", async () => {
    const other = "B".repeat(43);
    await expect(openLink(other, v.sealed)).rejects.toThrow();
    const bad = v.sealed.slice(0, 20) + (v.sealed[20] === "A" ? "B" : "A") + v.sealed.slice(21);
    await expect(openLink(v.code, bad)).rejects.toThrow();
    expect(await sealLink(v.code, payload)).not.toBe(await sealLink(v.code, payload));
    await expect(sealLink("kisa", payload)).rejects.toThrow();
  });
});

describe("mrpack", () => {
  it("modrinth.index.json üretir, sunucu-özel modu dışarıda bırakır", () => {
    const base = {
      project_id: "P", version_id: "V", url: "https://cdn.modrinth.com/data/P/versions/V/a.jar",
      sha1: "a".repeat(40), sha512: "b".repeat(128), size: 10,
    };
    const idx = buildMrpackIndex({
      name: "Grup", versionId: "3", mcVersion: "1.21.1", loader: "fabric", loaderVersion: "0.16.5",
      mods: [
        { ...base, name: "A", filename: "a.jar", client_side: "required", server_side: "required" },
        { ...base, name: "B", filename: "b.jar", client_side: "unsupported", server_side: "required" },
      ],
    });
    expect(idx.dependencies).toEqual({ minecraft: "1.21.1", "fabric-loader": "0.16.5" });
    expect(idx.files.map((f) => f.path)).toEqual(["mods/a.jar"]);
  });

  it("yalnızca Modrinth CDN adreslerine izin verir", () => {
    expect(isAllowedModUrl("https://cdn.modrinth.com/data/x.jar")).toBe(true);
    expect(isAllowedModUrl("https://evil.com/x.jar")).toBe(false);
    expect(isAllowedModUrl("http://cdn.modrinth.com/x.jar")).toBe(false);
  });
});
