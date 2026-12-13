export type LeaseState = "starting" | "running" | "stopping";

export const STATE_TEXT: Record<LeaseState | "offline", string> = {
  offline: "Kapalı",
  starting: "Hazırlanıyor",
  running: "Çevrimiçi",
  stopping: "Kaydediliyor",
};

export function StatusPill({ state }: { state: LeaseState | null }) {
  return <span className={`status-pill ${state ?? "offline"}`}>{STATE_TEXT[state ?? "offline"]}</span>;
}
