"use client";

import { useCallback, useEffect, useState } from "react";
import {
  addModWithDeps,
  latestLoaderVersion,
  recheckMods,
  searchMods,
  type Loader,
  type ModEntry,
  type ModSearchHit,
} from "@mc-rota/shared";
import { downloadMrpack } from "@/lib/mrpack";
import { errorText, supabase } from "@/lib/supabase";
import type { GroupCtx } from "./page";

export interface Profile {
  mc_version: string;
  loader: Loader;
  loader_version: string | null;
  max_players: number;
  mods: ModEntry[];
}

const LOADERS: { value: Loader; label: string }[] = [
  { value: "fabric", label: "Fabric" },
  { value: "neoforge", label: "NeoForge" },
  { value: "forge", label: "Forge" },
  { value: "vanilla", label: "Vanilla (modsuz)" },
];

const sideLabel = (m: ModEntry) =>
  m.client_side === "unsupported" ? "yalnızca sunucu" : m.server_side === "unsupported" ? "yalnızca oyuncu" : null;

export function ServerProfile({ ctx, latestVersion, part }: { ctx: GroupCtx; latestVersion: number; part: "settings" | "mods" }) {
  const isAdmin = ctx.myRole !== "member";
  const [profile, setProfile] = useState<Profile | null>(null);
  const [draft, setDraft] = useState<Pick<Profile, "mc_version" | "loader" | "max_players"> | null>(null);
  const [mcVersions, setMcVersions] = useState<string[]>([]);
  const [query, setQuery] = useState("");
  const [hits, setHits] = useState<ModSearchHit[] | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const load = useCallback(async () => {
    const { data } = await supabase()
      .from("server_profiles")
      .select("mc_version, loader, loader_version, max_players, mods")
      .eq("group_id", ctx.groupId)
      .single();
    if (data) {
      setProfile(data as Profile);
      setDraft({ mc_version: data.mc_version, loader: data.loader, max_players: data.max_players });
    }
  }, [ctx.groupId]);

  useEffect(() => {
    void Promise.resolve().then(load);
    const ch = supabase()
      .channel(`profile-${ctx.groupId}-${crypto.randomUUID()}`)
      .on(
        "postgres_changes",
        { event: "UPDATE", schema: "public", table: "server_profiles", filter: `group_id=eq.${ctx.groupId}` },
        load,
      )
      .subscribe();
    return () => {
      supabase().removeChannel(ch);
    };
  }, [ctx.groupId, load]);

  useEffect(() => {
    if (!isAdmin) return;
    fetch("https://api.modrinth.com/v2/tag/game_version")
      .then((r) => r.json())
      .then((list: { version: string; version_type: string; major: boolean }[]) =>
        setMcVersions(list.filter((v) => v.version_type === "release").map((v) => v.version)),
      )
      .catch(() => setMcVersions([]));
  }, [isAdmin]);

  async function task(label: string, fn: () => Promise<string | void>) {
    setBusy(label);
    setError(null);
    setNotice(null);
    try {
      const msg = await fn();
      if (msg) setNotice(msg);
    } catch (e) {
      setError(modError(e));
    } finally {
      setBusy(null);
    }
  }

  async function save(patch: Partial<Profile>) {
    const { error } = await supabase()
      .from("server_profiles")
      .update({ ...patch, updated_at: new Date().toISOString(), updated_by: ctx.me })
      .eq("group_id", ctx.groupId);
    if (error) throw error;
    await load();
  }

  if (!profile || !draft) return null;
  const modLoader = profile.loader === "vanilla" ? null : profile.loader;
  const changed =
    draft.mc_version !== profile.mc_version ||
    draft.loader !== profile.loader ||
    draft.max_players !== profile.max_players;

  return (
    <section className="card" aria-labelledby="profile-h">
      <h2 id="profile-h">{part === "settings" ? "Ayarlar" : "Modlar"}</h2>
      {part === "settings" && (
        <>
      <dl className="facts" style={{ marginBottom: 18 }}>
        <div>
          <dt>Minecraft</dt>
          <dd>{profile.mc_version}</dd>
        </div>
        <div>
          <dt>Sunucu türü</dt>
          <dd>
            {LOADERS.find((l) => l.value === profile.loader)?.label}
            {profile.loader_version && <span className="muted"> {profile.loader_version}</span>}
          </dd>
        </div>
        <div>
          <dt>En fazla oyuncu</dt>
          <dd>{profile.max_players}</dd>
        </div>
        <div>
          <dt>Mod</dt>
          <dd>{profile.mods.length}</dd>
        </div>
      </dl>

      {isAdmin && (
        <form
          className="row"
          aria-label="Profil ayarları"
          onSubmit={(e) => {
            e.preventDefault();
            void task("save", async () => {
              const loaderChanged = draft.loader !== profile.loader || draft.mc_version !== profile.mc_version;
              let mods = profile.mods;
              if (loaderChanged && draft.loader === "vanilla") mods = [];
              else if (loaderChanged && mods.length > 0) {
                const res = await recheckMods(mods, draft.loader as Exclude<Loader, "vanilla">, draft.mc_version);
                if (res.incompatible.length > 0) {
                  throw new Error(`incompatible:${res.incompatible.join(", ")}`);
                }
                mods = res.mods;
              }
              const loader_version = loaderChanged
                ? await latestLoaderVersion(draft.loader, draft.mc_version)
                : profile.loader_version;
              await save({ ...draft, mods, loader_version });
              return "Profil kaydedildi. Değişiklik bir sonraki başlatmada uygulanır.";
            });
          }}
        >
          <select
            aria-label="Minecraft sürümü"
            value={draft.mc_version}
            onChange={(e) => setDraft({ ...draft, mc_version: e.target.value })}
          >
            {(mcVersions.includes(draft.mc_version) ? mcVersions : [draft.mc_version, ...mcVersions]).map((v) => (
              <option key={v}>{v}</option>
            ))}
          </select>
          <select
            aria-label="Sunucu türü"
            value={draft.loader}
            onChange={(e) => setDraft({ ...draft, loader: e.target.value as Loader })}
          >
            {LOADERS.map((l) => (
              <option key={l.value} value={l.value}>
                {l.label}
              </option>
            ))}
          </select>
          <label className="inline">
            <span className="muted">Oyuncu</span>
            <input
              aria-label="En fazla oyuncu"
              type="number"
              min={1}
              max={100}
              value={draft.max_players}
              onChange={(e) => setDraft({ ...draft, max_players: Number(e.target.value) })}
            />
          </label>
          <button className="button primary" disabled={!changed || busy !== null}>
            {busy === "save" ? "Kontrol ediliyor…" : "Kaydet"}
          </button>
        </form>
      )}

        </>
      )}
      {part === "mods" && (
        <>
      {!modLoader ? (
        <p className="muted">Vanilla sunucuda mod kullanılmaz.</p>
      ) : profile.mods.length === 0 ? (
        <p className="muted">Henüz mod yok.</p>
      ) : (
        <ul className="list" aria-label="Mod listesi">
          {profile.mods.map((m) => (
            <li key={m.project_id}>
              <span>
                <strong>{m.name}</strong> <span className="muted">{m.filename}</span>{" "}
                {sideLabel(m) && <span className="badge">{sideLabel(m)}</span>}
              </span>
              {isAdmin && (
                <button
                  className="button"
                  aria-label={`${m.name} modunu kaldır`}
                  disabled={busy !== null}
                  onClick={() =>
                    task("remove", async () => {
                      await save({ mods: profile.mods.filter((x) => x.project_id !== m.project_id) });
                      return `${m.name} kaldırıldı.`;
                    })
                  }
                >
                  Kaldır
                </button>
              )}
            </li>
          ))}
        </ul>
      )}

      {isAdmin && modLoader && (
        <>
          <form
            className="row"
            role="search"
            onSubmit={(e) => {
              e.preventDefault();
              void task("search", async () => {
                setHits(await searchMods(query, modLoader, profile.mc_version));
              });
            }}
          >
            <input
              aria-label="Modrinth'te mod ara"
              placeholder={`Modrinth'te ara (${profile.mc_version}, ${modLoader})`}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              required
            />
            <button className="button" disabled={busy !== null}>
              {busy === "search" ? "Aranıyor…" : "Ara"}
            </button>
          </form>
          {hits && (
            <ul className="list" aria-label="Arama sonuçları">
              {hits.length === 0 && <li className="muted">Bu sürümle uyumlu sonuç yok.</li>}
              {hits.map((h) => {
                const has = profile.mods.some((m) => m.project_id === h.project_id);
                return (
                  <li key={h.project_id}>
                    <span>
                      <strong>{h.title}</strong>{" "}
                      <span className="muted">
                        {h.description.slice(0, 90)} · {h.downloads.toLocaleString("tr-TR")} indirme
                      </span>
                    </span>
                    <button
                      className="button primary"
                      aria-label={`${h.title} modunu ekle`}
                      disabled={has || busy !== null}
                      onClick={() =>
                        task("add", async () => {
                          const { mods, added } = await addModWithDeps(
                            profile.mods,
                            h.project_id,
                            modLoader,
                            profile.mc_version,
                          );
                          await save({ mods });
                          return `Eklendi: ${added.join(", ")}`;
                        })
                      }
                    >
                      {has ? "Ekli" : "Ekle"}
                    </button>
                  </li>
                );
              })}
            </ul>
          )}
        </>
      )}

      <div className="row">
        <button
          className="button"
          disabled={busy !== null}
          onClick={() =>
            task("mrpack", async () => {
              await downloadMrpack({
                groupName: ctx.groupName,
                versionLabel: `dunya-${latestVersion}`,
                mcVersion: profile.mc_version,
                loader: profile.loader,
                loaderVersion: profile.loader_version,
                mods: profile.mods,
              });
            })
          }
        >
          Mod paketini indir (.mrpack)
        </button>
        <span className="muted">Prism Launcher ya da Modrinth App ile içe aktararak aynı modlarla bağlan.</span>
      </div>
        </>
      )}
      {error && (
        <p className="bad" role="alert">
          {error}
        </p>
      )}
      {notice && (
        <p className="good" role="status">
          {notice}
        </p>
      )}
    </section>
  );
}

function modError(e: unknown): string {
  const msg = e instanceof Error ? e.message : String(e);
  if (msg.startsWith("incompatible:")) {
    return `Şu modlar seçilen sürümle uyumlu değil: ${msg.slice(13)}. Önce bu modları kaldır.`;
  }
  if (msg.startsWith("mod_incompatible:")) return `${msg.slice(17)} bu sürümle uyumlu değil.`;
  if (msg === "loader_version_unknown") {
    return "Forge sürümü henüz belli değil; sunucu bir kez başlatıldıktan sonra paket indirilebilir.";
  }
  if (msg.startsWith("modrinth_")) return "Modrinth'e ulaşılamadı, biraz sonra tekrar dene.";
  return errorText(e);
}
