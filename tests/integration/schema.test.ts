import pg from "pg";
import { afterAll, beforeAll, describe, expect, it } from "vitest";

// Yerel Supabase veritabanına doğrudan bağlanıp şemanın sabit kararlara uyduğunu kanıtlar.
const client = new pg.Client({ connectionString: "postgresql://postgres:postgres@127.0.0.1:54322/postgres" });
beforeAll(() => client.connect());
afterAll(() => client.end());

const q = async (sql: string) => (await client.query(sql)).rows;

describe("backend'de dosya ve mesaj yok", () => {
  it("public şemadaki tablolar yalnızca metadata tablolarıdır", async () => {
    const rows = await q(
      "select table_name from information_schema.tables where table_schema = 'public' order by 1",
    );
    expect(rows.map((r) => r.table_name)).toEqual([
      "agent_commands", "agent_links", "agents", "group_invites", "group_leases", "group_members", "groups",
      "p2p_signals", "profiles", "server_logs", "server_profiles", "world_replicas", "world_versions",
    ]);
  });

  it("hiçbir sütun dosya içeriği (bytea / büyük metin) tutmaz", async () => {
    const bytea = await q(
      "select table_name, column_name from information_schema.columns where table_schema = 'public' and data_type = 'bytea'",
    );
    expect(bytea).toEqual([]);
    // Serbest metin/json sütunlarının hepsinde uzunluk sınırı (check) olmalı.
    const unbounded = await q(`
      select c.table_name, c.column_name from information_schema.columns c
      where c.table_schema = 'public' and c.data_type in ('text', 'jsonb')
        and c.column_name not in ('sha256', 'nonce', 'signature', 'kind', 'state', 'status', 'platform', 'name')
        and not exists (
          select 1 from information_schema.constraint_column_usage u
          join information_schema.check_constraints k on k.constraint_name = u.constraint_name
          where u.table_schema = 'public' and u.table_name = c.table_name and u.column_name = c.column_name
        )`);
    expect(unbounded).toEqual([]);
  });

  it("mesajlaşma tablosu, fonksiyonu ya da uç noktası yok", async () => {
    const tables = await q(
      "select table_schema, table_name from information_schema.tables where table_name ~* '(message|chat|comment|mesaj|sohbet|yorum)' and table_schema not in ('pg_catalog', 'information_schema', 'realtime', '_realtime')",
    );
    expect(tables).toEqual([]);
    const fns = await q(
      "select proname from pg_proc p join pg_namespace n on n.oid = p.pronamespace where n.nspname = 'public' and proname ~* '(message|chat|comment|mesaj|sohbet|yorum)'",
    );
    expect(fns).toEqual([]);
  });

  it("Supabase Storage kapalı: depolama şemasında kova ya da nesne yok", async () => {
    // Storage servisi hiç başlatılmadığı için nesne/kova tabloları oluşmaz.
    const [t] = await q("select to_regclass('storage.objects') as objects, to_regclass('storage.buckets') as buckets");
    expect(t).toEqual({ objects: null, buckets: null });
    const res = await fetch("http://127.0.0.1:54321/storage/v1/bucket");
    expect(res.ok).toBe(false);
  });

  it("dünya sürümü yalnızca özet, boyut ve sürüm no tutar", async () => {
    const cols = await q(
      "select column_name from information_schema.columns where table_schema = 'public' and table_name = 'world_versions' order by ordinal_position",
    );
    expect(cols.map((c) => c.column_name)).toEqual([
      "id", "group_id", "version_no", "sha256", "size_bytes", "base_version", "created_by_agent", "created_by_user", "created_at",
    ]);
  });

  it("tüm public tablolarda RLS açık", async () => {
    const rows = await q(
      "select relname from pg_class c join pg_namespace n on n.oid = c.relnamespace where n.nspname = 'public' and c.relkind = 'r' and not c.relrowsecurity",
    );
    expect(rows).toEqual([]);
  });
});
