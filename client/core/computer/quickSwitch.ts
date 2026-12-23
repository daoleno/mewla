/**
 * Moving between computers (client/DESIGN.md "Moving between computers"): what the list a hold brings up, the name's
 * menu, the held key's switcher, the number keys and the palette all read. Pure: ui/computer/quickSwitch.ts feeds it.
 *
 * - The list is by recency (the last one used first), for going back and forth; the computers that are away are last.
 * - The number keys are by the order the computers were paired, never by recency, so the hand learns them.
 */

/** The computers used last, newest first (ids of stored computers), kept on this device. */
export const RECENT_KEY = "mewla:v1:recent_computers";

/** The recent list after `id` became the one in use. */
export function usedNow(recent: readonly string[], id: string): string[] {
  return [id, ...recent.filter((other) => other !== id)];
}

export function parseRecent(raw: string | null | undefined): string[] {
  if (!raw) return [];
  try {
    const value: unknown = JSON.parse(raw);
    return Array.isArray(value) ? [...new Set(value.filter((id): id is string => typeof id === "string" && id !== ""))] : [];
  } catch {
    return [];
  }
}

export interface SwitchInput {
  id: string;
  name: string;
  /** Something there waits for the person. */
  needsYou: boolean;
  /** Known to be away. Unknown is not away. */
  away: boolean;
}

export interface SwitchTarget extends SwitchInput {
  /** Its number key (1–9), by the order the computers were paired; none past the ninth. */
  number?: number;
}

/**
 * The computers in the order they were paired, which their ids say (`server_<time>_…`, core/servers.ts). The stored list
 * does not: a new one, or one renamed or at a new address, goes to its front. An id of another kind keeps its place, first.
 */
export function byPairing<T extends { id: string }>(computers: readonly T[]): T[] {
  const paired = (id: string) => parseInt(/^server_([0-9a-z]+)_/.exec(id)?.[1] ?? "0", 36);
  return [...computers].sort((a, b) => paired(a.id) - paired(b.id));
}

/** The computers one can switch to (`computers` by pairing, `byPairing`), as the lists show them: recent first, the others as paired, the away ones last. */
export function switchTargets(computers: readonly SwitchInput[], currentId: string | null | undefined, recent: readonly string[]): SwitchTarget[] {
  const rank = (id: string) => {
    const at = recent.indexOf(id);
    return at < 0 ? recent.length : at;
  };
  return computers
    .map((computer, at) => ({ computer, at }))
    .filter(({ computer }) => computer.id !== currentId)
    .sort((a, b) => Number(a.computer.away) - Number(b.computer.away) || rank(a.computer.id) - rank(b.computer.id) || a.at - b.at)
    .map(({ computer, at }) => ({ ...computer, ...(at < 9 ? { number: at + 1 } : {}) }));
}

/** The list a hold brings up, in points: a row per computer, the first under the finger. */
export const HOLD = {
  /** A press this long is a hold (a tap opens the computer page as before). */
  delayMs: 300,
  row: 52,
  width: 264,
  padding: 6,
  /** A finger this far past a side of the list, or past its last row, picks none: let go there, nothing happens. */
  slack: 28,
  margin: 8,
} as const;

export interface HoldFrame {
  left: number;
  top: number;
  width: number;
  height: number;
}

/** Where the list stands: its first row under the finger, inside the window (`top`: below the status bar). */
export function holdFrame(finger: { x: number; y: number }, rows: number, window: { width: number; height: number; top: number; bottom: number }): HoldFrame {
  const width = Math.min(HOLD.width, window.width - HOLD.margin * 2);
  const height = rows * HOLD.row + HOLD.padding * 2;
  const fit = (value: number, low: number, high: number) => Math.max(low, Math.min(value, Math.max(low, high)));
  return {
    left: fit(finger.x - HOLD.row / 2, HOLD.margin, window.width - HOLD.margin - width),
    top: fit(finger.y - HOLD.padding - HOLD.row / 2, window.top + HOLD.margin, window.height - window.bottom - HOLD.margin - height),
    width,
    height,
  };
}

/** The row under the finger; null off the list. */
export function holdRow(finger: { x: number; y: number }, frame: HoldFrame, rows: number): number | null {
  if (rows === 0) return null;
  if (finger.x < frame.left - HOLD.slack || finger.x > frame.left + frame.width + HOLD.slack) return null;
  if (finger.y < frame.top - HOLD.slack || finger.y > frame.top + frame.height + HOLD.slack) return null;
  return Math.max(0, Math.min(rows - 1, Math.floor((finger.y - frame.top - HOLD.padding) / HOLD.row)));
}

/** The next row of the held key's switcher, around at either end. */
export function walk(at: number, by: 1 | -1, rows: number): number {
  return rows ? (at + by + rows) % rows : 0;
}

/** To the last computer, and held, through the others: ⌃` (beside ⌘`, a Mac app's next window). Shift goes back. */
export const LAST_COMPUTER_KEY = "ctrl+`";
export const LAST_COMPUTER_BACK_KEY = "ctrl+shift+`";
/** The held switcher is drawn after this: a quick press goes to the last computer with nothing flashing by. */
export const WALK_SHOW_MS = 160;

/**
 * Whether a key pressed in the picture of a remote screen is one of these: Mewla keeps it, every other key is the remote's
 * (the viewer page asks, client/ui/more/screen/runtime/viewer.js).
 */
export function switchesComputer(e: { code: string; ctrlKey: boolean; altKey: boolean; metaKey: boolean; shiftKey: boolean }, apple: boolean): boolean {
  if (e.code === "Backquote") return e.ctrlKey && !e.altKey && !e.metaKey;
  return apple && /^Digit[1-9]$/.test(e.code) && e.metaKey && e.altKey && !e.ctrlKey && !e.shiftKey;
}

/** The number key of a computer: ⌥⌘1…9 on Apple's keyboards (⌘1…5 are the Go menu's places); none elsewhere, where Ctrl+Alt types. */
export function computerKey(number: number | undefined, apple: boolean): string | null {
  return apple && number !== undefined && number >= 1 && number <= 9 ? `cmd+alt+${number}` : null;
}
