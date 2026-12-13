-- Ajan temiz kapanırken kendini hemen çevrimdışı işaretler; böylece panel ve diğer
-- ajanlar 60 sn beklemeden kopyanın erişilemez olduğunu bilir.
create function agent_offline(p_agent uuid) returns void
language plpgsql security definer set search_path = public as $$
begin
  update agents set last_seen = null where id = p_agent and owner_id = auth.uid();
  if not found then raise exception 'agent_not_found'; end if;
end;
$$;

revoke execute on function agent_offline(uuid) from anon, public;
grant execute on function agent_offline(uuid) to authenticated;
