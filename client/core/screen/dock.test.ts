import { describe, expect, test } from "bun:test";
import { previewSplit, PREVIEW_SPLIT } from "../web/beside";
import { belowHeight, SCREEN_SLOT, screenShareOf, screenSlot, slotFrame, storedScreenShare, storedWidth, stripWidth } from "./dock";

// The owner's Mac window (12-09): 1512 x 860, the left pane 280 and its handle 8, a right pane of 1224.
const owner = { wide: true, shown: true, preview: false, pane: 1224, height: 860, width: null, share: SCREEN_SLOT.share };

describe("the screen's place on a wide window", () => {
  test("a preview open with the screen: the screen stands below it, and the preview keeps its split of the whole pane", () => {
    const slot = screenSlot({ ...owner, preview: true });
    expect(slot).toEqual({ kind: "below", height: 430 });
    // The split is the whole right pane's: the preview is never squeezed under its 540 (it was 272 beside a strip).
    const split = previewSplit(owner.pane, PREVIEW_SPLIT.share);
    expect(split.preview).toBeGreaterThanOrEqual(PREVIEW_SPLIT.preview);
    expect(split.thread).toBeGreaterThanOrEqual(PREVIEW_SPLIT.thread);
  });

  test("no preview: a full-height strip at the right, beside a page of at least 480", () => {
    expect(screenSlot(owner)).toEqual({ kind: "strip", width: 464 });
    // Dragged wider, it stops where the page keeps 480; narrower, at its least.
    expect(stripWidth(1224, 900)).toBe(1224 - 8 - 480);
    expect(stripWidth(1224, 100)).toBe(SCREEN_SLOT.stripMin);
  });

  test("not wide, no screen, or no room for a strip: it floats", () => {
    expect(screenSlot({ ...owner, wide: false })).toBeNull();
    expect(screenSlot({ ...owner, shown: false })).toBeNull();
    // A 1280 Mac window (a right pane of 992): the strip at its least, the thread 712; a width the person chose fits too.
    expect(screenSlot({ ...owner, pane: 992 })).toEqual({ kind: "strip", width: SCREEN_SLOT.stripMin });
    expect(screenSlot({ ...owner, pane: 992, width: 400 })).toEqual({ kind: "strip", width: 400 });
    // A 1024 browser window with its 320 pane: no room beside a page of 480, it floats.
    expect(screenSlot({ ...owner, pane: 696 })).toBeNull();
    // The 1280 window with a preview open: below it.
    expect(screenSlot({ ...owner, pane: 992, height: 800, preview: true })).toEqual({ kind: "below", height: 400 });
  });

  test("below a preview, the line keeps both their least heights", () => {
    expect(belowHeight(860, 0.9)).toBe(860 - 8 - 240);
    expect(belowHeight(860, 0.1)).toBe(200);
    // Too short for both: it floats.
    expect(belowHeight(400, 0.5)).toBe(0);
    expect(screenShareOf(860, 430)).toBe(0.5);
    expect(screenShareOf(860, 2000)).toBeCloseTo((860 - 248) / 860, 2);
  });

  test("what is kept: a width or a share, the default for anything else", () => {
    expect(storedWidth("512")).toBe(512);
    expect(storedWidth(null)).toBeNull();
    expect(storedWidth("wide")).toBeNull();
    expect(storedScreenShare("0.6")).toBe(0.6);
    expect(storedScreenShare("")).toBe(SCREEN_SLOT.share);
    expect(storedScreenShare("3")).toBe(0.9);
  });

  test("a display laid out for its view fills the slot; a fixed-shape screen fits at its shape, at the top, centred", () => {
    expect(slotFrame({ width: 669, height: 430 }, 16, true, 1.6)).toEqual({ x: 16, y: 16, width: 637, height: 398 });
    const mac = slotFrame({ width: 464, height: 860 }, 16, false, 1.6);
    expect(mac).toEqual({ x: 16, y: 16, width: 432, height: 270 });
    const wide = slotFrame({ width: 900, height: 300 }, 16, false, 1.6);
    expect(wide.height).toBe(268);
    expect(wide.x).toBeCloseTo(16 + (868 - 268 * 1.6) / 2, 5);
  });
});
