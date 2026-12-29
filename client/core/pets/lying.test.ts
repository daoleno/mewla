import { describe, expect, test } from "bun:test";
import { existsSync, readdirSync, readFileSync } from "node:fs";
import drawn from "./lying.json";
import { LYING, LYING_CANVAS, LYING_LOOPS, LYING_POSES, LYING_WAYS, lyingEnd, lyingMs, lyingPose, lyingWays } from "./lying";
import { PET_MANIFEST } from "./manifest";

const quiet = { state: "idle", asks: false, patted: false, typing: false, reading: false, news: true } as const;

describe("the cat on the message box", () => {
  test("with something unread it reads on while Brain works and the person types; a question it taps for first, and reading back sinks it", () => {
    for (const state of ["idle", "working", "delegating", "laptop", "waking"] as const) for (const typing of [false, true]) expect(lyingPose({ ...quiet, state, typing })).toBe("news");
    for (const asks of [{ state: "attention" }, { state: "laptop", asks: true }] as const) {
      expect(lyingPose({ ...quiet, ...asks })).toBe("ask");
      expect(lyingPose({ ...quiet, ...asks, patted: true })).toBe("news");
      expect(lyingPose({ ...quiet, ...asks, patted: true, news: false })).toBe("ask");
      expect(lyingPose({ ...quiet, ...asks, reading: true })).toBe("down");
    }
    expect(lyingPose({ ...quiet, state: "offline" })).toBe("rest");
  });

  test("with nothing unread it is what Brain does, then what the person does", () => {
    const read = { ...quiet, news: false };
    expect(lyingPose(read)).toBe("rest");
    expect(lyingPose({ ...read, typing: true })).toBe("type");
    for (const state of ["working", "delegating", "laptop", "waking"] as const) expect(lyingPose({ ...read, state, typing: true })).toBe("work");
  });

  test("every pose is reached from every other by drawn ways that follow one another", () => {
    for (const a of LYING_POSES) for (const b of LYING_POSES) {
      const ways = lyingWays(a, b);
      expect(ways.length > 0).toBe(a !== b);
      expect(ways.length).toBeLessThanOrEqual(3);
      let at = a;
      for (const way of ways) {
        const start = way.split("-")[0]!;
        expect(start === at || (at === "type" && start === "rest")).toBe(true);
        at = lyingEnd(way);
      }
      expect(at).toBe(b);
    }
    // The paper is fetched from behind the box, and taken back there.
    expect(lyingWays("rest", "news")).toEqual(["rest-down", "down-news"]);
    expect(lyingWays("news", "rest")).toEqual(["news-down", "down-rest"]);
  });

  test("every pet has every clip and still on the one canvas, and nothing else is in its folder", () => {
    const size = (file: string) => {
      const b = readFileSync(file);
      const lossless = b.toString("latin1", 12, 16) === "VP8L" ? b.readUInt32LE(21) : null;
      return lossless === null ? [b.readUIntLE(24, 3) + 1, b.readUIntLE(27, 3) + 1] : [(lossless & 0x3fff) + 1, ((lossless >> 14) & 0x3fff) + 1];
    };
    for (const pet of PET_MANIFEST) {
      const dir = `${import.meta.dir}/../../ui/assets/pets-lying/${pet.id}`;
      const files = [...LYING_WAYS, ...LYING_LOOPS, ...LYING_POSES.map((pose) => `${pose}-still`)].map((name) => `${name}.webp`).sort();
      expect(existsSync(dir) ? readdirSync(dir).sort() : []).toEqual(files);
      // Bit's pixels come at three to a point, the others at two and a half; all are the one canvas.
      const density = pet.id === "p13" ? 3 : 2.5;
      for (const file of files) expect([file, ...size(`${dir}/${file}`)]).toEqual([file, drawn.canvas.width * density, drawn.canvas.height * density]);
      for (const clip of [...LYING_WAYS, ...LYING_LOOPS]) expect(lyingMs(pet.id, clip)).toBeGreaterThan(0);
    }
  });

  test("it is small, its head stays in its own room over the edge, and a finger still finds it", () => {
    const width = LYING_CANVAS.right - LYING_CANVAS.left;
    expect(Math.round(width)).toBe(56);
    expect(LYING_CANVAS.edge).toBeLessThanOrEqual(LYING.height);
    expect(Math.min(width, LYING.target)).toBeGreaterThanOrEqual(44);
    // Its target ends within the dock's 8 over the row, so it takes no tap of the thread.
    expect(LYING.target - LYING.height).toBeLessThanOrEqual(8);
  });
});
