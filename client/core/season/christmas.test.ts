import { describe, expect, test } from "bun:test";
import { intlZoneTable, Zones, zoneWindow } from "../calendar/zones";
import { isChristmas, RIM_OVER, RIM_UNDER, SNOW_AGAIN_MS, SNOW_MS, snowfall, snowRim, snowsAgain } from "./christmas";

const at = (iso: string) => Date.parse(iso);
const NOW = at("2026-12-25T02:00:00Z");
const { fromMs, toMs } = zoneWindow(NOW);
const phoneIn = (zone: string) => new Zones(intlZoneTable([zone, "UTC"], fromMs, toMs, zone));

describe("Christmas by the phone's own date", () => {
  // [zone, the first moment of its 24th, the first moment of its 27th] as UTC instants.
  const edges: [string, string, string][] = [
    ["Asia/Hong_Kong", "2026-12-23T16:00:00Z", "2026-12-26T16:00:00Z"],
    ["America/Los_Angeles", "2026-12-24T08:00:00Z", "2026-12-27T08:00:00Z"],
    ["Pacific/Kiritimati", "2026-12-23T10:00:00Z", "2026-12-26T10:00:00Z"],
    ["Europe/London", "2026-12-24T00:00:00Z", "2026-12-27T00:00:00Z"],
    ["Asia/Kolkata", "2026-12-23T18:30:00Z", "2026-12-26T18:30:00Z"],
  ];
  for (const [zone, first, after] of edges) {
    test(`${zone}: from its 24th's midnight to its 27th's`, () => {
      const zones = phoneIn(zone);
      expect(isChristmas(at(first) - 1, zones)).toBe(false);
      expect(isChristmas(at(first), zones)).toBe(true);
      expect(isChristmas(NOW, zones)).toBe(true);
      expect(isChristmas(at(after) - 1, zones)).toBe(true);
      expect(isChristmas(at(after), zones)).toBe(false);
    });
  }
  test("not another month's 25th, nor another year's", () => {
    const zones = phoneIn("UTC");
    expect(isChristmas(at("2026-11-25T12:00:00Z"), zones)).toBe(false);
    expect(isChristmas(at("2027-12-25T12:00:00Z"), zones)).toBe(false);
  });
});

test("snow comes again only after a while", () => {
  expect(snowsAgain(NOW, null)).toBe(true);
  expect(snowsAgain(NOW + SNOW_AGAIN_MS - 1, NOW)).toBe(false);
  expect(snowsAgain(NOW + SNOW_AGAIN_MS, NOW)).toBe(true);
  // The phone's clock was set back.
  expect(snowsAgain(NOW - 1, NOW)).toBe(true);
});

describe("a snowfall", () => {
  for (const [width, height] of [[320, 568], [390, 844], [1280, 800]] as const) {
    test(`${width} × ${height}: dense first, then thinner, over in time`, () => {
      const flakes = snowfall(width, height);
      expect(flakes.length).toBeLessThanOrEqual(170);
      const inAir = (second: number) => flakes.filter((f) => f.from * SNOW_MS <= second * 1000 && f.to * SNOW_MS > second * 1000).length;
      expect(inAir(2)).toBeGreaterThan(40);
      expect(inAir(14)).toBeLessThan(inAir(3) * 0.75);
      expect(inAir(22)).toBeLessThan(inAir(3) * 0.35);
      for (const flake of flakes) {
        expect(flake.from).toBeGreaterThanOrEqual(0);
        expect(flake.to).toBeLessThanOrEqual(1);
        expect(flake.to).toBeGreaterThan(flake.from);
        expect(flake.xs.every(Number.isFinite)).toBe(true);
      }
      expect(new Set(flakes.map((f) => f.depth)).size).toBe(3);
    });
  }
});

describe("the rim of snow", () => {
  for (const width of [296, 339, 366, 676]) {
    test(`${width} wide: lumps over the edge, nothing near the text`, () => {
      const rim = snowRim(width, 26);
      expect(rim.lowest).toBeLessThanOrEqual(RIM_UNDER);
      expect(rim.highest).toBeGreaterThan(4);
      expect(rim.highest).toBeLessThanOrEqual(RIM_OVER);
      expect(rim.body).not.toContain("NaN");
    });
  }
  test("it grows from a dusting, step by step", () => {
    const heights = [0.1, 0.4, 0.7, 1].map((grown) => snowRim(366, 26, grown).highest);
    expect(heights[0]).toBeLessThan(1.5);
    expect([...heights].sort((a, b) => a - b)).toEqual(heights);
  });
  test("a wider box keeps the lumps it had", () => {
    const middle = (width: number) => snowRim(width, 26).body.slice(1).split(" L").slice(40, 140).join();
    expect(middle(500)).toBe(middle(366));
  });
});
