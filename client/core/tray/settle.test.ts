import { describe, expect, test } from "bun:test";
import { held, holdLists, keepOrder, orderOf } from "./settle";

const ids = (rows: { id: string }[]) => rows.map((r) => r.id);
const rows = (...list: string[]) => list.map((id) => ({ id }));

describe("the tray holds its order under the finger (craft S11)", () => {
  test("rows keep the order they had; a new row waits at the end", () => {
    const next = rows("c", "a", "new", "b");
    expect(ids(keepOrder(next, ["a", "b", "c"], (r) => r.id))).toEqual(["a", "b", "c", "new"]);
  });

  test("a row that left is simply gone; two new ones keep their own order", () => {
    expect(ids(keepOrder(rows("x", "b", "y"), ["a", "b"], (r) => r.id))).toEqual(["b", "x", "y"]);
  });

  test("held for `settle` after the last touch, not before any", () => {
    expect(held(0, 5_000, 1_000)).toBe(false);
    expect(held(4_500, 5_000, 1_000)).toBe(true);
    expect(held(4_000, 5_000, 1_000)).toBe(false);
  });

  test("each tray list keeps its own order; requests by their key, rows by their target", () => {
    const row = (id: string) => ({ target: { kind: "session", id } }) as never;
    const request = (key: string) => ({ key }) as never;
    const before = { needs: [request("r1"), request("r2")], fresh: [], progress: [row("a"), row("b")], stuck: [], waiting: [], today: [], done: [] };
    const after = { ...before, needs: [request("r2"), request("r1")], progress: [row("b"), row("c"), row("a")] };
    const held = holdLists(after, orderOf(before));
    expect(orderOf(held).needs).toEqual(["r1", "r2"]);
    expect(orderOf(held).progress).toEqual(orderOf({ ...before, progress: [row("a"), row("b"), row("c")] }).progress);
  });
});
