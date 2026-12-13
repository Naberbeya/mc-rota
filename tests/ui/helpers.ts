import { expect, type Page } from "@playwright/test";

export const rand = () => Math.random().toString(36).slice(2, 7);

/** Yerel Supabase'in e-posta kutusundan (Mailpit) son bağlantıyı okur. */
export async function mailLink(to: string, subject: string, after = 0): Promise<string> {
  const end = Date.now() + 20_000;
  while (Date.now() < end) {
    const res = await fetch(`http://127.0.0.1:54324/api/v1/search?query=${encodeURIComponent(`to:"${to}" subject:"${subject}"`)}`);
    const { messages } = (await res.json()) as { messages: { ID: string; Created: string }[] };
    const m = messages.find((x) => new Date(x.Created).getTime() >= after);
    if (m) {
      const msg = (await (await fetch(`http://127.0.0.1:54324/api/v1/message/${m.ID}`)).json()) as { HTML: string };
      const link = /href="(http[^"]+\/auth\/v1\/verify[^"]+)"/.exec(msg.HTML);
      if (link) return link[1].replaceAll("&amp;", "&");
    }
    await new Promise((r) => setTimeout(r, 300));
  }
  throw new Error(`${to} adresine "${subject}" e-postası gelmedi`);
}

/** Gerçek kullanıcı gibi kayıt olur ve doğrulama e-postasındaki bağlantıya tıklar. */
export async function signup(page: Page, username: string, password = "parola-12345") {
  const email = `${username}@test.local`;
  await page.goto("/giris?kayit=1");
  await page.getByLabel("Kullanıcı adı").fill(username);
  await expect(page.getByText("Kullanılabilir.")).toBeVisible();
  await page.getByLabel("E-posta").fill(email);
  await page.getByLabel("Şifre", { exact: true }).fill(password);
  await page.getByLabel("Şifre (tekrar)", { exact: true }).fill(password);
  await page.getByRole("button", { name: "Hesap oluştur" }).click();
  await expect(page.getByRole("heading", { name: "E-postanı kontrol et" })).toBeVisible();
  await page.goto(await mailLink(email, "e-posta adresini doğrula"));
  await expect(page.getByRole("heading", { name: "Sunucularım" })).toBeVisible();
}

export async function login(page: Page, email: string, password: string) {
  await page.goto("/giris");
  await page.getByLabel("E-posta").fill(email);
  await page.getByLabel("Şifre", { exact: true }).fill(password);
  await page.getByRole("button", { name: "Giriş yap", exact: true }).click();
}

/** Sunucu oluşturur ve sunucu sayfasına geçer; adresini döndürür. */
export async function createServer(page: Page, name: string) {
  await page.goto("/sunucular");
  await page.getByLabel("Sunucu adı").fill(name);
  await page.getByRole("button", { name: "Oluştur" }).click();
  await expect(page.getByTestId("server-state")).toHaveText("Kapalı");
  return page.url();
}

export async function tab(page: Page, name: string) {
  await page.getByRole("navigation", { name: "Sunucu menüsü" }).getByRole("link", { name, exact: true }).click();
}
