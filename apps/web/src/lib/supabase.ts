"use client";

import { createClient, type SupabaseClient } from "@supabase/supabase-js";

let client: SupabaseClient | null = null;

export function supabase(): SupabaseClient {
  if (!client) {
    client = createClient(
      process.env.NEXT_PUBLIC_SUPABASE_URL!,
      process.env.NEXT_PUBLIC_SUPABASE_ANON_KEY!,
    );
  }
  return client;
}

/**
 * Bu tarayıcının oturumuna dokunmayan, kaydedilmeyen ayrı istemci. "Bu bilgisayarı bağla"
 * sayfası MC Rota uygulaması için ayrı bir oturum açarken kullanır.
 */
export function isolatedClient(): SupabaseClient {
  return createClient(process.env.NEXT_PUBLIC_SUPABASE_URL!, process.env.NEXT_PUBLIC_SUPABASE_ANON_KEY!, {
    auth: { persistSession: false, autoRefreshToken: false, storageKey: `mcrota-isolated-${crypto.randomUUID()}` },
  });
}

const ERRORS: Record<string, string> = {
  forbidden: "Bu işlem için yetkin yok.",
  user_not_found: "Bu kullanıcı adıyla bir hesap bulunamadı.",
  already_member: "Bu kişi zaten grupta.",
  already_invited: "Bu kişiye zaten bekleyen bir davet var.",
  invite_not_found: "Davet bulunamadı ya da artık geçerli değil.",
  cannot_remove_owner: "Grubun sahibi çıkarılamaz.",
  not_member: "Bu kişi grupta değil.",
  lease_held: "Grupta şu an başka biri host.",
  stale_version: "En güncel dünya sende yok.",
  "Invalid login credentials": "E-posta ya da şifre hatalı.",
  "Email not confirmed": "E-posta adresini henüz doğrulamadın. Gelen kutuna gönderdiğimiz bağlantıya tıkla.",
  "User already registered": "Bu e-posta ile zaten bir hesap var. Giriş yapmayı ya da şifreni yenilemeyi dene.",
  "Password should be at least 8 characters.": "Şifre en az 8 karakter olmalı.",
  "New password should be different from the old password.": "Yeni şifre eskisiyle aynı olamaz.",
  "Email rate limit exceeded": "Çok fazla e-posta istendi. Biraz bekleyip tekrar dene.",
  "email rate limit exceeded": "Çok fazla e-posta istendi. Biraz bekleyip tekrar dene.",
  "Unable to validate email address: invalid format": "Geçerli bir e-posta adresi yaz.",
  "A user with this email address has already been registered": "Bu e-posta başka bir hesapta kullanılıyor.",
  "Auth session missing!": "Oturumun sona erdi. Yeniden giriş yap.",
  hosting_active: "Şu an bir sunucuyu sen açık tutuyorsun. Önce sunucuyu durdur.",
};

export function errorText(e: unknown): string {
  const msg = e && typeof e === "object" && "message" in e ? String(e.message) : String(e);
  const wait = /only request this after (\d+) seconds/.exec(msg);
  if (wait) return `Güvenlik için ${Math.max(1, Number(wait[1]))} saniye bekleyip tekrar dene.`;
  return ERRORS[msg] ?? msg;
}
