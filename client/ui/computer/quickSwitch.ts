import { batch, computed, effect, keymap, platform, signal, Storage, untracked } from "nsh";
import { byPairing, computerKey, HOLD, holdFrame, holdRow, LAST_COMPUTER_KEY, parseRecent, RECENT_KEY, switchTargets, usedNow, walk, WALK_SHOW_MS, type HoldFrame, type SwitchTarget } from "../../core/computer/quickSwitch";
import { peerOf } from "../../core/computer/computers";
import { ComputerPlaces, type Place } from "../../core/shell/computerPlaces";
import { reuseRoutes } from "../../core/web/history";
import { setServerAutoConnect, type StoredServer } from "../../core/servers";
import { connection, current, servers, switchTo } from "../session";
import { checks } from "../more/settings/computers";
import { haptic } from "../shell/haptics";
import { beside } from "../shell/layout";
import { besidePages, nav, setBesidePages, trayOpen } from "../shell/nav";
import { keyboardOwner } from "../shell/desktop/keys";
import { landedOn } from "../kit/keptScroll";
import { keepPicturesOf } from "../more/screen/lastPicture";
import type { Route } from "../shell/routes";
import { computersView, otherState } from "./computers";

/**
 * Moving between computers (client/DESIGN.md "Moving between computers"): the one way every quick way in goes — the
 * hold on a phone's header, the name's menu, the keys, the menu bar and the palette. A switch made here keeps the
 * person's place (core/shell/computerPlaces.ts); any other one (a notification, a pairing, a computer removed) goes
 * where it says, through `switchTo` alone.
 */

/** The computers used last, newest first; kept on this device. */
const recent = signal<readonly string[]>([]);
let recentRead = false;
void Storage.getItem(RECENT_KEY).catch(() => null).then((raw) => {
  recentRead = true;
  const now = untracked(recent);
  keepRecent([...now, ...parseRecent(raw).filter((id) => !now.includes(id))]);
});
function keepRecent(next: readonly string[]): void {
  recent.set(next);
  if (recentRead) void Storage.setItem(RECENT_KEY, JSON.stringify(next)).catch(() => {});
}
effect(() => {
  const id = current()?.id;
  if (id) untracked(() => keepRecent(usedNow(recent(), id)));
});

// A computer in use answers: an older check that found it away would put it last, and dim, the moment it is left.
effect(() => {
  const id = current()?.id;
  if (id && connection() === "connected" && checks()[id]?.state === "offline") untracked(() => checks.set({ ...checks(), [id]: { state: "online" } }));
});

/** What was last known of a computer: the one in use says it, and a switch must not blank the list until the next one has. */
interface Known { needsYou: boolean; away: boolean; os?: string; distro?: string }
const known = signal<Record<string, Known>>({});
effect(() => {
  const view = computersView();
  const here = current()?.id;
  const next: Record<string, Known> = {};
  for (const server of servers()) {
    if (server.id === here) {
      if (view) next[server.id] = { needsYou: view.openRequests > 0, away: false, os: view.system?.os, distro: view.system?.distro };
      continue;
    }
    const state = otherState(server);
    const peer = peerOf(view, server);
    if (state.word || peer) next[server.id] = { needsYou: state.needsYou, away: state.dim, os: peer?.os, distro: peer?.distro };
  }
  untracked(() => {
    const before = known();
    known.set(Object.fromEntries(servers().map((s) => {
      const said = next[s.id];
      return [s.id, said ? { ...said, os: said.os ?? before[s.id]?.os, distro: said.distro ?? before[s.id]?.distro } : before[s.id] ?? { needsYou: false, away: false }];
    })));
  });
});
export const systemOf = (id: string): { os?: string; distro?: string } => known()[id] ?? {};

const paired = computed(() => byPairing(servers()));
const inputs = computed(() => paired().map((s) => ({ id: s.id, name: s.name || s.url, needsYou: Boolean(known()[s.id]?.needsYou), away: Boolean(known()[s.id]?.away) })));

/** The computers to switch to, as every list shows them. Empty with one computer: nothing to switch, so no gesture and no menu. */
export const targets = computed(() => switchTargets(inputs(), current()?.id, recent()));
export const canSwitch = computed(() => targets().length > 0);

const places = new ComputerPlaces<Route>();
effect(() => {
  const ids = servers().map((s) => s.id);
  if (!ids.length) return;
  places.keep(ids);
  keepPicturesOf(ids);
});
/** Pages that follow the computer in use while they stay: kept as they are, so nothing slides or blinks. */
const FOLLOWS: ReadonlySet<string> = new Set(["screen", "computer", "allSessions"]);

/** The computer just arrived at, its name shown for a moment where the eye is. */
export const arrived = signal<{ name: string; at: number } | null>(null);

/** Who had the keyboard on each computer when it was left (null: nobody), so coming back to its terminal or its screen the person types on. */
const keyboards = new Map<string, (() => void) | null>();

/**
 * Goes to a computer and stands on the same kind of page there, as the person last left it. `keyboard`: what had the
 * keyboard here (`keyboardOwner`); the switcher, which has it itself by then, says what had it before.
 */
export function quickSwitch(id: string, keyboard: (() => void) | null = untracked(keyboardOwner)): void {
  const server = untracked(servers).find((s) => s.id === id);
  const from = untracked(current);
  if (!server || server.id === from?.id) return;
  const shown = untracked(nav.routes);
  const here: Place<Route> = { routes: shown.slice(1), beside: untracked(besidePages), tray: untracked(trayOpen) };
  const there = places.move(from?.id ?? null, id, here);
  void setServerAutoConnect(id, true);
  batch(() => {
    // Every switch goes home (ui/shell/Shell.tsx); this one then stands where the person was.
    switchTo(server);
    const split = untracked(beside);
    const next = [...there.routes, ...(split ? [] : there.beside)];
    const routes = [shown[0] ?? ({ name: "home" } as Route), ...next];
    const kept = reuseRoutes(shown, routes) as Route[];
    nav.setRoutes(routes.map((route, i) => (i === 0 || FOLLOWS.has(route.name) ? kept[i]! : { ...route })));
    if (split) setBesidePages(there.beside.map((route) => ({ ...route })));
    trayOpen.set(there.tray && next.length === 0);
    landedOn.set({ server: id, at: Date.now() });
    arrived.set({ name: server.name || server.url, at: Date.now() });
  });
  // On a phone that would raise its keyboard on the way back: there only a field that has it keeps it.
  if (platform.desktop && from) keyboards.set(from.id, keyboard);
  const give = keyboards.get(id) ?? keyboard;
  if (give) setTimeout(give, 0);
}

/** The way back: the computer used before this one. */
export function lastComputer(): void {
  const first = untracked(targets)[0];
  if (first) quickSwitch(first.id);
}

/** A computer by its number (its place in the order of pairing), current or not. */
export function computerByNumber(number: number): void {
  const server = untracked(paired)[number - 1];
  if (server) quickSwitch(server.id);
}

/** The computers with a number key, for the menu bar and the palette. */
export function numbered(): { server: StoredServer; number: number }[] {
  return paired().slice(0, 9).map((server, at) => ({ server, number: at + 1 }));
}

// --- A phone's hold -------------------------------------------------------------------------------------------------

/** The list under the finger: its rows are those of when it opened (nothing moves under a finger), `at` the one it is on. */
export const hold = signal<{ rows: readonly SwitchTarget[]; frame: HoldFrame; at: number | null } | null>(null);

export function startHold(finger: { x: number; y: number }, window: { width: number; height: number; top: number; bottom: number }): void {
  const rows = untracked(targets);
  if (!rows.length) return;
  const frame = holdFrame(finger, rows.length, window);
  haptic.impact("medium");
  hold.set({ rows, frame, at: holdRow(finger, frame, rows.length) });
}

export function moveHold(finger: { x: number; y: number }): void {
  const now = untracked(hold);
  if (!now) return;
  const at = holdRow(finger, now.frame, now.rows.length);
  if (at === now.at) return;
  if (at !== null) haptic.selection();
  hold.set({ ...now, at });
}

/** The finger lifted: to the row it was on, or nowhere. */
export function endHold(): void {
  const now = untracked(hold);
  if (!now) return;
  hold.set(null);
  const picked = now.at === null ? undefined : now.rows[now.at];
  if (picked) quickSwitch(picked.id);
}

export function cancelHold(): void {
  if (untracked(hold)) hold.set(null);
}

export const HOLD_MS = HOLD.delayMs;

// --- The held key --------------------------------------------------------------------------------------------------

/** The switcher a held key walks through; `shown` once it has been held a moment. */
export const walking = signal<{ rows: readonly SwitchTarget[]; at: number; shown: boolean } | null>(null);
let showTimer: ReturnType<typeof setTimeout> | undefined;
/** Gives the keyboard back to what had it when the key was pressed: the message box, or the remote screen. */
let giveBack: (() => void) | null = null;

/** The key pressed: the first press is on the last computer, each further one while it is held goes on. */
export function walkComputers(by: 1 | -1): void {
  const now = untracked(walking);
  if (now) return walking.set({ ...now, at: walk(now.at, by, now.rows.length), shown: true });
  const rows = untracked(targets);
  if (!rows.length) return;
  giveBack = untracked(keyboardOwner);
  walking.set({ rows, at: by === 1 ? 0 : rows.length - 1, shown: false });
  clearTimeout(showTimer);
  showTimer = setTimeout(() => {
    const still = untracked(walking);
    if (still && !still.shown) walking.set({ ...still, shown: true });
  }, WALK_SHOW_MS);
}

/** Its modifier let go (or a row chosen): there. `null`: Esc, nowhere. The message box or the remote screen keeps the keyboard it had. */
export function endWalk(at: number | null = untracked(walking)?.at ?? null): void {
  const now = untracked(walking);
  if (!now) return;
  clearTimeout(showTimer);
  walking.set(null);
  const picked = at === null ? undefined : now.rows[at];
  const keyboard = giveBack;
  giveBack = null;
  if (picked) quickSwitch(picked.id, keyboard);
  else if (keyboard) setTimeout(keyboard, 0);
}

// --- The keys, as the person reads them ----------------------------------------------------------------------------

const apple = () => keymap.label("mod+k").includes("⌘");
export const numberKey = (number: number | undefined): string | null => computerKey(number, apple());
export const numberLabel = (number: number | undefined): string => {
  const key = numberKey(number);
  return key ? keymap.label(key) : "";
};
export const lastComputerLabel = (): string => keymap.label(LAST_COMPUTER_KEY);

