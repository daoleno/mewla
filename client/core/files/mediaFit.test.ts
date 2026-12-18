import { describe, expect, test } from "bun:test";
import { fitVideo } from "./mediaFit";

describe("fitVideo", () => {
  const area = { width: 358, height: 700 };
  test("a portrait recording fills the height it can, at its own ratio", () => {
    const fit = fitVideo(area, { width: 1272, height: 2772 });
    expect(fit.height).toBe(700);
    expect(fit.width / fit.height).toBeCloseTo(1272 / 2772, 2);
    expect(fit.width).toBeGreaterThan(area.width / 2);
  });
  test("a landscape video fills the width", () => {
    expect(fitVideo(area, { width: 1920, height: 1080 })).toEqual({ width: 358, height: 201 });
  });
  test("a small video is scaled up to the area, not left tiny", () => {
    expect(fitVideo(area, { width: 160, height: 90 })).toEqual({ width: 358, height: 201 });
  });
  test("an unknown size, or no area yet, has no ratio to keep", () => {
    expect(fitVideo(area, null)).toEqual(area);
    expect(fitVideo(area, { width: 0, height: 0 })).toEqual(area);
    expect(fitVideo({ width: 0, height: 0 }, { width: 10, height: 10 })).toEqual({ width: 0, height: 0 });
  });
});
