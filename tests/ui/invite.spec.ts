import { expect, test } from "@playwright/test";
import { createServer, rand, signup, tab } from "./helpers";

test("A sunucu oluşturur, B'yi kullanıcı adıyla ekler; B katılmadan sunucuyu göremez", async ({ browser }) => {
  const a = `ui_a_${rand()}`;
  const b = `ui_b_${rand()}`;
  const pa = await (await browser.newContext()).newPage();
  const pb = await (await browser.newContext()).newPage();
  await signup(pa, a);
  await signup(pb, b);

  const url = await createServer(pa, "Cumartesi");
  await tab(pa, "Erişim");
  await pa.getByLabel("Davet edilecek kullanıcı adı").fill(b);
  await pa.getByRole("button", { name: "Arkadaş ekle" }).click();
  await expect(pa.getByText(`${b} kullanıcısına davet gönderildi.`)).toBeVisible();

  await pb.goto(url);
  await expect(pb.getByText("Bu sunucu bulunamadı ya da erişimin yok.")).toBeVisible();

  await pb.goto("/sunucular");
  const inv = pb.getByRole("region", { name: "Sunucu davetleri" });
  await expect(inv.getByText(`${a} seni Cumartesi sunucusuna davet etti.`)).toBeVisible();
  await inv.getByRole("button", { name: "Katıl" }).click();
  await pb.getByRole("link", { name: /Cumartesi/ }).click();
  await expect(pb.getByTestId("server-state")).toHaveText("Kapalı");

  await pa.reload();
  const access = pa.getByRole("region", { name: "Erişim" });
  await expect(access.getByRole("cell", { name: b, exact: true })).toBeVisible();
  await access.getByLabel(`${b} sunucuyu açabilir`).click();
  await expect(access.getByLabel(`${b} sunucuyu açabilir`)).toBeChecked();
});

test("bilgisayarı bağlı olmayan kullanıcı Başlat'a basınca kurulum rehberi görür", async ({ page }) => {
  await signup(page, `ui_n_${rand()}`);
  await createServer(page, "Rehber");
  await page.getByRole("button", { name: "Başlat" }).click();
  const dlg = page.getByRole("dialog", { name: "Önce bilgisayarını bağla" });
  await expect(dlg).toBeVisible();
  await expect(dlg.getByRole("link", { name: /için indir$/ }).first()).toHaveAttribute("href", /^\/indir\/MC-Rota-/);
  await dlg.getByRole("button", { name: "Kapat" }).click();
  await expect(dlg).toHaveCount(0);
});
