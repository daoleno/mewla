import { describe, expect, test } from "bun:test";
import { memoryStore } from "../testing/memoryPlatform";
import { getWindowZoom, setWindowZoom, stepZoom, windowZoomOf, ZOOM_STEPS, zoomedFrame } from "./zoom";

describe("Mewla for Mac's zoom", () => {
  test("steps up and down through a browser's sizes, holding at the ends; 0 is the actual size", () => {
    const up = [1];
    while (stepZoom(up.at(-1)!, 1) !== up.at(-1)) up.push(stepZoom(up.at(-1)!, 1));
    expect(up).toEqual([1, 1.1, 1.25, 1.5, 1.75, 2]);
    expect(stepZoom(1, -1)).toBe(0.9);
    expect(stepZoom(ZOOM_STEPS[0], -1)).toBe(ZOOM_STEPS[0]);
    for (const zoom of ZOOM_STEPS) expect(stepZoom(zoom, 0)).toBe(1);
  });

  test("remembered on this Mac; what is no zoom reads as the actual size, another size as the nearest step", async () => {
    const storage = memoryStore({});
    expect(await getWindowZoom(storage)).toBe(1);
    await setWindowZoom(storage, 1.25);
    expect(await getWindowZoom(storage)).toBe(1.25);
    for (const bad of ["", "abc", "0", "-1", "NaN", null]) expect(windowZoomOf(bad)).toBe(1);
    expect(windowZoomOf("1.3")).toBe(1.25);
    expect(windowZoomOf("9")).toBe(2);
  });

  test("a window of a fixed layout opens the zoom times as large, inside the room it has", () => {
    expect(zoomedFrame({ width: 380, height: 579 }, 1.25)).toEqual({ width: 475, height: 724 });
    expect(zoomedFrame({ width: 380, height: 579 }, 2, { width: 1400, height: 900 })).toEqual({ width: 760, height: 900 });
  });
});
