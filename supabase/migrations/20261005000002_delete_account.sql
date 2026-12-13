-- Kullanıcı kendi hesabını siler. Profil, sahibi olduğu sunucular (ve onların
-- üyelik, sürüm, lease kayıtları), ajanları ve davetleri cascade ile silinir.
-- Çalışan bir sunucunun host'uysa önce durdurması gerekir.
create function delete_my_account() returns void
language plpgsql security definer set search_path = public, auth as $$
begin
  if auth.uid() is null then raise exception 'not_authenticated'; end if;
  if exists (select 1 from group_leases where user_id = auth.uid() and expires_at > now()) then
    raise exception 'hosting_active';
  end if;
  delete from auth.users where id = auth.uid();
end;
$$;

revoke execute on function delete_my_account() from anon, public;
grant execute on function delete_my_account() to authenticated;
