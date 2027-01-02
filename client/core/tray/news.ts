import type { TrayLists } from "./settle";
import type { TrayRequest, TrayRow } from "./model";

export const CHANGE_KINDS = ["Needs you", "Resumed", "Blocked", "New", "Done"] as const;
export type ChangeKind = typeof CHANGE_KINDS[number];
export type Change = { id: string; at: number; kind: ChangeKind; row: TrayRow | TrayRequest };
export const CHANGE_WINDOW = 7 * 86_400_000;

/** Dated facts about the selected things. A Chat reply and a refreshed
 * snapshot are neither a creation nor a completion. Missing dates stay missing. */
export function changesOf(lists: TrayLists, now: number): Change[] {
  const changes = new Map<string, Change>();
  function add(row: TrayRow | TrayRequest, kind: ChangeKind, date?: string) {
    const at = Date.parse(date ?? "");
    if (!Number.isFinite(at) || at > now || now - at > CHANGE_WINDOW) return;
    const key = "target" in row || kind === "Needs you" ? row.key : row.owner ?? row.key;
    const id = JSON.stringify([key, kind, at]);
    if (!changes.has(id)) changes.set(id, { id, at, kind, row });
  }
  for (const row of [...lists.needs, ...lists.progress, ...lists.stuck, ...lists.waiting, ...lists.done]) add(row, "New", row.createdAt);
  for (const row of lists.progress) add(row, "Resumed", row.resumedAt);
  for (const row of lists.needs) add(row, "Needs you", row.at);
  for (const row of lists.stuck) add(row, "Blocked", row.at);
  for (const row of lists.done) add(row, "Done", row.at);
  return [...changes.values()].sort((a, b) => b.at - a.at || a.id.localeCompare(b.id));
}

/** A history row describes the event, never the current trailing action. */
export function historyRow(event: Change, time: string): TrayRow {
  const row = event.row;
  return {
    key: event.id, line: "", end: time, blocked: event.kind === "Blocked", project: row.project,
    ...("target" in row ? { title: row.title, tile: row.tile, target: row.target, kind: row.kind } :
      { title: row.question || row.title, tile: { kind: "todo" as const }, target: { open: "request" as const, key: row.key } }),
  };
}

export function searchWork(lists: TrayLists, query: string): TrayLists {
  const text = query.trim().toLowerCase();
  const matches = (row: TrayRequest | TrayRow) => {
    const words = "target" in row ? [row.line, row.end, row.condition, row.summary] : [row.source, row.question, row.ask];
    return [row.title, row.project, ...words].some((word) => word?.toLowerCase().includes(text));
  };
  return {
    needs: lists.needs.filter(matches), stuck: lists.stuck.filter(matches), progress: lists.progress.filter(matches),
    waiting: lists.waiting.filter(matches), done: lists.done.filter(matches), today: [],
  };
}

/** Whether all of a row stands between a list's edges (a point of rounding aside). */
export function rowShows(row: { top: number; height: number }, view: { top: number; bottom: number }): boolean {
  return row.height > 0 && row.top >= view.top - 1 && row.top + row.height <= view.bottom + 1;
}
