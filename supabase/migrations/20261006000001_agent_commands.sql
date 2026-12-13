-- Bilgisayarın kendisine verilen imzalı komutlar: bellek/disk sınırını değiştirmek
-- ("settings") ve MC Rota uygulamasını kapatmak ("quit"). Bunlar bir gruba ait
-- değildir (group_id boş) ve yalnızca bilgisayarın sahibi verebilir.
alter table agent_commands alter column group_id drop not null;

alter table agent_commands drop constraint agent_commands_kind_check;
alter table agent_commands add constraint agent_commands_kind_check
  check (kind in ('start', 'stop', 'console', 'settings', 'quit'));
alter table agent_commands add constraint agent_commands_group_kind
  check ((kind in ('settings', 'quit')) = (group_id is null));

alter table agent_commands drop constraint agent_commands_arg_kind;
alter table agent_commands add constraint agent_commands_arg_kind
  check ((kind in ('console', 'settings')) = (arg is not null));

drop policy commands_insert on agent_commands;
create policy commands_insert on agent_commands for insert
  with check (
    issued_by = auth.uid()
    and owns_agent(agent_id)
    and status = 'pending'
    and (
      (group_id is null and kind in ('settings', 'quit'))
      or (group_id is not null and is_member(group_id) and (kind = 'stop' or can_host(group_id)))
    )
  );

-- Sitedeki bellek kaydırıcısının üst sınırı için bilgisayarın toplam belleği.
alter table agents add column total_ram_mb int not null default 0 check (total_ram_mb >= 0);

drop function agent_heartbeat(uuid, int, int);
create function agent_heartbeat(p_agent uuid, p_ram_mb int, p_disk_mb int, p_total_ram_mb int default 0) returns void
language plpgsql security definer set search_path = public as $$
begin
  update agents set last_seen = now(), ram_mb = p_ram_mb, disk_mb = p_disk_mb,
    total_ram_mb = coalesce(nullif(p_total_ram_mb, 0), total_ram_mb)
  where id = p_agent and owner_id = auth.uid();
  if not found then raise exception 'agent_not_found'; end if;
end;
$$;
revoke execute on function agent_heartbeat(uuid, int, int, int) from anon, public;
grant execute on function agent_heartbeat(uuid, int, int, int) to authenticated;
