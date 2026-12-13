import { describe, expect, it } from "vitest";
import { admin, anon, must, newUser, rpcError } from "./helpers";

describe("üyelik kuralları (sunucu tarafı)", () => {
  it("doğrulanmamış e-postayla giriş yapılamaz; 8 karakterden kısa şifre reddedilir", async () => {
    const email = `unconf_${Date.now()}@test.local`;
    const su = await anon().auth.signUp({ email, password: "parola-12345", options: { data: { username: `uc_${Date.now() % 1e8}` } } });
    expect(su.error).toBeNull();
    expect(su.data.session).toBeNull();
    const si = await anon().auth.signInWithPassword({ email, password: "parola-12345" });
    expect(si.error?.message).toBe("Email not confirmed");

    const short = await anon().auth.signUp({ email: `short_${Date.now()}@test.local`, password: "1234567" });
    expect(short.error).not.toBeNull();
  });

  it("hesap silinince profil, sahibi olduğu sunucu, ajanı ve üyelikleri silinir", async () => {
    const a = await newUser("del");
    const b = await newUser("delb");
    const own = await must(a.db.rpc("create_group", { p_name: "Silinecek" }));
    const other = await must(b.db.rpc("create_group", { p_name: "Kalacak" }));
    await must(b.db.rpc("invite_user", { p_group: other, p_username: a.username }));
    const [inv] = await must(a.db.rpc("my_pending_invites"));
    await must(a.db.rpc("respond_invite", { p_invite: inv.invite_id, p_accept: true }));
    await must(a.db.from("agents").insert({ name: "pc" }));

    await must(a.db.rpc("delete_my_account"));

    const db = admin();
    expect((await db.from("profiles").select("id").eq("id", a.id)).data).toEqual([]);
    expect((await db.from("groups").select("id").eq("id", own)).data).toEqual([]);
    expect((await db.from("agents").select("id").eq("owner_id", a.id)).data).toEqual([]);
    expect((await db.from("group_members").select("user_id").eq("group_id", other)).data).toEqual([
      { user_id: b.id },
    ]);
    const relogin = await anon().auth.signInWithPassword({ email: a.email, password: a.password });
    expect(relogin.error).not.toBeNull();
  });

  it("sunucu açıkken (lease sahibiyken) hesap silinemez", async () => {
    const a = await newUser("delh");
    const g = await must(a.db.rpc("create_group", { p_name: "Açık" }));
    const [agent] = await must(a.db.from("agents").insert({ name: "pc" }).select("id"));
    await must(a.db.rpc("acquire_lease", { p_group: g, p_agent: agent.id, p_base_version: 0 }));
    expect(await rpcError(a.db, "delete_my_account", {})).toBe("hosting_active");
  });
});
