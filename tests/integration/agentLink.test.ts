import { linkCodeHash } from "@mc-rota/shared";
import pg from "pg";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { anon, newUser, rpcError } from "./helpers";

// "Bu bilgisayarı bağla" kaydı: tek kullanımlık, 10 dakikalık, kimse doğrudan okuyamaz.
const sql = new pg.Client({ connectionString: "postgresql://postgres:postgres@127.0.0.1:54322/postgres" });
beforeAll(() => sql.connect());
afterAll(() => sql.end());

const code = () => Buffer.from(crypto.getRandomValues(new Uint8Array(32))).toString("base64url");
const redeem = async (hash: string) => {
  const { data, error } = await anon().rpc("redeem_agent_link", { p_code_hash: hash });
  if (error) throw error;
  return data as string | null;
};

describe("bilgisayar bağlama kaydı", () => {
  it("bir kez okunur ve silinir; yanlış kodla hiçbir şey dönmez", async () => {
    const a = await newUser("lnk");
    const hash = await linkCodeHash(code());
    expect(await rpcError(a.db, "create_agent_link", { p_code_hash: hash, p_payload: "sifreli-yuk" })).toBeNull();
    expect(await redeem(await linkCodeHash(code()))).toBeNull();
    expect(await redeem(hash)).toBe("sifreli-yuk");
    expect(await redeem(hash)).toBeNull();
  });

  it("10 dakikadan eski kayıt okunamaz", async () => {
    const a = await newUser("lnk");
    const hash = await linkCodeHash(code());
    expect(await rpcError(a.db, "create_agent_link", { p_code_hash: hash, p_payload: "x" })).toBeNull();
    await sql.query("update agent_links set expires_at = now() - interval '1 second' where code_hash = $1", [hash]);
    expect(await redeem(hash)).toBeNull();
  });

  it("tabloya doğrudan erişim yok; oturumsuz kayıt açılamaz; başkasının kaydı ezilemez", async () => {
    const a = await newUser("lnk");
    const b = await newUser("lnk");
    const hash = await linkCodeHash(code());
    expect(await rpcError(a.db, "create_agent_link", { p_code_hash: hash, p_payload: "a-yuku" })).toBeNull();
    expect((await a.db.from("agent_links").select("*")).error).not.toBeNull();
    expect((await anon().from("agent_links").select("*")).error).not.toBeNull();
    expect((await b.db.from("agent_links").insert({ code_hash: hash, owner_id: b.id, payload: "x" })).error).not.toBeNull();
    expect(await rpcError(anon(), "create_agent_link", { p_code_hash: await linkCodeHash(code()), p_payload: "x" })).not.toBeNull();
    expect(await rpcError(b.db, "create_agent_link", { p_code_hash: hash, p_payload: "b-yuku" })).toBe("forbidden");
    // Sahibi formu yeniden gönderebilir.
    expect(await rpcError(a.db, "create_agent_link", { p_code_hash: hash, p_payload: "a-yuku-2" })).toBeNull();
    expect(await redeem(hash)).toBe("a-yuku-2");
  });

  it("geçersiz özet ve aşırı büyük yük reddedilir", async () => {
    const a = await newUser("lnk");
    expect(await rpcError(a.db, "create_agent_link", { p_code_hash: "kod", p_payload: "x" })).not.toBeNull();
    const hash = await linkCodeHash(code());
    expect(await rpcError(a.db, "create_agent_link", { p_code_hash: hash, p_payload: "x".repeat(9000) })).not.toBeNull();
  });
});
