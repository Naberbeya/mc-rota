import { expect, test } from "@playwright/test";
import { login, mailLink, rand, signup } from "./helpers";

const pw = "parola-12345";

test("kayıt: şifre tekrarı, doğrulanmadan giriş yok, e-postayı yeniden gönder, doğrulayınca giriş", async ({ page }) => {
  const u = `ui_k_${rand()}`;
  const email = `${u}@test.local`;
  await page.goto("/giris?kayit=1");
  await page.getByLabel("Kullanıcı adı").fill(u);
  await page.getByLabel("E-posta").fill(email);
  await page.getByLabel("Şifre", { exact: true }).fill(pw);
  await page.getByLabel("Şifre (tekrar)", { exact: true }).fill("baska-sifre-1");
  await page.getByRole("button", { name: "Hesap oluştur" }).click();
  await expect(page.getByRole("alert").filter({ hasText: "Şifreler aynı değil." })).toBeVisible();

  await page.getByLabel("Şifre (tekrar)", { exact: true }).fill(pw);
  await page.getByRole("button", { name: "Hesap oluştur" }).click();
  await expect(page.getByText(`${email} adresine bir doğrulama bağlantısı gönderdik.`)).toBeVisible();

  // Doğrulamadan giriş denemesi açıklayıcı hata verir ve yeniden gönderilebilir.
  await login(page, email, pw);
  await expect(page.getByRole("alert").filter({ hasText: "E-posta adresini henüz doğrulamadın" })).toBeVisible();
  const before = Date.now() - 1000;
  await page.waitForTimeout(1500); // aynı adrese art arda e-posta için Supabase bekleme süresi
  await page.getByRole("button", { name: "Doğrulama e-postasını yeniden gönder" }).click();
  await expect(page.getByRole("status")).toHaveText("Doğrulama e-postası yeniden gönderildi.");

  await page.goto(await mailLink(email, "e-posta adresini doğrula", before));
  await expect(page.getByRole("heading", { name: "Sunucularım" })).toBeVisible();
  await expect(page.getByText(`Merhaba ${u}.`)).toBeVisible();

  // Aynı kullanıcı adı ikinci kez alınamaz.
  await page.getByRole("button", { name: "Çıkış" }).click();
  await page.goto("/giris?kayit=1");
  await page.getByLabel("Kullanıcı adı").fill(u);
  await expect(page.getByText("Bu kullanıcı adı alınmış.")).toBeVisible();
});

test("yanlış şifre ve şifre göster/gizle", async ({ page }) => {
  const u = `ui_w_${rand()}`;
  await signup(page, u);
  await page.getByRole("button", { name: "Çıkış" }).click();
  await login(page, `${u}@test.local`, "yanlis-sifre-1");
  await expect(page.getByRole("alert").filter({ hasText: "E-posta ya da şifre hatalı." })).toBeVisible();
  const input = page.getByLabel("Şifre", { exact: true });
  await expect(input).toHaveAttribute("type", "password");
  await page.getByRole("button", { name: "Şifre göster" }).click();
  await expect(input).toHaveAttribute("type", "text");
});

test("şifremi unuttum: e-postadaki bağlantıyla yeni şifre, eski şifre artık geçmez", async ({ page }) => {
  const u = `ui_f_${rand()}`;
  const email = `${u}@test.local`;
  await signup(page, u);
  await page.getByRole("button", { name: "Çıkış" }).click();
  await expect(page).toHaveURL(/\/giris$/);
  await expect(page.getByRole("tab", { name: "Giriş yap" })).toBeVisible();

  await page.goto("/giris");
  await page.getByRole("link", { name: "Şifremi unuttum" }).click();
  await expect(page.getByRole("heading", { name: "Şifremi unuttum" })).toBeVisible();
  await page.getByLabel("E-posta").fill(email);
  await expect(page.getByLabel("E-posta")).toHaveValue(email);
  const before = Date.now() - 1000;
  await page.waitForTimeout(1500);
  await page.getByRole("button", { name: "Bağlantı gönder" }).click();
  await expect(page.getByRole("region", { name: "Şifremi unuttum" })).toContainText(`${email} adresine kayıtlı bir hesap varsa`);

  await page.goto(await mailLink(email, "şifre yenileme", before));
  await expect(page.getByRole("heading", { name: "Yeni şifre belirle" })).toBeVisible();
  await page.getByLabel("Yeni şifre", { exact: true }).fill("yeni-sifre-123");
  await page.getByLabel("Yeni şifre (tekrar)", { exact: true }).fill("yeni-sifre-123");
  await page.getByRole("button", { name: "Şifreyi kaydet" }).click();
  await expect(page.getByText("Şifren değiştirildi. Yeni şifrenle giriş yapabilirsin.")).toBeVisible();

  await login(page, email, pw);
  await expect(page.getByRole("alert").filter({ hasText: "E-posta ya da şifre hatalı." })).toBeVisible();
  await login(page, email, "yeni-sifre-123");
  await expect(page.getByRole("heading", { name: "Sunucularım" })).toBeVisible();
});

test("geçersiz şifre yenileme bağlantısı açıklama gösterir", async ({ page }) => {
  await page.goto("/sifre-yenile#error=access_denied&error_code=otp_expired");
  await expect(page.getByText("Bu bağlantı geçersiz ya da süresi dolmuş.")).toBeVisible();
  await expect(page.getByRole("link", { name: "Yeni bağlantı iste" })).toBeVisible();
});

test("hesabım: şifre değiştir, e-posta değiştir (iki onay), hesabı sil", async ({ page }) => {
  const u = `ui_h_${rand()}`;
  const email = `${u}@test.local`;
  await signup(page, u);
  await page.getByRole("link", { name: "Hesabım" }).click();
  await expect(page.getByTestId("account-email")).toHaveText(email);

  // Şifre: mevcut şifre yanlışsa değişmez.
  const pwCard = page.getByRole("region", { name: "Şifre değiştir" });
  await pwCard.getByLabel("Mevcut şifre", { exact: true }).fill("yanlis-sifre-1");
  await pwCard.getByLabel("Yeni şifre", { exact: true }).fill("ikinci-sifre-1");
  await pwCard.getByLabel("Yeni şifre (tekrar)", { exact: true }).fill("ikinci-sifre-1");
  await pwCard.getByRole("button", { name: "Şifreyi değiştir" }).click();
  await expect(pwCard.getByRole("alert")).toHaveText("Mevcut şifre hatalı.");
  await pwCard.getByLabel("Mevcut şifre", { exact: true }).fill(pw);
  await pwCard.getByRole("button", { name: "Şifreyi değiştir" }).click();
  await expect(pwCard.getByRole("status")).toHaveText("Şifren değiştirildi.");

  // E-posta: eski ve yeni adrese gelen iki bağlantı onaylanınca değişir.
  const newEmail = `${u}_yeni@test.local`;
  const mailCard = page.getByRole("region", { name: "E-posta değiştir" });
  await mailCard.getByLabel("Yeni e-posta").fill(newEmail);
  const before = Date.now() - 1000;
  await mailCard.getByRole("button", { name: "E-postayı değiştir" }).click();
  await expect(mailCard.getByRole("status")).toContainText("hem eski hem yeni adresine");
  await page.goto(await mailLink(email, "e-posta değişikliğini onayla", before));
  await page.goto(await mailLink(newEmail, "e-posta değişikliğini onayla", before));
  await page.goto("/hesap");
  await expect(page.getByTestId("account-email")).toHaveText(newEmail);

  // Hesabı sil: kullanıcı adı yazılmadan düğme kapalı.
  const del = page.getByRole("region", { name: "Hesabı sil" });
  const btn = del.getByRole("button", { name: "Hesabımı kalıcı olarak sil" });
  await expect(btn).toBeDisabled();
  await del.getByLabel(/Onaylamak için kullanıcı adını yaz/).fill(u);
  await btn.click();
  await expect(page.getByText("Hesabın silindi.")).toBeVisible();
  await login(page, newEmail, "ikinci-sifre-1");
  await expect(page.getByRole("alert").filter({ hasText: "E-posta ya da şifre hatalı." })).toBeVisible();
});
