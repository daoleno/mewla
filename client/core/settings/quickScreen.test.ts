import { describe, expect, test } from "bun:test";
import { decodeQuickScreenPush } from "./computer";

describe("Screen in Quick Chat's push", () => {
  test("a run: its ask, steps and what Brain acts on", () => {
    expect(decodeQuickScreenPush({
      type: "quick_screen", enabled: true,
      acting: { since: "2026-12-03T10:00:00Z", task: "Fill this form", steps: 3, target: { x: 10, y: 20, width: 30, height: 40 } },
    })).toEqual({ enabled: true, acting: { since: "2026-12-03T10:00:00Z", task: "Fill this form", steps: 3, target: { x: 10, y: 20, width: 30, height: 40 } } });
  });
  test("no run, a run with nothing outlined yet, and a frame of another type", () => {
    expect(decodeQuickScreenPush({ type: "quick_screen", enabled: false })).toEqual({ enabled: false });
    expect(decodeQuickScreenPush({ type: "quick_screen", enabled: true, acting: { since: "x", steps: 0, target: { x: 1 } } }))
      .toEqual({ enabled: true, acting: { since: "x", steps: 0 } });
    expect(decodeQuickScreenPush({ type: "brain_snapshot" })).toBeNull();
  });
});
