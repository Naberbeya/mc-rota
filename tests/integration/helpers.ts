import { readFileSync } from "node:fs";
import { createClient, type SupabaseClient } from "@supabase/supabase-js";

// Kök .env dosyası (pnpm db:start sonrası doldurulur).
const env = Object.fromEntries(
  readFileSync(new URL("../../.env", import.meta.url), "utf8")
    .split("\n")
    .filter((l) => l.includes("="))
    .map((l) => [l.slice(0, l.indexOf("=")), l.slice(l.indexOf("=") + 1)]),
);

export const URL_ = env.SUPABASE_URL;
export const ANON = env.SUPABASE_ANON_KEY;
export const SERVICE = env.SUPABASE_SERVICE_ROLE_KEY;

export const admin = () =>
  createClient(URL_, SERVICE, { auth: { persistSession: false, autoRefreshToken: false } });

export const anon = () =>
  createClient(URL_, ANON, { auth: { persistSession: false, autoRefreshToken: false } });

export interface TestUser {
  id: string;
  username: string;
  email: string;
  password: string;
  db: SupabaseClient;
}

const rand = () => Math.random().toString(36).slice(2, 8);

export async function newUser(prefix = "u"): Promise<TestUser> {
  const username = `${prefix}_${rand()}`;
  const email = `${username}@test.local`;
  const password = `pw-${rand()}-${rand()}`;
  // E-posta doğrulaması açık: test kullanıcıları yönetici API'siyle doğrulanmış oluşturulur.
  const { data, error } = await admin().auth.admin.createUser({
    email,
    password,
    email_confirm: true,
    user_metadata: { username },
  });
  if (error) throw error;
  const db = anon();
  const signIn = await db.auth.signInWithPassword({ email, password });
  if (signIn.error) throw signIn.error;
  return { id: data.user.id, username, email, password, db };
}

/** RPC hatasının mesajını döndürür (başarılıysa null). */
export async function rpcError(db: SupabaseClient, fn: string, args: Record<string, unknown>) {
  const { error } = await db.rpc(fn, args);
  return error?.message ?? null;
}

/** Hata varsa fırlatır. Void RPC'ler null döndürür; çağıran taraf bunu kullanmaz. */
export async function must<T>(p: PromiseLike<{ data: T; error: unknown }>): Promise<NonNullable<T>> {
  const { data, error } = await p;
  if (error) throw error;
  return data as NonNullable<T>;
}
