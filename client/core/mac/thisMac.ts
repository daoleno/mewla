import { pairedFromWords, type PairedDevice, type RemovedDevice } from "../settings/computer";
import { sessionLabel } from "../settings/sessionActor";
import type { PairedComputer } from "../computer/computers";
import { normalizeServerURL, type StoredServer } from "../storedServerContract";

/**
 * One device on This Mac's Phones and apps (DESIGN-MAC.md §2.4, owner 12-17): a phone, a browser or another Mewla app,
 * with every pairing it made folded into it. The row shows its name, its glyph and when it was last active; what it
 * is, its version and when it was paired are its detail, opened from the row.
 */
export interface DeviceRow {
  /** Its newest pairing's id: the row's key. */
  id: string;
  name: string;
  icon: "phone" | "browser" | "desktop" | "link";
  /** When it was last active, quiet and relative: "Just now", "12 min ago", "3 h ago", "Yesterday", "4 days ago", "Nov 12". */
  seen: string;
  /** Only when another row has its name, what tells them apart: "Paired Oct 15", else the start of its id. */
  twin: string;
  /** A Session paired it: "Paired by codex Just now" (the person's own pairings say nothing). */
  by: string;
  /** What it is: "Android · Mewla 0.4.81"; a browser says which ("Chrome on macOS · Mewla 0.4.97"). */
  kind: string;
  /** "Paired Dec 8 from 203.0.113.9 · remote access". */
  paired: string;
  /** "Last seen Dec 20, 21:34": the exact time its row's "2 h ago" stands for; empty when it was never seen. */
  lastSeen: string;
  /** Every pairing the row stands for (its own id first, then the older ones): what Rename and Revoke act on. */
  ids: string[];
  /** The older pairings taken as this device's (the app reinstalled, a new key): newest first. */
  earlier: EarlierPairing[];
  /** The person said it is not the device it was folded into ("Show apart"); "Show as one" undoes it. */
  apart: boolean;
  /** Active in the last RECENT_DAYS days; the others are listed under Earlier. */
  recent: boolean;
}

/** An older pairing folded into a device: its id (Remove), its version and the days it was used. */
export interface EarlierPairing {
  id: string;
  /** "Mewla 0.4.58 · Oct 15 – Dec 8". */
  words: string;
}

/** A device a Session removed: what it was, who removed it, when. */
export interface RemovedRow {
  id: string;
  name: string;
  /** "removed by codex". */
  detail: string;
  /** When: "Just now", "09:30", "Yesterday", "Nov 12". */
  seen: string;
  /** Within RECENT_DAYS; older ones are listed under Earlier. */
  recent: boolean;
}

/** The devices Sessions removed, latest first, as the list shows them (the daemon keeps the last twenty). */
export function removedDevices(removed: readonly RemovedDevice[], now: Date): RemovedRow[] {
  return removed
    .filter((device) => device.kind !== "computer")
    .sort((a, b) => Date.parse(b.removed_at) - Date.parse(a.removed_at))
    .map((device) => ({
      id: device.id,
      name: (device.name || "Device").trim(),
      detail: `removed by ${sessionLabel(device.removed_by) || "a Session"}`,
      seen: seenWords(device.removed_at, now),
      recent: now.getTime() - timeOf(device.removed_at) < RECENT_DAYS * 86_400_000,
    }));
}

/** A device active within this many days is listed first; the others under Earlier, one tap away (owner 12-17: a week). */
export const RECENT_DAYS = 7;

/**
 * How long an older pairing may still be seen after a newer one of the same device was paired: the old app answering
 * once more before it is gone (a 一加 seen 2.5 h after its reinstall paired, 12-08).
 */
export const HANDOVER_MS = 86_400_000;

const PLATFORM: Record<string, { word: string; icon: DeviceRow["icon"] }> = {
  android: { word: "Android", icon: "phone" },
  ios: { word: "iPhone", icon: "phone" },
  web: { word: "Browser", icon: "browser" },
  desktop: { word: "Mac app", icon: "desktop" },
};

const nameOf = (device: PairedDevice) => (device.name || "Device").trim();
const timeOf = (iso: string) => {
  const at = Date.parse(iso);
  return Number.isFinite(at) ? at : 0;
};

/**
 * Which pairings are one device (owner 12-17: the same phone twice, an old copy of this app): a pairing is taken as the
 * device of the next one paired after it with its name and platform (an old one with no platform matches either), when
 * it was not seen after that one was paired, give or take a handover. A device in use beside another of its name is
 * seen after it was paired, so it stays its own row. `apart` holds the pairings the person said are not; a pairing
 * seen again later splits back out by itself. Only what the list shows: nothing is removed.
 */
export function devicePairings(devices: readonly PairedDevice[], apart: ReadonlySet<string> = new Set()): PairedDevice[][] {
  const listed = devices.filter((device) => device.kind !== "computer");
  const byAdded = [...listed].sort((a, b) => timeOf(a.added_at) - timeOf(b.added_at));
  const next = new Map<string, string>();
  byAdded.forEach((old, at) => {
    if (apart.has(old.id)) return;
    const newer = byAdded.slice(at + 1).find((device) =>
      nameOf(device).toLowerCase() === nameOf(old).toLowerCase() &&
      (!device.app_platform || !old.app_platform || device.app_platform === old.app_platform) &&
      timeOf(device.added_at) >= timeOf(old.added_at) &&
      timeOf(old.last_seen_at) <= timeOf(device.added_at) + HANDOVER_MS);
    if (newer) next.set(old.id, newer.id);
  });
  const last = (id: string): string => {
    const seen = new Set<string>();
    while (next.has(id) && !seen.has(id)) (seen.add(id), (id = next.get(id)!));
    return id;
  };
  const groups = new Map<string, PairedDevice[]>();
  for (const device of byAdded) {
    const key = last(device.id);
    groups.set(key, [...(groups.get(key) ?? []), device]);
  }
  // Newest pairing first in each.
  return [...groups.values()].map((group) => group.reverse());
}

/**
 * The phones, browsers and other Mewla apps paired with this Mac, one row a device, last active first: not the other
 * computers (their own group), not this app (with its own older pairings).
 */
export function phonesAndBrowsers(devices: readonly PairedDevice[], ownId: string, now: Date, apart: ReadonlySet<string> = new Set()): DeviceRow[] {
  const groups = devicePairings(devices, apart).filter((group) => !group.some((device) => device.id === ownId));
  const seenOf = (group: PairedDevice[]) => Math.max(...group.map((device) => timeOf(device.last_seen_at)));
  const names = new Map<string, number>();
  for (const group of groups) names.set(nameOf(group[0]), (names.get(nameOf(group[0])) ?? 0) + 1);
  const pairedOn = (device: PairedDevice) => (timeOf(device.added_at) ? `Paired ${shortDay(new Date(timeOf(device.added_at)), now)}` : "");
  // Two of one name paired the same day (or with no day): the start of each one's id, which stays as it is.
  const days = new Map<string, number>();
  for (const group of groups) {
    const key = `${nameOf(group[0])}\n${pairedOn(group[0])}`;
    days.set(key, (days.get(key) ?? 0) + 1);
  }
  return groups
    .sort((a, b) => seenOf(b) - seenOf(a))
    .map((group) => {
      const device = group[0];
      const name = nameOf(device);
      const platform = PLATFORM[group.find((one) => one.app_platform)?.app_platform ?? ""];
      const twin = names.get(name)! > 1 ? (days.get(`${name}\n${pairedOn(device)}`)! > 1 || !pairedOn(device) ? `ID ${shortId(device.id)}` : pairedOn(device)) : "";
      const by = sessionLabel(device.paired_by);
      const seen = seenOf(group);
      return {
        id: device.id,
        name,
        icon: platform?.icon ?? "link",
        seen: seen ? agoWords(new Date(seen).toISOString(), now) : "",
        twin,
        by: by ? `Paired by ${by} ${seenWords(device.added_at, now)}`.trim() : "",
        kind: [group.map((one) => one.paired_from?.browser?.trim()).find((browser) => browser && browser !== name) || platform?.word, device.app_version ? `Mewla ${device.app_version}` : ""].filter(Boolean).join(" · "),
        paired: [pairedOn(device), pairedFromWords(device) ? `from ${pairedFromWords(device)}` : ""].filter(Boolean).join(" "),
        lastSeen: seen ? `Last seen ${exactWords(new Date(seen), now)}` : "",
        ids: group.map((one) => one.id),
        earlier: group.slice(1).map((old) => ({ id: old.id, words: [old.app_version ? `Mewla ${old.app_version}` : "", spanWords(old, now)].filter(Boolean).join(" · ") })),
        apart: group.some((one) => apart.has(one.id)),
        recent: seen > 0 && now.getTime() - seen < RECENT_DAYS * 86_400_000,
      };
    });
}

/** "Oct 15 – Dec 8": from its pairing to when it was last seen. */
function spanWords(device: PairedDevice, now: Date): string {
  const from = timeOf(device.added_at);
  const to = timeOf(device.last_seen_at);
  if (!from && !to) return "";
  const day = (at: number) => shortDay(new Date(at), now);
  return from && to && day(from) !== day(to) ? `${day(from)} – ${day(to)}` : day(from || to);
}

/**
 * When something was last active, quiet and relative (owner 12-17: an unlabeled "12:59" read as nothing): "Just now"
 * within five minutes, minutes and hours within the day, "Yesterday", days within the week, else the day.
 */
export function agoWords(iso: string, now: Date): string {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime()) || at.getTime() <= 0) return "";
  const gone = now.getTime() - at.getTime();
  if (gone < 5 * 60_000) return "Just now";
  if (gone < 60 * 60_000) return `${Math.floor(gone / 60_000)} min ago`;
  if (gone < 24 * 60 * 60_000) return `${Math.floor(gone / (60 * 60_000))} h ago`;
  const day = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
  const days = Math.max(1, Math.round((day(now) - day(at)) / 86_400_000));
  if (days === 1) return "Yesterday";
  if (days < 7) return `${days} days ago`;
  return shortDay(at, now);
}

/** The start of an id, enough to tell two of one name apart: its first six letters or digits. */
export function shortId(id: string): string {
  return id.replace(/[^A-Za-z0-9]/g, "").slice(0, 6);
}

/** "Dec 20, 21:34", with the year when it is not this year's. */
export function exactWords(at: Date, now: Date): string {
  const time = `${String(at.getHours()).padStart(2, "0")}:${String(at.getMinutes()).padStart(2, "0")}`;
  return `${shortDay(at, now)}, ${time}`;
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
 * What This Mac's Computers group says of how another computer works with it (DESIGN mewla-permissions-settings-1214
 * 2.6, owner 12-17): only what asks something of the person, that it paired in and waits for their yes (its switch is
 * in Settings › Permissions), and a Session's pairing, which Session and when. Which way they work together is the
 * computer's page, not an explanatory line under its name. Read from This Mac's own entries, never a name.
 */
export function thisMacComputerWords(peer: Pick<PairedComputer, "pairedIn" | "allowed" | "addedBy" | "addedAt"> | undefined, now = new Date()): { words: string; waiting: boolean } {
  if (!peer) return { words: "", waiting: false };
  const waiting = Boolean(peer.pairedIn && peer.allowed === false);
  const by = sessionLabel(peer.addedBy);
  const added = by ? `Paired by ${by}${peer.addedAt ? ` ${seenWords(new Date(peer.addedAt).toISOString(), now)}` : ""}` : "";
  return { words: [waiting ? "Waiting for your yes" : "", added].filter(Boolean).join(" · "), waiting };
}

/** How many computers wait for the person's yes to run Workers on This Mac: its Permissions row says "1 waiting". */
export function waitingComputers(peers: readonly Pick<PairedComputer, "pairedIn" | "allowed">[]): number {
  return peers.filter((peer) => peer.pairedIn && peer.allowed === false).length;
}
