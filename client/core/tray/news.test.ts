import { describe, expect, test } from "bun:test";
import type { TrayRow } from "./model";
import { holdNews, rowShows, shownNews } from "./news";

const row = (key: string, more: Partial<TrayRow> = {}): TrayRow => ({ key, title: key, line: "", end: "", tile: { kind: "brain" }, target: { open: "work", workId: key }, ...more });
const lists = (more: Partial<Record<"fresh" | "progress" | "stuck" | "waiting" | "done", TrayRow[]>> = {}) => ({ fresh: [], progress: [], stuck: [], waiting: [], done: [], ...more }) as Record<"fresh" | "progress" | "stuck" | "waiting" | "done", TrayRow[]>;
const keys = (m: ReturnType<typeof lists>) => Object.fromEntries(Object.entries(m).filter(([, rows]) => rows.length).map(([name, rows]) => [name, rows.map((r) => r.key)]));
const held = (...rows: TrayRow[]) => new Map(rows.map((r) => [r.key, r]));

describe("New while the person looks", () => {
  test("a row seen stays in New without its dot and has no second row; news since comes above it", () => {
    const a = row("a", { line: "It holds", unread: true });
    const m = holdNews(lists({ fresh: [row("b", { unread: true })], progress: [row("x"), row("a")] }), held(a), new Set());
    expect(keys(m)).toEqual({ fresh: ["b", "a"], progress: ["x"] });
    expect(m.fresh[1]).toMatchObject({ line: "It holds", unread: undefined });
  });

  test("each keeps its place while others are seen; one that ended stays, one that asks now or is gone does not", () => {
    const m = holdNews(lists({ fresh: [row("c", { unread: true })], done: [row("b")] }), held(row("a"), row("b"), row("c")), new Set());
    expect(keys(m)).toEqual({ fresh: ["b", "c"] });
  });

  test("news of a reply that may be on screen stays where the row was until it is known", () => {
    const before = lists({ progress: [row("x"), row("a"), row("y")] });
    const told = row("a", { unread: true, once: { section: "progress", row: row("a", { end: "Testing" }) } });
    const m = holdNews(lists({ fresh: [told], progress: [row("x"), row("y")] }), held(), new Set(["a"]), before);
    expect(keys(m)).toEqual({ progress: ["x", "a", "y"] });
    expect(m.progress[1]!.end).toBe("Testing");
  });

  test("nothing held: the model as it came", () => {
    const m = lists({ fresh: [row("a")] });
    expect(holdNews(m, held(), new Set())).toBe(m);
  });

  test("five, then the rest behind one row", () => {
    const seven = [1, 2, 3, 4, 5, 6, 7];
    expect(shownNews(seven, false)).toHaveLength(5);
    expect(shownNews(seven, true)).toHaveLength(7);
    expect(shownNews(seven.slice(0, 5), false)).toHaveLength(5);
  });

  test("a row counts as shown only when all of it is, a point of rounding aside", () => {
    const view = { top: 100, bottom: 500 };
    expect(rowShows({ top: 100, height: 60 }, view)).toBe(true);
    expect(rowShows({ top: 440.6, height: 60 }, view)).toBe(true);
    expect(rowShows({ top: 460, height: 60 }, view)).toBe(false);
    expect(rowShows({ top: 80, height: 60 }, view)).toBe(false);
    expect(rowShows({ top: 700, height: 60 }, view)).toBe(false);
    expect(rowShows({ top: 200, height: 0 }, view)).toBe(false);
  });
});
