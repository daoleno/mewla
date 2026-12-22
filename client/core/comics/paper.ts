/**
 * What is on a comic's paper before the picture is: the agent's slips while it thinks, and the pencil lines while it
 * draws. Pure geometry on a 100 × 150 sheet and a clock in seconds, so both hosts draw the same and a test can read it.
 */
export type Point = readonly [number, number];
export interface Stroke {
  points: readonly Point[];
  width: number;
  alpha: number;
  /** When the pen starts it, and for how long it runs. */
  start: number;
  lasts: number;
}

export const SHEET = { width: 100, height: 150 };
/** The four panels: x, y, width, height. */
export const PANELS: ReadonlyArray<readonly [number, number, number, number]> = [[4, 4, 45, 68], [51, 4, 45, 68], [4, 78, 45, 68], [51, 78, 45, 68]];

/** A hand is never quite straight: a fixed wobble, the same every time a line is drawn. */
function hand(points: readonly Point[], seed: number): Point[] {
  const out: Point[] = [];
  points.forEach((point, i) => {
    const next = points[i + 1];
    out.push(point);
    if (!next) return;
    const length = Math.hypot(next[0] - point[0], next[1] - point[1]);
    const steps = Math.floor(length / 9);
    for (let k = 1; k <= steps; k++) {
      const at = k / (steps + 1);
      const off = Math.sin(seed * 7.3 + i * 3.1 + k * 2.2) * 0.35;
      out.push([point[0] + (next[0] - point[0]) * at + (off * (next[1] - point[1])) / length, point[1] + (next[1] - point[1]) * at - (off * (next[0] - point[0])) / length]);
    }
  });
  return out;
}

const arc = (cx: number, cy: number, rx: number, ry: number, from: number, to: number, steps = 12): Point[] =>
  Array.from({ length: steps + 1 }, (_, i) => { const a = from + ((to - from) * i) / steps; return [cx + rx * Math.cos(a), cy + ry * Math.sin(a)] as const; });
const TURN = Math.PI * 2;

// One small thing per panel, never what the comic will show: a cat's face, a box, a question, a lamp.
const DOODLES: ReadonlyArray<ReadonlyArray<readonly Point[]>> = [
  [[...arc(22, 34, 12, 10, Math.PI * 1.25, Math.PI * 1.25 + TURN)], [[12, 27], [12, 16], [19, 23]], [[25, 23], [32, 16], [32, 27]], [[17, 33], [17, 35]], [[27, 33], [27, 35]], arc(22, 38, 3, 2, 0, Math.PI, 6)],
  [[[10, 26], [34, 26], [34, 46], [10, 46], [10, 26]], [[10, 26], [16, 18], [40, 18], [34, 26]], [[34, 46], [40, 38], [40, 18]], [[18, 26], [18, 34], [26, 34], [26, 26]]],
  [[...arc(22, 22, 7, 7, Math.PI, TURN + Math.PI / 2, 12), [22, 38]], [[22, 43], [22, 44]], [[6, 48], [13, 44], [20, 48], [27, 44], [34, 48], [40, 45]]],
  [[...arc(22, 30, 8, 8, 0, TURN)], [[22, 10], [22, 17]], [[8, 16], [13, 21]], [[36, 16], [31, 21]], [[19, 39], [25, 39]], [[20, 43], [24, 43]]],
];

const SPEED = 34;

/** Everything the pen does, one stroke after another: the frames, each panel in turn, then shading for as long as it takes. */
export const STROKES: readonly Stroke[] = (() => {
  const out: Stroke[] = [];
  let clock = 0.3;
  const put = (points: readonly Point[], width: number, alpha: number, speed = SPEED) => {
    const drawn = hand(points, out.length + 1);
    const lasts = Math.max(0.25, lengthOf(drawn) / speed);
    out.push({ points: drawn, width, alpha, start: clock, lasts });
    clock += lasts + 0.22;
  };
  for (const [x, y, w, h] of PANELS) put([[x, y], [x + w, y], [x + w, y + h], [x, y + h], [x, y]], 1, 0.9, 110);
  PANELS.forEach(([x, y, w, h], k) => {
    put([[x, y + h - 11], [x + w, y + h - 11]], 0.8, 0.7);
    for (const line of DOODLES[k]!) put(line.map(([px, py]) => [x + px, y + py] as const), 0.8, 0.5, 14);
  });
  for (let pass = 0; pass < 3; pass++) {
    PANELS.forEach(([x, y, w, h]) => {
      const left = x + 4 + pass * 13;
      const foot = y + h - 14;
      put(Array.from({ length: 9 }, (_, i) => [left + i * 1.4 + (i % 2 ? 3 : 0), foot - (i % 2 ? 9 : 0)] as const).filter(([px]) => px < x + w - 2), 0.6, 0.28, 9);
    });
  }
  return out;
})();

export function lengthOf(points: readonly Point[]): number {
  let sum = 0;
  for (let i = 1; i < points.length; i++) sum += Math.hypot(points[i]![0] - points[i - 1]![0], points[i]![1] - points[i - 1]![1]);
  return sum;
}

/** The first `share` of a line. */
export function part(points: readonly Point[], share: number): Point[] {
  if (share >= 1) return [...points];
  let left = lengthOf(points) * Math.max(0, share);
  const out: Point[] = [points[0]!];
  for (let i = 1; i < points.length; i++) {
    const [a, b] = [points[i - 1]!, points[i]!];
    const length = Math.hypot(b[0] - a[0], b[1] - a[1]);
    if (length >= left) {
      const at = length ? left / length : 0;
      out.push([a[0] + (b[0] - a[0]) * at, a[1] + (b[1] - a[1]) * at]);
      return out;
    }
    left -= length;
    out.push(b);
  }
  return out;
}

/** Where the pen is after `seconds`: its tip, and the panel it is in. */
export function penAt(seconds: number): { tip: Point; panel: number } {
  const now = [...STROKES].reverse().find((stroke) => stroke.start <= seconds) ?? STROKES[0]!;
  const tip = part(now.points, (seconds - now.start) / now.lasts).at(-1)!;
  const panel = PANELS.findIndex(([x, y, w, h]) => tip[0] >= x - 1 && tip[0] <= x + w + 1 && tip[1] >= y - 1 && tip[1] <= y + h + 1);
  return { tip, panel: Math.max(0, panel) };
}

/** One thought takes this long: it is written on a slip, crossed out, crumpled and dropped. */
export const THOUGHT = 5;
const PILE: readonly Point[] = [[14, 134], [27, 140], [82, 136], [71, 141], [90, 142], [20, 143], [61, 142], [40, 143]];

/** The slip in hand after `seconds` of thinking, and how many lie on the floor. */
export function thinkingAt(seconds: number): { written: number; crossed: number; falling: number; pile: readonly Point[]; land: Point } {
  const n = Math.floor(seconds / THOUGHT);
  const at = seconds - n * THOUGHT;
  const share = (from: number, to: number) => Math.min(1, Math.max(0, (at - from) / (to - from)));
  return { written: share(0.3, 2.4), crossed: share(2.9, 3.5), falling: share(3.9, 4.7), pile: PILE.slice(0, Math.min(n, PILE.length)), land: PILE[n % PILE.length]! };
}
