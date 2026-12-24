/**
 * A list does not reorder under the finger (craft plan 12-06 S11, `motion.list.settle`): while the person touches or
 * scrolls the tray, and for `settle` after, its rows keep the order they had; a row that moved stays where it was, a new
 * one waits at the end. Then the list takes its own order once, as one move.
 */
import type { TrayModel, TrayRequest, TrayRow } from "./model";
import { rowKey } from "./pane";

/** `rows` in the order `previous` had them; rows new since go after, in their own order. */
export function keepOrder<T>(rows: readonly T[], previous: readonly string[], key: (row: T) => string): T[] {
  const at = new Map(previous.map((id, index) => [id, index] as const));
  return rows
    .map((row, index) => ({ row, index, was: at.get(key(row)) }))
    .sort((a, b) => (a.was ?? previous.length + a.index) - (b.was ?? previous.length + b.index))
    .map((entry) => entry.row);
}

/** Whether the list is still held: touched less than `settle` ms ago. */
export function held(lastTouch: number, now: number, settle: number): boolean {
  return lastTouch > 0 && now - lastTouch < settle;
}

/** The tray's lists as the screen shows them (`filterTray`). */
export type TrayLists = Pick<TrayModel, "needs" | "fresh" | "progress" | "stuck" | "waiting" | "today" | "done">;
/** Each list's order as keys, what `holdLists` keeps. */
export type TrayOrder = Record<keyof TrayLists, string[]>;

const LISTS = ["needs", "fresh", "progress", "stuck", "waiting", "today", "done"] as const;
const keyOf = (item: TrayRequest | TrayRow) => ("key" in item && typeof item.key === "string" ? item.key : rowKey(item as TrayRow));

/** Each list's order now. */
export function orderOf(lists: TrayLists): TrayOrder {
  return Object.fromEntries(LISTS.map((name) => [name, (lists[name] as readonly (TrayRequest | TrayRow)[]).map(keyOf)])) as TrayOrder;
}

/** `lists` with each list in the order `previous` had (`keepOrder`); a row that moved to another list moves. */
export function holdLists(lists: TrayLists, previous: TrayOrder): TrayLists {
  return Object.fromEntries(LISTS.map((name) => [name, keepOrder(lists[name] as readonly (TrayRequest | TrayRow)[], previous[name], keyOf)])) as unknown as TrayLists;
}
