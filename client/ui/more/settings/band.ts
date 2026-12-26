import { host, platform, signal } from "nsh";

/**
 * The two counts on a Xiaomi band (Android's `live.band*`, client/band/README.md): there only on a phone that opened `mewla://settings/band` and whose
 * band has the app; an iPhone, a browser and an older Android app have no such calls, so nothing shows.
 */
export interface BandSwitch {
  shown: boolean;
  on: boolean;
  busy: boolean;
  /** Why the last send, or turning it on, failed: one short line, or "". */
  error: string;
}

const HIDDEN: BandSwitch = { shown: false, on: false, busy: false, error: "" };
export const bandSwitch = signal<BandSwitch>(HIDDEN);

const PROBLEMS: Record<string, string> = {
  away: "Band not connected",
  app: "Mewla isn't on the band",
  permission: "Not allowed in Mi Fitness",
  signature: "Mi Fitness refused the signature",
  fitness: "Mi Fitness didn't answer",
  silent: "The band didn't answer",
  file: "The band couldn't save the counts",
};
const line = (problem: string) => (problem ? (PROBLEMS[problem] ?? "That didn't finish") : "");

const listeners = new Set<() => void>();
/** The switch changed: the computer keeps the counts fresh only for a phone that uses them (live_refresh). */
export function onBandChange(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function readBand(): void {
  if (platform.os !== "android" || !host.available() || bandSwitch().busy) return;
  void host
    .call<{ shown?: boolean; on?: boolean; problem?: string }>("live.bandState", undefined, { timeout: 0 })
    .then((state) => bandSwitch().busy || bandSwitch.set({ shown: state?.shown === true, on: state?.on === true, busy: false, error: line(state?.problem ?? "") }))
    .catch(() => bandSwitch.set(HIDDEN));
}

/** `mewla://settings/band` was opened on this phone: from now on it may have the switch. */
export function showBand(): void {
  if (platform.os !== "android" || !host.available()) return;
  void host.call("live.bandShow").then(readBand, () => {});
}

/** On: Mi Fitness asks the person first, which may take them a while. */
export function chooseBand(on: boolean): void {
  if (bandSwitch().busy) return;
  bandSwitch.set({ shown: true, on, busy: true, error: "" });
  void host
    .call<string>("live.bandSet", { on }, { timeout: 0 })
    .catch(() => "unknown")
    .then((problem) => {
      bandSwitch.set({ shown: true, on: on && !problem, busy: false, error: line(problem) });
      listeners.forEach((listener) => listener());
    });
}
