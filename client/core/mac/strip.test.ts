import { describe, expect, test } from "bun:test";
import { afterLights, lightsEnd, lightsInset, onGrid, STRIP, stripCorner } from "./strip";

describe("Mewla for Mac's strip (CHROME-SPEC 12-17)", () => {
  test("four chosen numbers on the 4 pt grid; the corners, the lights and the place after them derived", () => {
    for (const value of Object.values(STRIP)) expect(value % 4).toBe(0);
    // A control in a corner is as far from the side as from the top; the lights likewise at their own size (Finder, macOS 27).
    expect(stripCorner()).toBe(12);
    expect(lightsInset()).toBe(19);
    expect(lightsEnd()).toBe(79);
    // The first thing after the lights: a corner past the zoom button, on the grid.
    expect(afterLights()).toBe(92);
    expect(onGrid(91)).toBe(92);
    expect(onGrid(92)).toBe(92);
  });
});
