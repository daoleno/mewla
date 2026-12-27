import { host, platform, signal, untracked } from "nsh";
import { earlyUpdates, loadEarlyUpdates } from "../../update/early";

/**
 * Xiaomi Band: the one extension this phone holds, not the computer (Android's `live.band*`, client/band/README.md). It sends the two counts to the
 * band. In the list only on a phone that can use it; an iPhone, a browser and an older Android app have no such calls.
 */
export const BAND_ID = "xiaomi-band";
export const BAND_NAME = "Xiaomi Band";

/** Who finds it under Available: "labs", a phone with Labs' Early updates on (the one Labs switch a phone holds), or "everyone". Once added it stays in the list. */
const OFFERED_TO = "labs" as "labs" | "everyone";

export interface BandState {
  /** The band's own app is on this phone. */
  there: boolean;
  added: boolean;
  on: boolean;
  /** Why the last send, or turning it on, failed: one short line, or "". */
  error: string;
  /** When the band last took the counts, ms; 0 never. */
  sentAt: number;
  busy: "on" | "off" | "remove" | null;
}

const NONE: BandState = { there: false, added: false, on: false, error: "", sentAt: 0, busy: null };
export const band = signal<BandState>(NONE);

export const bandAdded = () => band().there && band().added;
export const bandOffered = () => band().there && !band().added && (OFFERED_TO === "everyone" || earlyUpdates());

const PROBLEMS: Record<string, string> = {
  away: "Band not connected",
  app: "Mewla isn't on the band",
  permission: "Not allowed on this phone",
  signature: "Signature refused",
  fitness: "No answer from the band's phone app",
  silent: "The band didn't answer",
  file: "The band couldn't save the counts",
};

const listeners = new Set<() => void>();
/** Turned on or off: the computer keeps the counts fresh only for a phone that uses them (live_refresh). */
export function onBandChange(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

const canAsk = () => platform.os === "android" && host.available();

async function read(): Promise<BandState> {
  try {
    const state = await host.call<{ there?: boolean; added?: boolean; on?: boolean; problem?: string; sentAt?: number }>("live.bandState");
    const problem = state?.problem ?? "";
    return { there: state?.there === true, added: state?.added === true, on: state?.on === true, error: problem && (PROBLEMS[problem] ?? "That didn't finish"), sentAt: state?.sentAt ?? 0, busy: null };
  } catch {
    return NONE;
  }
}

export function readBand(): void {
  if (!canAsk()) return;
  void loadEarlyUpdates();
  void read().then((state) => untracked(band).busy || band.set(state));
}

async function change(busy: NonNullable<BandState["busy"]>, call: () => Promise<unknown>): Promise<void> {
  if (!canAsk() || untracked(band).busy) return;
  band.set({ ...untracked(band), added: true, on: busy === "on", error: "", busy });
  await call().catch(() => {});
  band.set(await read());
  listeners.forEach((listener) => listener());
}

/** Turning it on adds it too: the band's phone app asks the person first, which may take them a while. */
export const switchBand = (on: boolean) => change(on ? "on" : "off", () => host.call("live.bandSet", { on }, { timeout: 0 }));

export const removeBand = () => change("remove", () => host.call("live.bandRemove"));
