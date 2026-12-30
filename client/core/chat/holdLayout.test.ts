import { describe, expect, test } from "bun:test";
import { HOLD, holdItemAt, menuHeight, placeAtPointer, placeHold, placeMore, type Box, nearestBox } from "./holdLayout";

const screens = [[390, 844], [340, 640], [320, 568], [932, 430], [820, 1180]] as const;
const meet = (a: Box, b: Box) => a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;

describe("the held piece, its emoji and its menu", () => {
  test("everything is on screen and nothing stands on the piece, wherever and however tall it is", () => {
    for (const [width, height] of screens) for (const rows of [3, 4]) for (const bottom of [0, 34, height > 800 ? 300 : 0]) {
      for (const tall of [24, 120, 700, 4000]) for (const y of [-2000, -40, 100, height / 2, height - 60]) for (const side of ["start", "end"] as const) {
        const piece = side === "end" ? { x: width - 200, y, width: 188, height: tall } : { x: 16, y, width: width - 32, height: tall };
        const place = placeHold({ window: { width, height }, top: 47, bottom, piece, press: { x: width - 30, y: Math.max(60, y) }, side, rows });
        for (const box of [place.emoji, place.menu]) {
          expect(box.x).toBeGreaterThanOrEqual(0);
          expect(box.x + box.width).toBeLessThanOrEqual(width);
          expect(meet(box, place.piece)).toBe(false);
        }
        expect(place.emoji.y).toBeGreaterThanOrEqual(47);
        if (height - bottom - 47 > 340) expect(place.menu.y + place.menu.height).toBeLessThanOrEqual(height - bottom);
        expect(place.offset).toBeGreaterThanOrEqual(0);
        expect(place.offset + place.piece.height).toBeLessThanOrEqual(tall + 0.01);
      }
    }
  });

  test("a piece with room around it stays where it is", () => {
    const place = placeHold({ window: { width: 390, height: 844 }, top: 47, bottom: 34, piece: { x: 16, y: 300, width: 358, height: 90 }, press: { x: 200, y: 330 }, side: "start", rows: 3 });
    expect(place.piece).toEqual({ x: 16, y: 300, width: 358, height: 90 });
    expect(place.cut).toEqual({ above: false, below: false });
  });

  test("a tall piece shows the lines around the finger, cut at both ends", () => {
    const place = placeHold({ window: { width: 390, height: 844 }, top: 47, bottom: 34, piece: { x: 16, y: -900, width: 358, height: 2400 }, press: { x: 200, y: 400 }, side: "start", rows: 3 });
    const pressed = 400 + 900;
    expect(place.offset).toBeLessThan(pressed);
    expect(place.offset + place.piece.height).toBeGreaterThan(pressed);
    expect(place.cut).toEqual({ above: true, below: true });
  });

  test("the finger slid onto an item is on that item", () => {
    const place = placeHold({ window: { width: 390, height: 844 }, top: 47, bottom: 34, piece: { x: 16, y: 300, width: 358, height: 90 }, press: { x: 120, y: 330 }, side: "start", rows: 3 });
    expect(holdItemAt(place, 3, { x: place.emoji.x + 6 + HOLD.cell * 1.5, y: place.emoji.y + 20 })).toEqual({ emoji: 1 });
    expect(holdItemAt(place, 3, { x: place.menu.x + 40, y: place.menu.y + HOLD.menuPad + HOLD.row * 1.5 })).toEqual({ row: 1 });
    expect(holdItemAt(place, 3, { x: 200, y: 330 })).toBeNull();
  });

  test("a right click near the window's end turns the block back inside", () => {
    const { emoji, menu } = placeAtPointer({ window: { width: 1180, height: 760 }, at: { x: 1150, y: 740 }, rows: 2 });
    expect(emoji.x + emoji.width).toBeLessThanOrEqual(1180);
    expect(menu.y + menu.height).toBeLessThanOrEqual(760);
    expect(emoji.y).toBeGreaterThanOrEqual(0);
  });

  test("all the emoji open up from the row, or below the piece where there is no room over it", () => {
    const room = { top: 60, bottom: 800 };
    const base = { window: { width: 390, height: 844 }, top: 52, bottom: 34, press: { x: 100, y: 500 }, side: "start" as const, rows: 3 };
    const low = placeHold({ ...base, piece: { x: 6, y: 460, width: 378, height: 170 } });
    const up = placeMore(low, room, 232);
    expect(up.from).toBe("above");
    expect(up.box.y + up.box.height).toBeLessThanOrEqual(low.piece.y);
    const high = placeHold({ ...base, piece: { x: 6, y: 130, width: 378, height: 170 } });
    const down = placeMore(high, room, 232);
    expect(down.from).toBe("below");
    expect(down.box.y).toBeGreaterThanOrEqual(high.piece.y + high.piece.height);
    expect(down.box.y + down.box.height).toBeLessThanOrEqual(room.bottom);
  });
});

describe("the block Select text takes", () => {
  const boxes = [{ x: 0, y: 0, width: 300, height: 40 }, null, { x: 24, y: 52, width: 276, height: 20 }, { x: 0, y: 72, width: 0, height: 0 }, { x: 24, y: 80, width: 276, height: 20 }];

  test("is the one the finger is on", () => {
    expect(nearestBox(boxes, { x: 100, y: 10 })).toBe(0);
    expect(nearestBox(boxes, { x: 100, y: 90 })).toBe(4);
  });

  test("else the nearest, a line above or below counting before one beside", () => {
    // Between two, in a list's indent, under the last.
    expect(nearestBox(boxes, { x: 100, y: 49 })).toBe(2);
    expect(nearestBox(boxes, { x: 2, y: 60 })).toBe(2);
    expect(nearestBox(boxes, { x: 100, y: 400 })).toBe(4);
    expect(nearestBox([], { x: 0, y: 0 })).toBe(-1);
  });
});
