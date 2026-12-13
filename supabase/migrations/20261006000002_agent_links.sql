-- "Bu bilgisayarı bağla": site, MC Rota uygulamasına bu bilgisayar için açtığı oturumu
-- ve ayarları kısa ömürlü, şifreli bir kayıtla iletir. Kayıt kodun SHA-256 özetiyle
-- bulunur; yük koddan türetilen anahtarla şifrelidir (packages/shared/src/link.ts).
-- Backend kodu ve yükün içeriğini görmez. Kayıt bir kez okunur ve silinir; 10 dakikada
-- geçersiz olur. Tabloya doğrudan erişim yoktur, yalnızca aşağıdaki iki fonksiyon.
create table agent_links (
  code_hash text primary key check (code_hash ~ '^[0-9a-f]{64}$'),
  owner_id uuid not null references profiles (id) on delete cascade,
  payload text not null check (char_length(payload) between 1 and 8192),
  expires_at timestamptz not null default now() + interval '10 minutes',
  created_at timestamptz not null default now()
);
alter table agent_links enable row level security;
revoke all on agent_links from anon, authenticated;

create function create_agent_link(p_code_hash text, p_payload text) returns void
language plpgsql security definer set search_path = public as $$
begin
  if auth.uid() is null then raise exception 'forbidden'; end if;
  delete from agent_links where expires_at < now();
  -- Aynı kodla ikinci kayıt yalnızca kaydın sahibi tarafından (ör. formu yeniden gönderme) yenilenebilir.
  insert into agent_links (code_hash, owner_id, payload)
  values (p_code_hash, auth.uid(), p_payload)
  on conflict (code_hash) do update
    set payload = excluded.payload, expires_at = now() + interval '10 minutes'
    where agent_links.owner_id = auth.uid();
  if not found then raise exception 'forbidden'; end if;
end;
$$;

-- Uygulama henüz oturum açmamıştır: anon çağırır. Kaydı döndürür ve siler (tek kullanım).
create function redeem_agent_link(p_code_hash text) returns text
language plpgsql security definer set search_path = public as $$
declare
  v text;
begin
  delete from agent_links where code_hash = p_code_hash and expires_at > now() returning payload into v;
  return v;
end;
$$;

revoke execute on function create_agent_link(text, text) from anon, public;
grant execute on function create_agent_link(text, text) to authenticated;
revoke execute on function redeem_agent_link(text) from public;
grant execute on function redeem_agent_link(text) to anon, authenticated;
