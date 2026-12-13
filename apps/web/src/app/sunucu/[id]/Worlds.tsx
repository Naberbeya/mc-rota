"use client";

import { isOnline, type Version } from "@/lib/groupState";

const size = (b: number) => (b >= 1 << 20 ? `${(b / (1 << 20)).toFixed(1)} MB` : `${Math.max(1, Math.round(b / 1024))} KB`);

/** Dünya sürümleri ve her sürümün kopyasının hangi üyelerin bilgisayarında olduğu. */
export function Worlds({ versions }: { versions: Version[] }) {
  return (
    <section className="card" aria-labelledby="versions-h">
      <h2 id="versions-h">Dünyalar</h2>
      <p className="muted">
        Sunucu her durduğunda dünya kaydedilir ve arkadaşlarının bilgisayarlarına kopyalanır. Böylece sunucuyu kim açarsa
        açsın en güncel dünyayla açılır.
      </p>
      {versions.length === 0 ? (
        <p className="muted">Sunucu ilk kez durdurulduğunda dünya sürüm 1 olarak kaydedilir.</p>
      ) : (
        <table className="table">
          <thead>
            <tr>
              <th>Sürüm</th>
              <th>Kopyası olanlar</th>
              <th className="hide-sm">Kaydeden</th>
            </tr>
          </thead>
          <tbody>
            {versions.map((v) => (
              <tr key={v.id} data-testid={`version-${v.version_no}`}>
                <td>
                  <strong>{v.version_no}</strong>
                  <div className="muted small">
                    {new Date(v.created_at).toLocaleString("tr-TR")} · {size(v.size_bytes)}
                  </div>
                </td>
                <td>
                  {v.world_replicas.filter((r) => r.agents).length === 0 ? (
                    <span className="muted">kimsede yok</span>
                  ) : (
                    v.world_replicas
                      .filter((r) => r.agents)
                      .map((r) => (
                        <span key={r.agent_id} className="holder">
                          <span className={isOnline(r.agents!.last_seen) ? "dot on" : "dot"} aria-hidden />
                          {r.agents!.profiles?.username ?? "?"} <span className="muted">({r.agents!.name})</span>
                        </span>
                      ))
                  )}
                </td>
                <td className="hide-sm">{v.profiles?.username ?? "—"}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
}
