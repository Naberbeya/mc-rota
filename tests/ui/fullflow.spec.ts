import { expect, test, type Page } from "@playwright/test";
import { Agent } from "./agent";
import { createServer, rand, signup, tab } from "./helpers";

// Uçtan uca, terminal kullanmadan: iki hesap, iki gerçek ajan uygulaması (ayrı veri klasörleri),
// gerçek Fabric sunucusu. Her adım tarayıcıda tıklanarak yapılır.
test("uygulamayla bağlan, Başlat, konsoldan blok koy, Durdur; dünya B'ye geçer ve blok yerinde", async ({ browser }) => {
  test.setTimeout(20 * 60_000);
  const password = "parola-12345";
  const a = `ui_fa_${rand()}`;
  const b = `ui_fb_${rand()}`;
  const pa = await (await browser.newContext({ permissions: ["clipboard-read", "clipboard-write"] })).newPage();
  const pb = await (await browser.newContext()).newPage();
  const agentA = new Agent("A", `${a}@test.local`, password);
  const agentB = new Agent("B", `${b}@test.local`, password);

  try {
    await signup(pa, a, password);
    await signup(pb, b, password);
    const url = await createServer(pa, "Uçtan Uca");
    await tab(pa, "Erişim");
    await pa.getByLabel("Davet edilecek kullanıcı adı").fill(b);
    await pa.getByRole("button", { name: "Arkadaş ekle" }).click();
    await pb.reload();
    await pb.getByRole("region", { name: "Sunucu davetleri" }).getByRole("button", { name: "Katıl" }).click();
    await pa.reload();
    await pa.getByLabel(`${b} sunucuyu açabilir`).click();
    await expect(pa.getByLabel(`${b} sunucuyu açabilir`)).toBeChecked();

    // Uygulama açılınca siteyi "Bu bilgisayarı bağla" sayfasıyla açar; şifre sitede yazılır,
    // uygulamada hiçbir sayfa yoktur.
    const connect = async (page: Page, agent: Agent, port: number) => {
      await page.goto(await agent.startApp(port));
      await expect(page.getByRole("heading", { name: "Bu bilgisayarı bağla" })).toBeVisible();
      await page.getByLabel("Güvenlik için şifren", { exact: true }).fill(password);
      await page.getByLabel(/Sunucuya ayrılacak bellek/).fill("1");
      await page.getByRole("checkbox", { name: /Minecraft EULA/ }).check();
      await page.getByRole("button", { name: "Bu bilgisayarı bağla" }).click();
      await expect(page.getByRole("heading", { name: "Bilgisayarın bağlandı" })).toBeVisible({ timeout: 60_000 });
      await page.goto("/bilgisayarim");
      await expect(page.getByText(/· açık · 1024 MB bellek/)).toBeVisible({ timeout: 30_000 });
      // Uygulamanın kilit portunda sayfa yoktur.
      expect((await fetch(`http://127.0.0.1:${port}/`)).status).toBe(404);
    };
    await connect(pa, agentA, 47715);
    await connect(pb, agentB, 47716);

    // Bellek sınırı siteden değiştirilir (imzalı "settings" komutu); uygulama kaydeder ve bildirir.
    await pa.getByLabel(/Sunucuya ayrılacak bellek/).fill("2");
    await pa.getByRole("button", { name: "Sınırları kaydet" }).click();
    await expect(pa.getByText("Kaydedildi. Yeni sınırlar bir sonraki başlatmada geçerli.")).toBeVisible({ timeout: 30_000 });
    await expect(pa.getByText(/· açık · 2048 MB bellek/)).toBeVisible({ timeout: 30_000 });

    // A Başlat'a basar; adres ve durum görünür.
    await pa.goto(url);
    await expect(pa.getByText(/· hazır/)).toBeVisible();
    await pa.getByRole("button", { name: "Başlat" }).click();
    await expect(pa.getByTestId("server-state")).toHaveText("Çevrimiçi", { timeout: 10 * 60_000 });
    await expect(pa.getByTestId("server-address")).toHaveText(/^bore\.pub:\d+$|^[\d.]+:\d+$/);
    await pa.getByRole("button", { name: "Kopyala" }).click();
    expect(await pa.evaluate(() => navigator.clipboard.readText())).toMatch(/:\d+$/);

    // B'nin sayfasında da açık görünür; B durduramaz ya da başlatamaz.
    await pb.goto(url);
    await expect(pb.getByTestId("server-state")).toHaveText("Çevrimiçi");
    await expect(pb.getByText(new RegExp(`Sunucu şu an ${a} kullanıcısının bilgisayarında çalışıyor`))).toBeVisible();
    await expect(pb.getByRole("button", { name: /^(Başlat|Durdur)$/ })).toHaveCount(0);

    // A konsoldan blok koyar (terminal yok).
    await tab(pa, "Konsol");
    const cmd = pa.getByLabel("Konsol komutu");
    await cmd.fill("forceload add 0 0");
    await pa.getByRole("button", { name: "Gönder" }).click();
    await expect(pa.getByTestId("live-log")).toContainText("Marked chunk", { timeout: 30_000 });
    await cmd.fill("/setblock 0 100 0 minecraft:gold_block");
    await pa.getByRole("button", { name: "Gönder" }).click();
    await expect(pa.getByTestId("live-log")).toContainText("Changed the block at 0, 100, 0", { timeout: 30_000 });
    // Sunucuyu konsoldan kapatmak engellenir (dünya Durdur ile kaydedilir).
    await cmd.fill("stop");
    await pa.getByRole("button", { name: "Gönder" }).click();
    await expect(pa.getByRole("alert").filter({ hasText: "Durdur düğmesini kullan" })).toBeVisible();

    await tab(pa, "Sunucu");
    await pa.getByRole("button", { name: "Durdur" }).click();
    await expect(pa.getByText("Sunucu kapandı, dünya kaydedildi.")).toBeVisible({ timeout: 5 * 60_000 });
    await expect(pa.getByTestId("server-state")).toHaveText("Kapalı");

    // Dünya B'nin bilgisayarına kopyalanır.
    await tab(pa, "Dünyalar");
    const v1 = pa.getByTestId("version-1");
    await expect(v1.locator(".holder", { hasText: b })).toBeVisible({ timeout: 3 * 60_000 });

    // A uygulamayı siteden kapatır (imzalı "quit" komutu); B başlatır ve blok yerinde.
    await pa.goto("/bilgisayarim");
    await pa.getByRole("button", { name: "MC Rota'yı kapat" }).click();
    await expect(pa.getByText("MC Rota kapatıldı.")).toBeVisible({ timeout: 30_000 });
    await expect.poll(() => agentA.exited(), { timeout: 2 * 60_000 }).toBe(true);
    await pa.reload();
    await expect(pa.getByText(/· kapalı · 2048 MB bellek/)).toBeVisible();

    await pb.goto(url);
    await pb.getByRole("button", { name: "Başlat" }).click();
    await expect(pb.getByTestId("server-state")).toHaveText("Çevrimiçi", { timeout: 10 * 60_000 });
    await tab(pb, "Konsol");
    await pb.getByLabel("Konsol komutu").fill("execute if block 0 100 0 minecraft:gold_block");
    await pb.getByRole("button", { name: "Gönder" }).click();
    await expect(pb.getByTestId("live-log")).toContainText("Test passed", { timeout: 30_000 });
    await tab(pb, "Sunucu");
    await pb.getByRole("button", { name: "Durdur" }).click();
    await expect(pb.getByText("Sunucu kapandı, dünya kaydedildi.")).toBeVisible({ timeout: 5 * 60_000 });
    await agentB.stop();

    // En güncel dünya kapalı olan B'de: A'ya açıklama gösterilir, onaysız başlatılamaz.
    await pa.goto(url);
    await expect(pa.getByRole("note")).toContainText(`En güncel dünya (sürüm 2) ${b} kullanıcısında ve o şu an çevrimdışı.`);
    await expect(pa.getByRole("button", { name: "Başlat" })).toBeDisabled();
    await pa.getByLabel(/Beklemeden daha eski bir dünyayla başlat/).check();
    await expect(pa.getByRole("button", { name: "Başlat" })).toBeEnabled();
  } finally {
    await agentA.stop();
    await agentB.stop();
  }
});

test("telefonda tüm sekmeler yatay kaydırma olmadan kullanılabilir", async ({ browser }) => {
  const page = await (await browser.newContext({ viewport: { width: 375, height: 760 } })).newPage();
  await signup(page, `ui_mob_${rand()}`);
  await createServer(page, "Telefon");
  const overflow = () => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(await overflow()).toBeLessThanOrEqual(0);
  for (const name of ["Konsol", "Ayarlar", "Modlar", "Dünyalar", "Erişim"]) {
    await tab(page, name);
    await expect(page.getByRole("heading", { name, exact: true })).toBeVisible();
    expect(await overflow(), name).toBeLessThanOrEqual(0);
  }
  for (const path of ["/sunucular", "/bilgisayarim", "/"]) {
    await page.goto(path);
    expect(await overflow(), path).toBeLessThanOrEqual(0);
  }
});
