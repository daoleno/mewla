import { pairedFromWords, type PairedDevice, type RemovedDevice } from "../settings/computer";
import { sessionLabel } from "../settings/sessionActor";
import type { PairedComputer } from "../computer/computers";
import { normalizeServerURL, type StoredServer } from "../storedServerContract";

/**
 * One device on the current computer's Phones and apps (DESIGN-MAC.md §2.4, owner 12-17; 12-21 redesign): a phone, a
 * browser or another Mewla app, with every pairing it made folded into it. The list shows its glyph, its name and when
 * it was last active, one line; the rest is its own page, one fact a row.
 */
export interface DeviceRow {
  /** Its newest pairing's id: the row's key and its page's. */
  id: string;
  name: string;
  icon: "phone" | "browser" | "desktop" | "link";
  /** When it was last active, quiet and relative: "Just now", "12 min ago", "3 h ago", "Yesterday", "4 days ago", "Nov 12". */
  seen: string;
  /** Only when another row has its name, what tells them apart in the list: "Paired Oct 15", else the start of its id. */
  twin: string;
  /** What it is: "Android", "iPhone", "Mac app", "Browser"; a browser says which ("Chrome on macOS"). */
  kind: string;
  /** "Mewla 0.4.97"; empty when it never said. */
  version: string;
  /** "Dec 8"; with "by an agent" when a Session paired it (never the agent's name). */
  paired: string;
  /** Where it paired from: "203.0.113.9 · remote access"; empty when unknown. */
  from: string;
  /** "Dec 20, 21:34": the exact time its "2 h ago" stands for; empty when it was never seen. */
  lastSeen: string;
  /** Every pairing the row stands for (its own id first, then the older ones): what Rename and Revoke act on. */
  ids: string[];
  /** Active in the last RECENT_DAYS days; the others are listed under Earlier. */
  recent: boolean;
}

/** A device a Session removed, recently: what it was and when (never which agent: owner 12-21). */
export interface RemovedRow {
  id: string;
  name: string;
  /** When: "Just now", "09:30", "Yesterday", "Nov 12". */
  seen: string;
}

/**
 * The devices Sessions removed in the last RECENT_DAYS days, latest first, as the list shows them; older ones leave the
 * list by themselves (the computer keeps the last twenty, and its device log keeps every one).
 */
export function removedDevices(removed: readonly RemovedDevice[], now: Date): RemovedRow[] {
  return removed
    .filter((device) => device.kind !== "computer" && now.getTime() - timeOf(device.removed_at) < RECENT_DAYS * 86_400_000)
    .sort((a, b) => Date.parse(b.removed_at) - Date.parse(a.removed_at))
    .map((device) => ({ id: device.id, name: (device.name || "Device").trim(), seen: seenWords(device.removed_at, now) }));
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

/** Where a build came from, as people call it (daemon/cmd/mewla `appChannelNames`). */
const CHANNEL: Record<string, string> = { github: "GitHub APK", play: "Google Play", "app-store": "App Store", testflight: "TestFlight" };

const nameOf = (device: PairedDevice) => (device.name || "Device").trim();
const timeOf = (iso: string) => {
  const at = Date.parse(iso);
  return Number.isFinite(at) ? at : 0;
};

/**
 * Which pairings are one device (owner 12-17: the same phone twice, an old copy of this app): a pairing is taken as the
 * device of the next one paired after it with its name and platform (an old one with no platform matches either), when
 * it was not seen after that one was paired, give or take a handover. A device in use beside another of its name is
 * seen after it was paired, so it stays its own row; a pairing seen again later splits back out by itself. Only what the
 * list shows: nothing is removed.
 */
export function devicePairings(devices: readonly PairedDevice[]): PairedDevice[][] {
  const listed = devices.filter((device) => device.kind !== "computer");
  const byAdded = [...listed].sort((a, b) => timeOf(a.added_at) - timeOf(b.added_at));
  const next = new Map<string, string>();
  byAdded.forEach((old, at) => {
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
 * The phones, browsers and other Mewla apps paired with the current computer, one row a device, last active first: not
 * the other computers (their own group), not this app (with its own older pairings).
 */
export function phonesAndBrowsers(devices: readonly PairedDevice[], ownId: string, now: Date): DeviceRow[] {
  const groups = devicePairings(devices).filter((group) => !group.some((device) => device.id === ownId));
  const seenOf = (group: PairedDevice[]) => Math.max(...group.map((device) => timeOf(device.last_seen_at)));
  const names = new Map<string, number>();
  for (const group of groups) names.set(nameOf(group[0]), (names.get(nameOf(group[0])) ?? 0) + 1);
  const dayOf = (device: PairedDevice) => (timeOf(device.added_at) ? shortDay(new Date(timeOf(device.added_at)), now) : "");
  // Two of one name paired the same day (or with no day): the start of each one's id, which stays as it is.
  const days = new Map<string, number>();
  for (const group of groups) {
    const key = `${nameOf(group[0])}\n${dayOf(group[0])}`;
    days.set(key, (days.get(key) ?? 0) + 1);
  }
  return groups
    .sort((a, b) => seenOf(b) - seenOf(a))
    .map((group) => {
      const device = group[0];
      const name = nameOf(device);
      const platform = PLATFORM[group.find((one) => one.app_platform)?.app_platform ?? ""];
      const twin = names.get(name)! > 1 ? (days.get(`${name}\n${dayOf(device)}`)! > 1 || !dayOf(device) ? `ID ${shortId(device.id)}` : `Paired ${dayOf(device)}`) : "";
      const seen = seenOf(group);
      return {
        id: device.id,
        name,
        icon: platform?.icon ?? (browserKind(group, name) ? "browser" : "link"),
        seen: seen ? agoWords(new Date(seen).toISOString(), now) : "",
        twin,
        kind: browserKind(group, name) || platform?.word || "",
        version: device.app_version ? [`Mewla ${device.app_version}`, CHANNEL[device.app_channel ?? ""]].filter(Boolean).join(" · ") : "",
        paired: [dayOf(device), device.paired_by ? "by an agent" : ""].filter(Boolean).join(" · "),
        from: pairedFromWords(device),
        lastSeen: seen ? exactWords(new Date(seen), now) : "",
        ids: group.map((one) => one.id),
        recent: seen > 0 && now.getTime() - seen < RECENT_DAYS * 86_400_000,
      };
    });
}

/** A browser says which ("Chrome on macOS"), or only that it is one when its name already says which; else "". */
function browserKind(group: readonly PairedDevice[], name: string): string {
  const browsers = group.map((one) => one.paired_from?.browser?.trim()).filter((browser): browser is string => Boolean(browser));
  return browsers.find((browser) => browser !== name) || (browsers.length ? "Browser" : "");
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
 * The address Settings › Connections shows as Anywhere, "" (Off) when none reaches a phone outside this Wi‑Fi: Mewla
 * Relay, or the Mac's own HTTPS or Tailscale address. The daemon's phone address is its best one, so without any of
 * those it is the Wi‑Fi's (`mewla pair -json`), which is the next row's.
 */
export function anywhereAddress(pairing: { phone_address?: string; phone_relay?: boolean; wifi_address?: string } | null): string {
  const address = pairing?.phone_address ?? "";
  return pairing?.phone_relay || address !== (pairing?.wifi_address ?? "") ? address : "";
}

/**
 * What Settings › Connections says as This Wi‑Fi while it has no address: Off when the person's LAN access is off (as
 * Pair a phone, which then asks for it), Not on Wi‑Fi when it is on and the Mac has no local network, and nothing
 * before the daemon has answered.
 */
export function noWifiWords(pairing: { mac_lan?: boolean } | null): string {
  if (!pairing) return "";
  return pairing.mac_lan === false ? "Off" : "Not on Wi‑Fi";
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

/** The longest name a device keeps (the computer cuts a longer one there too). */
export const DEVICE_NAME_MAX = 48;

/** The name Rename gives a device from what was typed: trimmed and at most DEVICE_NAME_MAX letters; null when it changes nothing. */
export function renamedTo(typed: string | null | undefined, name: string): string | null {
  const next = [...(typed ?? "").trim()].slice(0, DEVICE_NAME_MAX).join("").trim();
  return next && next !== name ? next : null;
}
