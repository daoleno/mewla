import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { inflateSync } from "node:zlib";

/** An 8-bit RGBA PNG's pixels. */
function pixels(file: string): { side: number; rgba: Uint8Array } {
  const png = readFileSync(new URL(`../ui/icons/menu/${file}`, import.meta.url));
  const [width, height] = [png.readUInt32BE(16), png.readUInt32BE(20)];
  expect([width, png[24], png[25], png[28]]).toEqual([height, 8, 6, 0]);
  const data: Buffer[] = [];
  for (let at = 8; at < png.length; at += 12 + png.readUInt32BE(at))
    if (png.toString("latin1", at + 4, at + 8) === "IDAT") data.push(png.subarray(at + 8, at + 8 + png.readUInt32BE(at)));
  const raw = inflateSync(Buffer.concat(data));
  const line = width * 4;
  const out = new Uint8Array(line * height);
  for (let y = 0; y < height; y++) {
    const filter = raw[y * (line + 1)]!;
    for (let x = 0; x < line; x++) {
      const left = x >= 4 ? out[y * line + x - 4]! : 0;
      const up = y ? out[(y - 1) * line + x]! : 0;
      const corner = x >= 4 && y ? out[(y - 1) * line + x - 4]! : 0;
      const [a, b, c] = [Math.abs(up - corner), Math.abs(left - corner), Math.abs(left + up - 2 * corner)];
      const guess = [0, left, up, (left + up) >> 1, a <= b && a <= c ? left : b <= c ? up : corner][filter]!;
      out[y * line + x] = raw[y * (line + 1) + 1 + x]! + guess;
    }
  }
  return { side: width, rgba: out };
}

const linear = (v: number) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4);
const light = (rgb: number[]) => 0.2126 * linear(rgb[0]! / 255) + 0.7152 * linear(rgb[1]! / 255) + 0.0722 * linear(rgb[2]! / 255);

/** How much of the icon's place stands out (2:1 or more) from a menu of this grey. */
function seen(file: string, grey: number): number {
  const { side, rgba } = pixels(file);
  let count = 0;
  for (let at = 0; at < rgba.length; at += 4) {
    const alpha = rgba[at + 3]! / 255;
    const a = light([0, 1, 2].map((i) => rgba[at + i]! * alpha + grey * (1 - alpha))) + 0.05;
    const b = light([grey, grey, grey]) + 0.05;
    if (Math.max(a, b) / Math.min(a, b) >= 2) count++;
  }
  return count / (side * side);
}

// Android's text menu, where Make a comic and Copy message had an empty place on a OnePlus (owner 12-24).
describe("the icons of the message menu", () => {
  for (const file of ["comic.png", "copy.png", "reply.png"]) {
    test(`${file} fills its place on a dark and on a light menu`, () => {
      expect(seen(file, 0x33)).toBeGreaterThan(0.5);
      expect(seen(file, 0xfa)).toBeGreaterThan(0.5);
    });
    test(`${file} is sharp at 24 dp on the densest phones`, () => expect(pixels(file).side).toBeGreaterThanOrEqual(96));
  }
  test("they are two drawings", () => expect(Buffer.from(pixels("comic.png").rgba).equals(Buffer.from(pixels("copy.png").rgba))).toBe(false));
});
