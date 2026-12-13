-- MC Rota çekirdek şema.
-- Backend yalnızca metadata tutar: kullanıcı, grup, rol, davet, sunucu profili,
-- dünya sürüm metadatası, lease ve P2P sinyalleşmesi. Dosya tutulmaz.

create extension if not exists citext;

create type member_role as enum ('owner', 'admin', 'member');
create type invite_status as enum ('pending', 'accepted', 'declined', 'cancelled');
create type server_loader as enum ('vanilla', 'fabric', 'neoforge', 'forge');

-- ---------------------------------------------------------------------------
-- Tablolar
-- ---------------------------------------------------------------------------

create table profiles (
  id uuid primary key references auth.users (id) on delete cascade,
  username citext not null unique check (username ~ '^[a-z0-9_]{3,20}$'),
  created_at timestamptz not null default now()
);

create table groups (
  id uuid primary key default gen_random_uuid(),
  name text not null check (char_length(name) between 2 and 40),
  owner_id uuid not null references profiles (id) on delete cascade,
  created_at timestamptz not null default now()
);

create table group_members (
  group_id uuid not null references groups (id) on delete cascade,
  user_id uuid not null references profiles (id) on delete cascade,
  role member_role not null default 'member',
  can_host boolean not null default false,
  joined_at timestamptz not null default now(),
  primary key (group_id, user_id)
);

create table group_invites (
  id uuid primary key default gen_random_uuid(),
  group_id uuid not null references groups (id) on delete cascade,
  invitee_id uuid not null references profiles (id) on delete cascade,
  inviter_id uuid not null references profiles (id) on delete cascade,
  status invite_status not null default 'pending',
  created_at timestamptz not null default now(),
  responded_at timestamptz
);
create unique index group_invites_one_pending
  on group_invites (group_id, invitee_id) where status = 'pending';

create table server_profiles (
  group_id uuid primary key references groups (id) on delete cascade,
  mc_version text not null default '1.21.1' check (mc_version ~ '^[0-9]+\.[0-9]+(\.[0-9]+)?$'),
  loader server_loader not null default 'fabric',
  loader_version text check (loader_version is null or loader_version ~ '^[0-9A-Za-z.+_-]{1,40}$'),
  max_players int not null default 10 check (max_players between 1 and 100),
  -- [{project_id, version_id, name, filename, url, sha1, sha512, size, client_side, server_side}]
  mods jsonb not null default '[]'::jsonb check (jsonb_typeof(mods) = 'array' and jsonb_array_length(mods) <= 300),
  updated_at timestamptz not null default now(),
  updated_by uuid references profiles (id) on delete set null
);

-- Kullanıcının bilgisayarındaki yerel ajan. RAM/disk limitleri cihazda belirlenir,
-- burada sadece bilgi amaçlı raporlanır.
create table agents (
  id uuid primary key default gen_random_uuid(),
  owner_id uuid not null references profiles (id) on delete cascade default auth.uid(),
  name text not null check (char_length(name) between 1 and 40),
  platform text not null default '' check (char_length(platform) <= 40),
  ram_mb int not null default 0 check (ram_mb >= 0),
  disk_mb int not null default 0 check (disk_mb >= 0),
  last_seen timestamptz,
  created_at timestamptz not null default now()
);

create table world_versions (
  id uuid primary key default gen_random_uuid(),
  group_id uuid not null references groups (id) on delete cascade,
  version_no int not null check (version_no > 0),
  sha256 text not null check (sha256 ~ '^[0-9a-f]{64}$'),
  size_bytes bigint not null check (size_bytes > 0),
  base_version int not null check (base_version >= 0),
  created_by_agent uuid references agents (id) on delete set null,
  created_by_user uuid references profiles (id) on delete set null,
  created_at timestamptz not null default now(),
  unique (group_id, version_no)
);

-- Hangi ajanın diskinde hangi sürümün kopyası var.
create table world_replicas (
  version_id uuid not null references world_versions (id) on delete cascade,
  agent_id uuid not null references agents (id) on delete cascade,
  created_at timestamptz not null default now(),
  primary key (version_id, agent_id)
);

-- Grupta aynı anda tek host. group_id birincil anahtar olduğu için tek satır.
create table group_leases (
  group_id uuid primary key references groups (id) on delete cascade,
  lease_id uuid not null default gen_random_uuid(),
  agent_id uuid not null references agents (id) on delete cascade,
  user_id uuid not null references profiles (id) on delete cascade,
  base_version int not null,
  state text not null default 'starting' check (state in ('starting', 'running', 'stopping')),
  address text check (address is null or char_length(address) <= 120),
  acquired_at timestamptz not null default now(),
  heartbeat_at timestamptz not null default now(),
  expires_at timestamptz not null
);

-- Web panelinden kendi ajanına imzalı komut. Yalnızca iki komut türü vardır.
create table agent_commands (
  id uuid primary key,
  agent_id uuid not null references agents (id) on delete cascade,
  group_id uuid not null references groups (id) on delete cascade,
  issued_by uuid not null references profiles (id) on delete cascade default auth.uid(),
  kind text not null check (kind in ('start', 'stop')),
  allow_old boolean not null default false,
  nonce text not null check (nonce ~ '^[0-9a-f]{32}$'),
  issued_at_ms bigint not null,
  signature text not null check (signature ~ '^[0-9a-f]{64}$'),
  status text not null default 'pending' check (status in ('pending', 'accepted', 'done', 'rejected', 'failed')),
  result text check (result is null or char_length(result) <= 300),
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);

-- Ajanlar arası WebRTC sinyalleşmesi (SDP / ICE). Makine verisidir, kullanıcı mesajı değildir.
create table p2p_signals (
  id bigint generated always as identity primary key,
  group_id uuid not null references groups (id) on delete cascade,
  session_id uuid not null,
  from_agent uuid not null references agents (id) on delete cascade,
  to_agent uuid not null references agents (id) on delete cascade,
  kind text not null check (kind in ('offer', 'answer', 'candidate')),
  payload jsonb not null check (octet_length(payload::text) <= 16384),
  created_at timestamptz not null default now(),
  check (from_agent <> to_agent),
  check (
    (kind in ('offer', 'answer') and payload ?& array['type', 'sdp'] and payload - 'type' - 'sdp' = '{}'::jsonb)
    or (kind = 'candidate' and payload ? 'candidate' and payload - 'candidate' - 'sdpMid' - 'sdpMLineIndex' = '{}'::jsonb)
  )
);

-- Aktif sunucunun konsol logu (grup başına son 1000 satır).
create table server_logs (
  id bigint generated always as identity primary key,
  group_id uuid not null references groups (id) on delete cascade,
  lease_id uuid not null,
  line text not null check (char_length(line) <= 2000),
  created_at timestamptz not null default now()
);
create index server_logs_group_id_idx on server_logs (group_id, id desc);

-- ---------------------------------------------------------------------------
-- Yardımcı fonksiyonlar
-- ---------------------------------------------------------------------------

create function is_member(p_group uuid) returns boolean
language sql stable security definer set search_path = public as $$
  select exists (select 1 from group_members where group_id = p_group and user_id = auth.uid());
$$;

create function group_role(p_group uuid) returns member_role
language sql stable security definer set search_path = public as $$
  select role from group_members where group_id = p_group and user_id = auth.uid();
$$;

create function is_admin(p_group uuid) returns boolean
language sql stable security definer set search_path = public as $$
  select coalesce(group_role(p_group) in ('owner', 'admin'), false);
$$;

create function can_host(p_group uuid, p_user uuid default auth.uid()) returns boolean
language sql stable security definer set search_path = public as $$
  select exists (
    select 1 from group_members
    where group_id = p_group and user_id = p_user and (role = 'owner' or can_host)
  );
$$;

-- Çağıran kişiyle en az bir ortak grubu olan kullanıcı mı?
create function shares_group(p_user uuid) returns boolean
language sql stable security definer set search_path = public as $$
  select exists (
    select 1 from group_members a join group_members b using (group_id)
    where a.user_id = auth.uid() and b.user_id = p_user
  );
$$;

create function owns_agent(p_agent uuid) returns boolean
language sql stable security definer set search_path = public as $$
  select exists (select 1 from agents where id = p_agent and owner_id = auth.uid());
$$;

-- Ajanın sahibi verilen grubun üyesi mi?
create function agent_in_group(p_agent uuid, p_group uuid) returns boolean
language sql stable security definer set search_path = public as $$
  select exists (
    select 1 from agents a join group_members m on m.user_id = a.owner_id
    where a.id = p_agent and m.group_id = p_group
  );
$$;

create function latest_version(p_group uuid) returns int
language sql stable security definer set search_path = public as $$
  select coalesce(max(version_no), 0) from world_versions where group_id = p_group;
$$;

-- ---------------------------------------------------------------------------
-- Kayıt: kullanıcı adı auth metadata'sından profiles tablosuna
-- ---------------------------------------------------------------------------

create function handle_new_user() returns trigger
language plpgsql security definer set search_path = public as $$
begin
  insert into profiles (id, username)
  values (new.id, lower(new.raw_user_meta_data ->> 'username'));
  return new;
end;
$$;

create trigger on_auth_user_created
  after insert on auth.users
  for each row execute function handle_new_user();

create function username_available(p_username text) returns boolean
language sql stable security definer set search_path = public as $$
  select lower(p_username) ~ '^[a-z0-9_]{3,20}$'
     and not exists (select 1 from profiles where username = lower(p_username));
$$;

-- ---------------------------------------------------------------------------
-- RLS
-- ---------------------------------------------------------------------------

alter table profiles enable row level security;
alter table groups enable row level security;
alter table group_members enable row level security;
alter table group_invites enable row level security;
alter table server_profiles enable row level security;
alter table agents enable row level security;
alter table world_versions enable row level security;
alter table world_replicas enable row level security;
alter table group_leases enable row level security;
alter table agent_commands enable row level security;
alter table p2p_signals enable row level security;
alter table server_logs enable row level security;

-- Kullanıcı listesi dökülmez: yalnızca kendisi ve ortak gruptakiler görünür.
create policy profiles_select on profiles for select
  using (id = auth.uid() or shares_group(id));

create policy groups_select on groups for select using (is_member(id));

create policy members_select on group_members for select using (is_member(group_id));

-- Davetli kendi davetini, yöneticiler grubun davetlerini görür.
create policy invites_select on group_invites for select
  using (invitee_id = auth.uid() or is_admin(group_id));

create policy profiles_select_srv on server_profiles for select using (is_member(group_id));
create policy profiles_update_srv on server_profiles for update
  using (is_admin(group_id)) with check (is_admin(group_id));

create policy agents_select on agents for select
  using (owner_id = auth.uid() or shares_group(owner_id));
create policy agents_insert on agents for insert with check (owner_id = auth.uid());
create policy agents_update on agents for update
  using (owner_id = auth.uid()) with check (owner_id = auth.uid());
create policy agents_delete on agents for delete using (owner_id = auth.uid());

create policy versions_select on world_versions for select using (is_member(group_id));

create policy replicas_select on world_replicas for select
  using (exists (select 1 from world_versions v where v.id = version_id and is_member(v.group_id)));
create policy replicas_insert on world_replicas for insert
  with check (
    owns_agent(agent_id)
    and exists (select 1 from world_versions v where v.id = version_id and is_member(v.group_id))
  );
create policy replicas_delete on world_replicas for delete using (owns_agent(agent_id));

create policy leases_select on group_leases for select using (is_member(group_id));

-- Komutu yalnızca ajanın sahibi, kendi ajanına verebilir. Başlatma için host yetkisi gerekir.
create policy commands_select on agent_commands for select using (owns_agent(agent_id));
create policy commands_insert on agent_commands for insert
  with check (
    issued_by = auth.uid()
    and owns_agent(agent_id)
    and status = 'pending'
    and is_member(group_id)
    and (kind = 'stop' or can_host(group_id))
  );
create policy commands_update on agent_commands for update
  using (owns_agent(agent_id)) with check (owns_agent(agent_id));

create policy signals_select on p2p_signals for select
  using (owns_agent(to_agent) or owns_agent(from_agent));
create policy signals_insert on p2p_signals for insert
  with check (
    owns_agent(from_agent)
    and is_member(group_id)
    and agent_in_group(to_agent, group_id)
  );

create policy logs_select on server_logs for select using (is_member(group_id));
create policy logs_insert on server_logs for insert
  with check (
    exists (
      select 1 from group_leases l
      where l.group_id = server_logs.group_id and l.lease_id = server_logs.lease_id
        and l.user_id = auth.uid()
    )
  );

-- ---------------------------------------------------------------------------
-- Grup ve davet RPC'leri
-- ---------------------------------------------------------------------------

create function create_group(p_name text) returns uuid
language plpgsql security definer set search_path = public as $$
declare
  v_id uuid;
begin
  if auth.uid() is null then raise exception 'not_authenticated'; end if;
  insert into groups (name, owner_id) values (trim(p_name), auth.uid()) returning id into v_id;
  insert into group_members (group_id, user_id, role, can_host) values (v_id, auth.uid(), 'owner', true);
  insert into server_profiles (group_id, updated_by) values (v_id, auth.uid());
  return v_id;
end;
$$;

-- Kullanıcı adıyla tam eşleşmeli davet. Davet linki yoktur.
create function invite_user(p_group uuid, p_username text) returns uuid
language plpgsql security definer set search_path = public as $$
declare
  v_target uuid;
  v_id uuid;
begin
  if not is_admin(p_group) then raise exception 'forbidden'; end if;
  select id into v_target from profiles where username = lower(trim(p_username));
  if v_target is null then raise exception 'user_not_found'; end if;
  if exists (select 1 from group_members where group_id = p_group and user_id = v_target) then
    raise exception 'already_member';
  end if;
  if exists (select 1 from group_invites where group_id = p_group and invitee_id = v_target and status = 'pending') then
    raise exception 'already_invited';
  end if;
  insert into group_invites (group_id, invitee_id, inviter_id)
  values (p_group, v_target, auth.uid()) returning id into v_id;
  return v_id;
end;
$$;

-- Davetli, grubu görmeden önce yalnızca grup adını ve davet edeni görür.
create function my_pending_invites()
returns table (invite_id uuid, group_id uuid, group_name text, inviter_username text, created_at timestamptz)
language sql stable security definer set search_path = public as $$
  select i.id, i.group_id, g.name, p.username::text, i.created_at
  from group_invites i
  join groups g on g.id = i.group_id
  join profiles p on p.id = i.inviter_id
  where i.invitee_id = auth.uid() and i.status = 'pending'
  order by i.created_at desc;
$$;

-- Yöneticiler için grubun bekleyen davetleri (davet edilenin kullanıcı adıyla).
create function group_pending_invites(p_group uuid)
returns table (invite_id uuid, invitee_username text, created_at timestamptz)
language sql stable security definer set search_path = public as $$
  select i.id, p.username::text, i.created_at
  from group_invites i join profiles p on p.id = i.invitee_id
  where i.group_id = p_group and i.status = 'pending' and is_admin(p_group)
  order by i.created_at desc;
$$;

create function respond_invite(p_invite uuid, p_accept boolean) returns void
language plpgsql security definer set search_path = public as $$
declare
  v_inv group_invites;
begin
  select * into v_inv from group_invites
  where id = p_invite and invitee_id = auth.uid() and status = 'pending'
  for update;
  if not found then raise exception 'invite_not_found'; end if;
  update group_invites
  set status = case when p_accept then 'accepted'::invite_status else 'declined'::invite_status end,
      responded_at = now()
  where id = p_invite;
  if p_accept then
    insert into group_members (group_id, user_id, role) values (v_inv.group_id, auth.uid(), 'member')
    on conflict do nothing;
  end if;
end;
$$;

create function cancel_invite(p_invite uuid) returns void
language plpgsql security definer set search_path = public as $$
begin
  update group_invites set status = 'cancelled', responded_at = now()
  where id = p_invite and status = 'pending' and is_admin(group_id);
  if not found then raise exception 'invite_not_found'; end if;
end;
$$;

-- Sahip herkesi, yönetici yalnızca üyeleri çıkarabilir. Sahip çıkarılamaz.
-- Kullanıcı kendi isteğiyle de ayrılabilir (sahip hariç).
create function remove_member(p_group uuid, p_user uuid) returns void
language plpgsql security definer set search_path = public as $$
declare
  v_target_role member_role;
  v_my_role member_role := group_role(p_group);
begin
  select role into v_target_role from group_members where group_id = p_group and user_id = p_user;
  if v_target_role is null then raise exception 'not_member'; end if;
  if v_target_role = 'owner' then raise exception 'cannot_remove_owner'; end if;
  if p_user <> auth.uid() then
    if v_my_role is null or v_my_role = 'member' then raise exception 'forbidden'; end if;
    if v_my_role = 'admin' and v_target_role <> 'member' then raise exception 'forbidden'; end if;
  end if;
  delete from group_members where group_id = p_group and user_id = p_user;
end;
$$;

create function set_member_role(p_group uuid, p_user uuid, p_role member_role) returns void
language plpgsql security definer set search_path = public as $$
begin
  if group_role(p_group) is distinct from 'owner' then raise exception 'forbidden'; end if;
  if p_role = 'owner' then raise exception 'forbidden'; end if;
  update group_members set role = p_role
  where group_id = p_group and user_id = p_user and role <> 'owner';
  if not found then raise exception 'not_member'; end if;
end;
$$;

create function set_can_host(p_group uuid, p_user uuid, p_can_host boolean) returns void
language plpgsql security definer set search_path = public as $$
begin
  if not is_admin(p_group) then raise exception 'forbidden'; end if;
  update group_members set can_host = p_can_host
  where group_id = p_group and user_id = p_user and role <> 'owner';
  if not found then raise exception 'not_member'; end if;
end;
$$;

-- ---------------------------------------------------------------------------
-- Ajan, lease ve sürüm RPC'leri
-- ---------------------------------------------------------------------------

create function agent_heartbeat(p_agent uuid, p_ram_mb int, p_disk_mb int) returns void
language plpgsql security definer set search_path = public as $$
begin
  update agents set last_seen = now(), ram_mb = p_ram_mb, disk_mb = p_disk_mb
  where id = p_agent and owner_id = auth.uid();
  if not found then raise exception 'agent_not_found'; end if;
end;
$$;

-- Atomik lease alma. Süresi dolmamış başka bir lease varsa reddedilir.
-- p_base_version en güncel sürüm değilse, p_allow_old olmadan reddedilir.
create function acquire_lease(p_group uuid, p_agent uuid, p_base_version int, p_allow_old boolean default false)
returns group_leases
language plpgsql security definer set search_path = public as $$
declare
  v_latest int := latest_version(p_group);
  v_row group_leases;
begin
  if not owns_agent(p_agent) then raise exception 'agent_not_found'; end if;
  if not can_host(p_group) then raise exception 'forbidden'; end if;
  if p_base_version > v_latest or p_base_version < 0 then raise exception 'invalid_version'; end if;
  if p_base_version < v_latest and not p_allow_old then raise exception 'stale_version'; end if;
  if p_base_version > 0 and not exists (
    select 1 from world_versions where group_id = p_group and version_no = p_base_version
  ) then raise exception 'invalid_version'; end if;

  insert into group_leases (group_id, agent_id, user_id, base_version, expires_at)
  values (p_group, p_agent, auth.uid(), p_base_version, now() + interval '45 seconds')
  on conflict (group_id) do update
    set lease_id = gen_random_uuid(), agent_id = excluded.agent_id, user_id = excluded.user_id,
        base_version = excluded.base_version, state = 'starting', address = null,
        acquired_at = now(), heartbeat_at = now(), expires_at = excluded.expires_at
    where group_leases.expires_at < now()
  returning * into v_row;

  if v_row.lease_id is null then raise exception 'lease_held'; end if;
  return v_row;
end;
$$;

-- Lease'i uzatır. Lease kaybedilmişse false döner; ajan sunucuyu hemen durdurmalıdır.
create function heartbeat_lease(p_lease uuid, p_state text, p_address text) returns boolean
language plpgsql security definer set search_path = public as $$
begin
  update group_leases
  set heartbeat_at = now(), expires_at = now() + interval '45 seconds',
      state = p_state, address = p_address
  where lease_id = p_lease and user_id = auth.uid() and expires_at > now();
  return found;
end;
$$;

-- Lease sahibi yeni dünya sürümünü yayınlar ve kendi kopyasını kaydeder.
create function publish_version(p_lease uuid, p_sha256 text, p_size bigint) returns int
language plpgsql security definer set search_path = public as $$
declare
  v_lease group_leases;
  v_no int;
  v_id uuid;
begin
  select * into v_lease from group_leases where lease_id = p_lease and user_id = auth.uid() for update;
  if not found then raise exception 'lease_not_held'; end if;
  v_no := latest_version(v_lease.group_id) + 1;
  insert into world_versions (group_id, version_no, sha256, size_bytes, base_version, created_by_agent, created_by_user)
  values (v_lease.group_id, v_no, p_sha256, p_size, v_lease.base_version, v_lease.agent_id, auth.uid())
  returning id into v_id;
  insert into world_replicas (version_id, agent_id) values (v_id, v_lease.agent_id);
  return v_no;
end;
$$;

create function release_lease(p_lease uuid) returns void
language sql security definer set search_path = public as $$
  delete from group_leases where lease_id = p_lease and user_id = auth.uid();
$$;

-- Grup başına son 1000 log satırını tut; eski sinyalleri temizle.
create function trim_server_logs() returns trigger
language plpgsql security definer set search_path = public as $$
begin
  delete from server_logs
  where group_id = new.group_id
    and id < (select min(id) from (
      select id from server_logs where group_id = new.group_id order by id desc limit 1000
    ) t);
  return null;
end;
$$;
create trigger server_logs_trim after insert on server_logs
  for each row execute function trim_server_logs();

create function trim_p2p_signals() returns trigger
language plpgsql security definer set search_path = public as $$
begin
  delete from p2p_signals where created_at < now() - interval '10 minutes';
  return null;
end;
$$;
create trigger p2p_signals_trim after insert on p2p_signals
  for each statement execute function trim_p2p_signals();

-- ---------------------------------------------------------------------------
-- Yetkiler
-- ---------------------------------------------------------------------------

revoke all on all tables in schema public from anon;
revoke execute on all functions in schema public from anon, public;
grant execute on function username_available(text) to anon, authenticated;
grant execute on all functions in schema public to authenticated;
revoke execute on function handle_new_user() from authenticated;

-- Yalnızca RPC üzerinden değiştirilen tablolar için doğrudan yazmayı kapat.
revoke insert, update, delete on profiles, groups, group_members, group_invites,
  world_versions, group_leases from authenticated;
revoke insert, delete on server_profiles from authenticated;
revoke update, delete on p2p_signals, server_logs from authenticated;
revoke update, delete on agent_commands from authenticated;
grant update (status, result, updated_at) on agent_commands to authenticated;
revoke update on agents from authenticated;
grant update (name, platform) on agents to authenticated;
revoke update on server_profiles from authenticated;
grant update (mc_version, loader, loader_version, max_players, mods, updated_at, updated_by)
  on server_profiles to authenticated;

-- ---------------------------------------------------------------------------
-- Realtime
-- ---------------------------------------------------------------------------

alter publication supabase_realtime add table
  group_members, group_invites, server_profiles, agents, world_versions, world_replicas,
  group_leases, agent_commands, p2p_signals, server_logs;
