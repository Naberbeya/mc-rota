import { linkCodeHash, openLink } from "@mc-rota/shared";
import { expect, test } from "@playwright/test";
import { createClient } from "@supabase/supabase-js";
import { readFileSync } from "node:fs";
import { login, rand, signup } from "./helpers";

// "Bu bilgisayarı bağla": MC Rota uygulamasının açtığı sayfa. Uygulamanın tarafını burada
// taklit ederiz: kodu biz üretir, kaydı anon olarak alıp çözeriz (Go tarafı aynı vektörü çözer).
const env = Object.fromEntries(
  readFileSync(new URL("../../.env", import.meta.url), "utf8")
    .split("\n")
    .filter((l) => l.includes("="))
    .map((l) => [l.slice(0, l.indexOf("=")), l.slice(l.indexOf("=") + 1)]),
);
const anon = () => createClient(env.SUPABASE_URL, env.SUPABASE_ANON_KEY, { auth: { persistSession: false } });
const b64 = (n: number) => Buffer.from(crypto.getRandomValues(new Uint8Array(n))).toString("base64url");

function appLink() {
  const code = b64(32);
  const agentId = crypto.randomUUID();
  const pairing = `${agentId}.${b64(32)}`;
  return { code, agentId, pairing, url: `/bilgisayarim/bagla#c=${code}&eslestir=${pairing}&ad=Test%20PC&ram=16384` };
}

test("uygulamanın açtığı sayfada şifre, EULA ve sınırlarla bilgisayar bağlanır; kayıt şifreli ve tek kullanımlık", async ({
  page,
}) => {
  const u = `ui_bg_${rand()}`;
  await signup(page, u);
  const link = appLink();
  await page.goto(link.url);
  await expect(page.getByRole("heading", { name: "Bu bilgisayarı bağla" })).toBeVisible();
  await expect(page.getByText("Test PC", { exact: true })).toBeVisible();
  // Kod adres çubuğunda kalmaz.
  await expect(page).toHaveURL(/\/bilgisayarim\/bagla$/);

  const submit = page.getByRole("button", { name: "Bu bilgisayarı bağla" });
  await page.getByLabel("Güvenlik için şifren", { exact: true }).fill("parola-12345");
  await submit.click();
  await expect(page.locator("p[role=alert]")).toHaveText("Devam etmek için Minecraft EULA'sını kabul etmelisin.");

  await page.getByRole("checkbox", { name: /Minecraft EULA/ }).check();
  await page.getByLabel("Güvenlik için şifren", { exact: true }).fill("yanlis-sifre-1");
  await submit.click();
  await expect(page.locator("p[role=alert]")).toHaveText("E-posta ya da şifre hatalı.");

  await page.getByLabel("Güvenlik için şifren", { exact: true }).fill("parola-12345");
  await page.getByLabel(/Sunucuya ayrılacak bellek/).fill("3");
  await page.getByLabel("Disk sınırı (GB)").fill("12");
  await expect(page.getByRole("checkbox", { name: /arka planda başlasın/ })).toBeChecked();
  await submit.click();
  await expect(page.getByRole("status")).toContainText("MC Rota'nın bağlanması bekleniyor");

  // Eşleştirme anahtarı yalnızca bu tarayıcıda.
  expect(await page.evaluate((id) => localStorage.getItem(`mcrota.pairing.${id}`), link.agentId)).toBe(link.pairing);

  // Uygulama gibi: kaydı kodun özetiyle al ve çöz; ikinci kez alınamaz.
  const hash = await linkCodeHash(link.code);
  const { data: sealed, error } = await anon().rpc("redeem_agent_link", { p_code_hash: hash });
  expect(error).toBeNull();
  expect(sealed).not.toContain("parola");
  const payload = await openLink(link.code, sealed as string);
  expect(payload).toMatchObject({ v: 1, ram_mb: 3072, disk_mb: 12288, autostart: true, eula: true });
  expect((await anon().rpc("redeem_agent_link", { p_code_hash: hash })).data).toBeNull();

  // Yükteki oturum bu bilgisayar için ayrı ve geçerli; tarayıcıdaki oturum etkilenmedi.
  const agentDb = anon();
  const { data: refreshed, error: refreshError } = await agentDb.auth.refreshSession({
    refresh_token: payload.refresh_token,
  });
  expect(refreshError).toBeNull();
  expect(refreshed.user?.id).toBe(payload.user_id);
  await page.goto("/hesap");
  await expect(page.getByRole("heading", { name: "Hesabım" })).toBeVisible();
});

test("giriş yapmadan gelinirse önce giriş, sonra aynı bağlama sayfası; uygulamasız açılınca indirme rehberi", async ({
  browser,
}) => {
  const u = `ui_bg2_${rand()}`;
  const first = await browser.newPage();
  await signup(first, u);
  await first.close();

  const page = await (await browser.newContext()).newPage();
  const link = appLink();
  await page.goto(link.url);
  await expect(page).toHaveURL(/\/giris$/);
  await login(page, `${u}@test.local`, "parola-12345");
  await expect(page.getByRole("heading", { name: "Bu bilgisayarı bağla" })).toBeVisible();
  await expect(page.getByText("Test PC", { exact: true })).toBeVisible();

  const fresh = await (await browser.newContext()).newPage();
  await login(fresh, `${u}@test.local`, "parola-12345");
  await expect(fresh.getByRole("heading", { name: "Sunucularım" })).toBeVisible();
  await fresh.goto("/bilgisayarim/bagla");
  await expect(fresh.getByText("Bu sayfa MC Rota uygulaması açılınca kendiliğinden gelir.")).toBeVisible();
});

test("bağlama sayfası telefonda yatay kaydırma olmadan kullanılabilir", async ({ browser }) => {
  const page = await (await browser.newContext({ viewport: { width: 390, height: 844 } })).newPage();
  await signup(page, `ui_bg3_${rand()}`);
  await page.goto(appLink().url);
  await expect(page.getByRole("heading", { name: "Bu bilgisayarı bağla" })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
});
