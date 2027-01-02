import { describe, expect, test } from "bun:test";
import { outlineFrame } from "./outline";

describe("the outline round what Brain acts on", () => {
  test("a frame 4 pt outside the element, the Brain tag above it", () => {
    expect(outlineFrame({ x: 400, y: 200, width: 300, height: 24 }, 25)).toEqual({ x: 396, y: 178, width: 308, height: 50, boxTop: 18 });
  });
  test("under the menu bar the tag goes inside the frame", () => {
    expect(outlineFrame({ x: 10, y: 30, width: 80, height: 20 }, 25)).toEqual({ x: 6, y: 26, width: 88, height: 28, boxTop: 0 });
  });
  test("a small element still has room for the tag", () => {
    expect(outlineFrame({ x: 100, y: 100, width: 10, height: 10 }).width).toBe(46);
  });
  test("zoomed, the tag has the room it is drawn at; the frame stays 4 pt outside", () => {
    expect(outlineFrame({ x: 400, y: 200, width: 300, height: 24 }, 25, 1.5)).toEqual({ x: 396, y: 169, width: 308, height: 59, boxTop: 27 });
  });
});
