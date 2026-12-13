-- Panelden, host bilgisayarın kendi tarayıcısından imzalı Minecraft konsol komutu
-- (Aternos'taki konsol gibi). İşletim sistemi komutu değildir; ajan yalnızca
-- çalışan sunucunun konsoluna tek satır yazar.
alter table agent_commands drop constraint agent_commands_kind_check;
alter table agent_commands add constraint agent_commands_kind_check
  check (kind in ('start', 'stop', 'console'));
alter table agent_commands add column arg text
  check (arg is null or (char_length(arg) between 1 and 256 and arg !~ '[\r\n]'));
alter table agent_commands add constraint agent_commands_arg_kind
  check ((kind = 'console') = (arg is not null));
