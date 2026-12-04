import { describe, expect, test } from "bun:test";
import { pageScale } from "../../ui/web/host.js";

describe("the page's scale on a big window (ui/web/host.js)", () => {
  test("a laptop's window and everything under it is the app at its own size", () => {
    for (const [w, h] of [[390, 844], [820, 1180], [1024, 768], [1280, 800], [1366, 768], [1440, 900], [1440, 1300]]) expect(pageScale(w!, h!)).toBe(1);
  });

  test("it grows with the width, to 1.5 at 3440, and holds there", () => {
    expect(pageScale(1920, 1300)).toBe(1.1);
    expect(pageScale(2560, 1300)).toBe(1.3);
    expect(pageScale(3440, 1300)).toBe(1.5);
    expect(pageScale(5120, 1300)).toBe(1.5);
    const steps = [1500, 1700, 1920, 2200, 2560, 3000, 3440].map((w) => pageScale(w, 1440));
    expect([...steps].sort((a, b) => a - b)).toEqual(steps);
  });

  test("a short window bounds it, so the scaled layout keeps 720, and never takes it under 1", () => {
    expect(pageScale(3440, 900)).toBe(1.25);
    expect(pageScale(3440, 1080)).toBe(1.5);
    expect(pageScale(3440, 600)).toBe(1);
    expect(pageScale(2560, 0)).toBe(1);
  });

  test("steps of 0.05: a window dragged wider lays out once per step", () => {
    const seen = new Set<number>();
    for (let w = 1441; w <= 3440; w += 7) seen.add(pageScale(w, 1440));
    expect(seen.size).toBeLessThanOrEqual(11);
    for (const scale of seen) expect(Math.round(scale * 20)).toBe(scale * 20);
  });
});
