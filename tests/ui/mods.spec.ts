import { readFile } from "node:fs/promises";
import { expect, test } from "@playwright/test";
import JSZip from "jszip";
import { createServer, rand, signup, tab } from "./helpers";

test("mod ara, bağımlılığıyla ekle, kaldır ve .mrpack indir", async ({ page }) => {
  test.setTimeout(120_000);
  await signup(page, `ui_m_${rand()}`);
  await createServer(page, "Modlu Grup");
  await tab(page, "Modlar");
  const card = page.getByRole("region", { name: "Modlar" });
  await expect(card.getByText("Henüz mod yok.")).toBeVisible();

  // AppleSkin, zorunlu bağımlılığı Fabric API ile birlikte eklenir.
  await card.getByLabel("Modrinth'te mod ara").fill("appleskin");
  await card.getByRole("button", { name: "Ara" }).click();
  await card.getByRole("button", { name: "AppleSkin modunu ekle" }).click();
  await expect(card.getByRole("status")).toContainText("Eklendi: AppleSkin, Fabric API");
  const mods = card.getByRole("list", { name: "Mod listesi" });
  await expect(mods.getByText("AppleSkin", { exact: true })).toBeVisible();
  await expect(mods.getByText("Fabric API", { exact: true })).toBeVisible();

  await card.getByLabel("Modrinth'te mod ara").fill("lithium");
  await card.getByRole("button", { name: "Ara" }).click();
  await card.getByRole("button", { name: "Lithium modunu ekle" }).click();
  await expect(mods.getByText("Lithium", { exact: true })).toBeVisible();

  await card.getByRole("button", { name: "AppleSkin modunu kaldır" }).click();
  await expect(mods.getByText("AppleSkin", { exact: true })).toHaveCount(0);

  // .mrpack: Modrinth modpack biçimi, loader ve modlar CDN adresi + özetleriyle.
  const [download] = await Promise.all([
    page.waitForEvent("download"),
    card.getByRole("button", { name: "Mod paketini indir (.mrpack)" }).click(),
  ]);
  expect(download.suggestedFilename()).toBe("Modlu-Grup.mrpack");
  const zip = await JSZip.loadAsync(await readFile((await download.path())!));
  const index = JSON.parse(await zip.file("modrinth.index.json")!.async("string"));
  expect(index.formatVersion).toBe(1);
  expect(index.dependencies.minecraft).toBe("1.21.1");
  expect(index.dependencies["fabric-loader"]).toMatch(/^0\.\d+\.\d+$/);
  const paths = index.files.map((f: { path: string }) => f.path);
  expect(paths.some((p: string) => p.startsWith("mods/lithium"))).toBe(true);
  expect(paths.some((p: string) => p.startsWith("mods/fabric-api"))).toBe(true);
  for (const f of index.files) {
    expect(f.downloads[0]).toMatch(/^https:\/\/cdn\.modrinth\.com\//);
    expect(f.hashes.sha512).toMatch(/^[0-9a-f]{128}$/);
  }
});

test("üye modları görür ama değiştiremez", async ({ browser }) => {
  test.setTimeout(120_000);
  const pa = await (await browser.newContext()).newPage();
  const pb = await (await browser.newContext()).newPage();
  const b = `ui_mb_${rand()}`;
  await signup(pa, `ui_ma_${rand()}`);
  await signup(pb, b);
  await createServer(pa, "Salt Okunur");
  await tab(pa, "Erişim");
  await pa.getByLabel("Davet edilecek kullanıcı adı").fill(b);
  await pa.getByRole("button", { name: "Arkadaş ekle" }).click();
  await pb.reload();
  await pb.getByRole("region", { name: "Sunucu davetleri" }).getByRole("button", { name: "Katıl" }).click();
  await pb.getByRole("link", { name: /Salt Okunur/ }).click();
  await tab(pb, "Modlar");
  const card = pb.getByRole("region", { name: "Modlar" });
  await expect(card.getByText("Henüz mod yok.")).toBeVisible();
  await expect(card.getByLabel("Modrinth'te mod ara")).toHaveCount(0);
  await tab(pb, "Ayarlar");
  await expect(pb.getByRole("form", { name: "Profil ayarları" })).toHaveCount(0);
  await tab(pb, "Modlar");
  await expect(card.getByRole("button", { name: "Mod paketini indir (.mrpack)" })).toBeVisible();
});
