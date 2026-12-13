-- Profilde loader sürümü boşsa ilk host olan ajan kurduğu sürümü sabitler; böylece
-- sonraki hostlar ve oyunculara verilen .mrpack aynı loader sürümünü kullanır.
create function pin_loader_version(p_lease uuid, p_version text) returns void
language plpgsql security definer set search_path = public as $$
declare
  v_group uuid;
begin
  select group_id into v_group from group_leases
  where lease_id = p_lease and user_id = auth.uid() and expires_at > now();
  if v_group is null then raise exception 'lease_not_held'; end if;
  update server_profiles set loader_version = p_version, updated_at = now()
  where group_id = v_group and loader_version is null and loader <> 'vanilla';
end;
$$;

revoke execute on function pin_loader_version(uuid, text) from anon, public;
grant execute on function pin_loader_version(uuid, text) to authenticated;
