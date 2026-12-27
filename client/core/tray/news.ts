/**
 * New while the person looks at the page (owner 2026-12-24): what they saw there leaves it when they leave the page,
 * never under their eyes, and a row opened from it is still there on Back. News of a reply they are reading in Chat
 * beside it never comes in. Pure, from the tray model, so the phone's tray, the pane and the tests agree.
 */
import type { TrayModel, TrayRow } from "./model";

/** New lists this many; the rest wait behind "N more", which opens in place. */
export const NEW_SHOWN = 5;

/** The page's New as it stands since the person came: the rows shown there, by key. */
export type HeldNews = ReadonlyMap<string, TrayRow>;

type Lists = Pick<TrayModel, "fresh" | "progress" | "stuck" | "waiting" | "done">;

/**
 * The model with New held: every row of `held` stays there, its dot gone once it is seen, and has no second row below;
 * a row of `early` (just told, the reply maybe on screen in Chat) stays where it was in `before`. What left the page
 * altogether, or asks the person now, does not stay.
 */
export function holdNews<M extends Lists>(m: M, held: HeldNews, early: ReadonlySet<string>, before?: Lists): M {
  if (!held.size && !early.size) return m;
  const now = new Map(m.fresh.map((row) => [row.key, row] as const));
  const below = new Set([...m.progress, ...m.stuck, ...m.waiting, ...m.done].map((row) => row.key));
  const stays = [...held].flatMap(([key, row]) => (now.has(key) ? [now.get(key)!] : below.has(key) ? [{ ...row, unread: undefined }] : []));
  const staying = new Set(stays.map((row) => row.key));
  const out: M = {
    ...m,
    fresh: [...m.fresh.filter((row) => !staying.has(row.key) && !early.has(row.key)), ...stays],
    progress: m.progress.filter((row) => !staying.has(row.key)),
    stuck: m.stuck.filter((row) => !staying.has(row.key)),
    waiting: m.waiting.filter((row) => !staying.has(row.key)),
    done: m.done.filter((row) => !staying.has(row.key)),
  };
  for (const row of m.fresh) {
    if (!early.has(row.key) || staying.has(row.key) || !row.once) continue;
    const list = out[row.once.section];
    const was = before?.[row.once.section].findIndex((other) => other.key === row.key) ?? -1;
    list.splice(was < 0 ? list.length : Math.min(was, list.length), 0, row.once.row);
  }
  return out;
}

/** Whether all of a row stands between a list's edges (a point of rounding aside): a row cut off is not read. */
export function rowShows(row: { top: number; height: number }, view: { top: number; bottom: number }): boolean {
  return row.height > 0 && row.top >= view.top - 1 && row.top + row.height <= view.bottom + 1;
}

/** The rows New shows: all of them once "N more" is opened. */
export function shownNews<T>(rows: readonly T[], all: boolean): readonly T[] {
  return all || rows.length <= NEW_SHOWN ? rows : rows.slice(0, NEW_SHOWN);
}
