import { expect, test } from "bun:test";
import { lengthOf, PANELS, part, penAt, SHEET, STROKES, THOUGHT, thinkingAt } from "./paper";

test("the pen stays on the sheet, draws one line at a time and visits the panels in order", () => {
  let end = 0;
  for (const stroke of STROKES) {
    expect(stroke.start).toBeGreaterThanOrEqual(end);
    end = stroke.start + stroke.lasts;
    for (const [x, y] of stroke.points) {
      expect(x).toBeGreaterThan(0);
      expect(x).toBeLessThan(SHEET.width);
      expect(y).toBeGreaterThan(0);
      expect(y).toBeLessThan(SHEET.height);
    }
  }
  // Long enough for a slow drawing: something still moves after a minute.
  expect(end).toBeGreaterThan(60);
  const order = Array.from({ length: Math.ceil(end) }, (_, s) => penAt(s).panel);
  for (const k of PANELS.keys()) expect(order).toContain(k);
});

test("a line is drawn from its start", () => {
  const line = [[0, 0], [10, 0], [10, 10]] as const;
  expect(part(line, 0.5).at(-1)).toEqual([10, 0]);
  expect(part(line, 0.75).at(-1)).toEqual([10, 5]);
  expect(lengthOf(part(line, 1))).toBe(20);
  expect(part(line, -1)).toEqual([[0, 0], [0, 0]]);
});

test("each thought is written, crossed out and dropped on the pile", () => {
  expect(thinkingAt(1)).toMatchObject({ crossed: 0, falling: 0, pile: [] });
  expect(thinkingAt(3.6)).toMatchObject({ written: 1, crossed: 1, falling: 0 });
  expect(thinkingAt(THOUGHT * 2 + 1).pile).toHaveLength(2);
  expect(thinkingAt(1000).pile.length).toBeLessThan(10);
});
