import type { PairedDevice, RemovedDevice } from "../settings/computer";
import { sessionLabel } from "../settings/sessionActor";
import type { PairedComputer } from "../computer/computers";
import { normalizeServerURL, type StoredServer } from "../storedServerContract";

/** A row of This Mac's Phones and browsers (DESIGN-MAC.md §2.4, `w-mac`). */
export interface DeviceRow {
  id: string;
  name: string;
  icon: "phone" | "browser" | "desktop" | "link";
  /** When it last reached this Mac: "Just now", "09:30", "Yesterday", "Nov 12". */
  seen: string;
  /** What it is, so two of one name are told apart: "Android · Mewla 0.4.75 · paired Dec 8". */
  detail: string;
  /** Seen in the last RECENT_DAYS days; the rest are listed under Earlier, never hidden or removed. */
  recent: boolean;
}

/** A device a Session removed: what it was, who removed it, when. */
export interface RemovedRow {
  id: string;
  name: string;
  /** "removed by codex". */
  detail: string;
  /** When: "Just now", "09:30", "Yesterday", "Nov 12". */
  seen: string;
}

/** The devices Sessions removed, latest first, as the list shows them (the daemon keeps the last twenty). */
export function removedDevices(removed: readonly RemovedDevice[], now: Date): RemovedRow[] {
  return removed
    .filter((device) => device.kind !== "computer")
    .sort((a, b) => Date.parse(b.removed_at) - Date.parse(a.removed_at))
    .map((device) => ({ id: device.id, name: (device.name || "Device").trim(), detail: `removed by ${sessionLabel(device.removed_by) || "a Session"}`, seen: seenWords(device.removed_at, now) }));
}

/** A device seen within this many days is listed first; the others under Earlier. */
export const RECENT_DAYS = 14;

const PLATFORM: Record<string, { word: string; icon: DeviceRow["icon"] }> = {
  android: { word: "Android", icon: "phone" },
  ios: { word: "iPhone", icon: "phone" },
  web: { word: "Browser", icon: "browser" },
  desktop: { word: "Mac app", icon: "desktop" },
};

/**
 * The phones and browsers paired with this Mac, last seen first: not the other computers (their own group), not
 * this app itself. Each says what it is (its platform and Mewla), and when another has its name, when it was paired.
 */
export function phonesAndBrowsers(devices: readonly PairedDevice[], ownId: string, now: Date): DeviceRow[] {
  const listed = devices.filter((device) => device.kind !== "computer" && device.id !== ownId);
  const names = new Map<string, number>();
  for (const device of listed) names.set((device.name || "Device").trim(), (names.get((device.name || "Device").trim()) ?? 0) + 1);
  const pairedOf = (device: PairedDevice) => {
    const added = Date.parse(device.added_at);
    return Number.isFinite(added) ? `paired ${shortDay(new Date(added), now)}` : "";
  };
  // Two of one name paired the same day (or with no day): the start of each one's id, which stays as it is.
  const days = new Map<string, number>();
  for (const device of listed) {
    const key = `${(device.name || "Device").trim()}\n${pairedOf(device)}`;
    days.set(key, (days.get(key) ?? 0) + 1);
  }
  return listed
    .sort((a, b) => Date.parse(b.last_seen_at) - Date.parse(a.last_seen_at))
    .map((device) => {
      const name = (device.name || "Device").trim();
      const platform = PLATFORM[device.app_platform ?? ""];
      const twin = names.get(name)! > 1;
      // A Session's pairing says who and when, whether or not another has the name.
      const by = sessionLabel(device.paired_by);
      const paired = by ? `paired by ${by} ${seenWords(device.added_at, now)}`.trim() : twin ? pairedOf(device) : "";
      const id = twin && days.get(`${name}\n${pairedOf(device)}`)! > 1 ? `ID ${shortId(device.id)}` : "";
      const seenAt = Date.parse(device.last_seen_at);
      return {
        id: device.id,
        name,
        icon: platform?.icon ?? "link",
        seen: seenWords(device.last_seen_at, now),
        detail: [platform?.word, device.app_version ? `Mewla ${device.app_version}` : "", paired, id].filter(Boolean).join(" · "),
        recent: Number.isFinite(seenAt) && now.getTime() - seenAt < RECENT_DAYS * 86_400_000,
      };
    });
}

/** The start of an id, enough to tell two of one name apart: its first six letters or digits. */
export function shortId(id: string): string {
  return id.replace(/[^A-Za-z0-9]/g, "").slice(0, 6);
}

/** "Dec 8", with the year when it is not this year's. */
function shortDay(at: Date, now: Date): string {
  return at.toLocaleDateString("en-US", at.getFullYear() === now.getFullYear() ? { month: "short", day: "numeric" } : { month: "short", day: "numeric", year: "numeric" });
}

/** "Just now" within five minutes, the time today, "Yesterday", else the day ("Nov 12"). */
export function seenWords(iso: string, now: Date): string {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime()) || at.getTime() <= 0) return "";
  if (now.getTime() - at.getTime() < 5 * 60_000) return "Just now";
  const day = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
  const days = Math.round((day(now) - day(at)) / 86_400_000);
  if (days === 0) return `${String(at.getHours()).padStart(2, "0")}:${String(at.getMinutes()).padStart(2, "0")}`;
  if (days === 1) return "Yesterday";
  return at.toLocaleDateString("en-US", { month: "short", day: "numeric" });
}

/**
 * This Mac's own computer among the stored ones (owner 11-23: "a Mac app always has its own computer"): the one entry
 * for its daemon's key, reached at its own loopback address. `keep` is that entry (the one already at `localURL`, else
 * the current one, else the first), `drop` the other entries for the same key (no second "MacBook Pro"), and `rewrite`
 * whether `keep` must move to `localURL` in place (an old pairing by the hosted name or Mewla Relay: same id, so its
 * Sessions, alerts and name stay). With no entry, `keep` is null: the app pairs its daemon over loopback.
 */
export function ownEntryPlan(
  servers: readonly StoredServer[],
  daemonPublicKey: string,
  localURL: string,
  currentId: string | null,
): { keep: StoredServer | null; drop: string[]; rewrite: boolean } {
  const key = daemonPublicKey.trim().toLowerCase();
  const local = normalizeServerURL(localURL);
  const mine = servers.filter((server) => server.daemonPublicKey.trim().toLowerCase() === key);
  const keep = mine.find((server) => server.url === local) ?? mine.find((server) => server.id === currentId) ?? mine[0] ?? null;
  return {
    keep,
    drop: mine.filter((server) => server !== keep).map((server) => server.id),
    rewrite: Boolean(keep && (keep.url !== local || keep.transportKind === "link" || keep.transportPin || keep.linkRouteId || keep.transportCandidates?.length)),
  };
}

/** What the Mac app says when nothing answers at this Mac's own loopback address. */
export const NOT_RUNNING = "Mewla is not running";

/**
 * Where This Mac stands, as each surface knows it: no entry yet (the join has not made it); its entry the current
 * computer (its connection's state and diagnosis); or its entry beside another current computer (what its own
 * loopback check answered, and the row's word from the current computer's view of it).
 */
export type ThisMacState =
  | { entry: "none" }
  | { entry: "current"; kind: string; diagnosis?: string }
  | { entry: "other"; check?: "online" | "offline" | "unpaired" };

/**
 * This Mac's words wherever it shows (owner 11-23: never a bare "Offline"; the 0.4.27 gate: the row said "Offline ·
 * last seen" with its daemon stopped): the pane after "This Mac · ", its row in the computers list, the window while
 * it starts. One rule for all of them. The join's own reason first (`problem`: the system refusing to start Mewla,
 * `mewla pair`'s error); then, where its loopback address finds nothing to answer, that Mewla is not running (a
 * loopback address has no network, DNS or relay in the way, so unreachable or refused can only mean that); else the
 * surface's own words. Its own check outranks the current computer's view of it, which only says when it last saw it.
 */
export function thisMacSays(input: { problem: string; state: ThisMacState; words: string }): string {
  if (input.problem) return input.problem;
  const state = input.state;
  if (state.entry === "none") return "Starting…";
  if (state.entry === "current") {
    const unreachable = !state.diagnosis || state.diagnosis === "Server unreachable" || state.diagnosis === "Daemon refused connection";
    return state.kind === "offline" && unreachable ? NOT_RUNNING : input.words;
  }
  if (state.check === "offline") return NOT_RUNNING;
  if (state.check === "online") return input.words.startsWith("Online") ? input.words : "Online";
  return /^(Offline|Can't connect)\b/.test(input.words) ? NOT_RUNNING : input.words;
}

/**
 * What Pair a phone's Anywhere shows (DESIGN-MAC.md §2.4): the code only when it goes through Mewla Relay (a phone on
 * any network reaches this Mac with it). A Mac that is not signed in offers the sign-in; one signed in for the
 * account alone (Friends) turns remote access on; one with remote access on whose relay is not up yet is connecting.
 * A Wi‑Fi or other address is never shown as Anywhere: it is This Wi‑Fi's.
 */
export type AnywhereState = "code" | "connecting" | "turn_on" | "sign_in";

export function anywhereState(
  pairing: { phone_link?: string; phone_relay?: boolean } | null,
  account: { signed_in: boolean; remote_access?: boolean } | null,
): AnywhereState {
  if (pairing?.phone_relay && pairing.phone_link) return "code";
  if (account?.signed_in && account.remote_access) return "connecting";
  if (account?.signed_in) return "turn_on";
  return "sign_in";
}

/**
 * How another computer and This Mac work together, as This Mac's Computers group says it (DESIGN
 * mewla-permissions-settings-1214 2.6): This Mac uses it, it runs Workers here (the person said yes), or it paired in
 * and waits for that yes, whose switch is in Settings › Permissions. Read from This Mac's own entries, never a name.
 */
export function thisMacComputerWords(peer: Pick<PairedComputer, "uses" | "pairedIn" | "allowed" | "addedBy" | "addedAt"> | undefined, now = new Date()): { words: string; waiting: boolean } {
  if (!peer) return { words: "", waiting: false };
  const waiting = Boolean(peer.pairedIn && peer.allowed === false);
  // A computer a Session paired here says which Session and when.
  const by = sessionLabel(peer.addedBy);
  const added = by ? `Paired by ${by}${peer.addedAt ? ` ${seenWords(new Date(peer.addedAt).toISOString(), now)}` : ""}` : "";
  const words = [peer.uses ? "This Mac uses it" : "", peer.pairedIn && peer.allowed ? "Runs Workers here" : "", waiting ? "Waiting for your yes" : "", added].filter(Boolean).join(" · ");
  return { words, waiting };
}

/** How many computers wait for the person's yes to run Workers on This Mac: its Permissions row says "1 waiting". */
export function waitingComputers(peers: readonly Pick<PairedComputer, "pairedIn" | "allowed">[]): number {
  return peers.filter((peer) => peer.pairedIn && peer.allowed === false).length;
}
