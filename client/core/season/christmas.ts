import type { Zones } from "../calendar/zones";

/**
 * Christmas 2026 (owner 12-25, a surprise): on 24, 25 and 26 December by the phone's own date it snows over Brain's
 * chat, the composer carries a rim of snow, and the cat on it sings when tapped (`ui/season/Christmas.tsx`). Over on
 * the 27th by itself; this folder, `ui/season` and `ui/assets/christmas` go in the release after.
 */
export function isChristmas(at: number, zones: Zones, zone: string = zones.device): boolean {
  const { year, month, day } = zones.wallClock(at, zone);
  return year === 2026 && month === 12 && day >= 24 && day <= 26;
}

/** A snowfall, from its first flake to its last. */
export const SNOW_MS = 25_000;
/** Opening the chat again sooner than this brings no new snow. */
export const SNOW_AGAIN_MS = 20 * 60_000;

/** Whether opening the chat now brings snow: never yet in this run of the app, or a good while ago. */
export function snowsAgain(now: number, last: number | null): boolean {
  return last === null || now - last >= SNOW_AGAIN_MS || now < last;
}

/** The same numbers every time for a seed: a snowfall is drawn, not rolled anew at each frame or test. */
function seeded(seed: number): () => number {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

export interface Flake {
  /** 0 far, 1 between, 2 near. */
  depth: 0 | 1 | 2;
  width: number;
  height: number;
  /** Its four corners' radii: no two flakes the same lump. */
  corners: [number, number, number, number];
  turn: number;
  /** When it is on its way, as shares of the snowfall (0..1). */
  from: number;
  to: number;
  /** Its way down: from y0 to y1, and its x at `path`'s even steps, swaying as it drifts. */
  y0: number;
  y1: number;
  xs: number[];
}

const DEPTHS = [
  { size: [2.4, 3.6], speed: [32, 46], sway: 6 },
  { size: [4, 5.8], speed: [50, 68], sway: 10 },
  { size: [6.6, 9.6], speed: [74, 98], sway: 14 },
] as const;

/** Flakes for a whole snowfall over a 390 × 844 phone; a larger window takes more, up to `MOST`. */
const FLAKES = 140;
const MOST = 170;

/**
 * Every flake of one snowfall over a `width` × `height` window. Some are in the air already as it begins, so the first
 * seconds are the densest; then fewer and fewer come, and each has melted or left the window by the end.
 */
export function snowfall(width: number, height: number, seed = 2412): Flake[] {
  const next = seeded(seed);
  const within = ([low, high]: readonly [number, number]) => low + (high - low) * next();
  const seconds = SNOW_MS / 1000;
  const count = Math.min(MOST, Math.round(FLAKES * Math.max(0.6, Math.min(2, (width * height) / (390 * 844)))));
  return Array.from({ length: count }, (_, i): Flake => {
    const depth = (i % 7 < 3 ? 0 : i % 7 < 5 ? 1 : 2) as Flake["depth"];
    const kind = DEPTHS[depth];
    const size = within(kind.size);
    const speed = within(kind.speed);
    // Two in five are in the air as it begins; the others follow, most of them early.
    const early = i % 5 < 2;
    const start = early ? 0 : 0.2 + 16 * next() ** 1.8;
    const y0 = early ? height * (next() * 0.85 - 0.1) : -12;
    const life = Math.min((height + 12 - y0) / speed, seconds - start, depth === 0 ? 11 : 14);
    const drift = speed * life * (0.1 + 0.12 * next());
    const x0 = next() * (width + 60) - 60;
    const phase = next() * Math.PI * 2;
    const turns = life / (3.2 + 2 * next());
    const steps = Math.max(4, Math.round(turns * 4));
    const lump = () => size * (0.32 + 0.22 * next());
    return {
      depth,
      width: size * (0.9 + 0.25 * next()),
      height: size * (0.85 + 0.2 * next()),
      corners: [lump(), lump(), lump(), lump()],
      turn: Math.round(next() * 90),
      from: start / seconds,
      to: (start + life) / seconds,
      y0,
      y1: y0 + speed * life,
      xs: Array.from({ length: steps + 1 }, (_, k) => x0 + (drift * k) / steps + kind.sway * Math.sin(phase + (turns * Math.PI * 2 * k) / steps)),
    };
  });
}

/** How far the rim's drawing reaches over the composer's top edge, and how tall it is in all. */
export const RIM_OVER = 14;
export const RIM_HEIGHT = 44;
/** The lowest an icicle hangs under the edge: a line of text starts 14 under it. */
export const RIM_UNDER = 11;

/** A share between 0 and 1 of an index, the same every time. */
const scatter = (i: number) => {
  const v = Math.sin(i * 127.1 + 311.7) * 43758.5453;
  return v - Math.floor(v);
};

/** How far under the box's top its edge is at `x`: 0 along the straight, down the arc at its corners. */
export function edgeDrop(x: number, width: number, radius: number): number {
  const inFrom = Math.min(x, width - x);
  if (inFrom >= radius) return 0;
  const over = radius - Math.max(0, inFrom);
  return radius - Math.sqrt(Math.max(0, radius * radius - over * over));
}

/**
 * The snow on a rounded box's top edge as SVG paths, the edge at `RIM_OVER`: lumps over it, a soft underside with a few
 * icicles, thinning out down both corners. Lumps stand at fixed places from the left, so a wider box has more of them and
 * none moves. `grown` (0..1) is how much of it lies there yet. `body` is all of it, `over` its top line, `under` its underside (for the shade).
 */
export function snowRim(width: number, radius: number, grown = 1): { body: string; over: string; under: string; lowest: number; highest: number } {
  const start = Math.min(5, radius * 0.2);
  const end = width - start;
  const thin = (x: number) => grown * Math.sqrt(Math.max(0, Math.min(1, (x - start) / 22, (end - x) / 22)));
  const lump = (x: number) => {
    // Lumps of 24 to 46 wide, each a low hill.
    let from = 0;
    for (let i = 0; from <= width; i++) {
      const wide = 24 + 22 * scatter(i);
      if (x < from + wide) return Math.sin(((x - from) / wide) * Math.PI) ** 0.7 * (3 + 3.6 * scatter(i + 40));
      from += wide;
    }
    return 0;
  };
  const icicle = (x: number) => {
    // One in two of the places 23 apart holds one.
    const place = Math.round(x / 23);
    if (scatter(place + 7) < 0.5) return 0;
    const at = place * 23 + 5 * (scatter(place + 90) - 0.5);
    const long = 3 + 3.2 * scatter(place + 13);
    return Math.max(0, 1 - Math.abs(x - at) / 2.6) ** 1.25 * long;
  };
  const points: { x: number; top: number; under: number }[] = [];
  const step = 1.3;
  for (let x = start; x <= end + 0.001; x += step) {
    const edge = edgeDrop(x, width, radius);
    const taper = thin(x);
    points.push({
      x,
      top: RIM_OVER + edge - taper * (3.6 + lump(x)),
      under: RIM_OVER + edge + taper * Math.min(RIM_UNDER, 3.4 + 1.5 * Math.sin(x / 9.5) + 0.7 * Math.sin(x / 4.3 + 1) + icicle(x)),
    });
  }
  const at = (x: number, y: number) => `${x.toFixed(1)} ${y.toFixed(1)}`;
  const top = points.map((p) => at(p.x, p.top)).join(" L");
  const back = [...points].reverse().map((p) => at(p.x, p.under)).join(" L");
  return {
    body: `M${top} L${back} Z`,
    over: `M${top}`,
    under: `M${back}`,
    lowest: Math.max(...points.filter((p) => edgeDrop(p.x, width, radius) === 0).map((p) => p.under)) - RIM_OVER,
    highest: RIM_OVER - Math.min(...points.map((p) => p.top)),
  };
}

/** The rim lies there whole after this much of the first snowfall, grown in this many steps (each under half a point). */
export const RIM_GROWS_MS = 16_000;
export const RIM_STEPS = 24;

/** The song's beat (200 a minute): the cat bobs once every two. */
export const BEAT_MS = 300;
