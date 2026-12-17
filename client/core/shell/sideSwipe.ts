/**
 * Brain's sideways swipes on a phone (owner 12-17, round 2: each page comes from its own side, where its control is):
 * on Brain's thread a finger moving right pulls the cat's page (the computer page) in from the left, where the cat
 * is, and a finger moving left pulls Work (the tray) in from the right, where its control is. Each goes back the way
 * it came: a finger moving the other way, the system's Back, a tap on the scrim.
 *
 * What keeps it out of the way of reading: the pan is decided natively, once per touch — it activates only after
 * `activeOffsetX` sideways before `failOffsetY` up or down (a drag within about 32° of level), and a touch that
 * moved up or down first is the thread's scroll for the rest of its life, whatever it drifts after. A touch that
 * starts by a screen edge is the system's (Android's Back on both edges, iOS's edge swipe), one on a code block or a
 * table is theirs (ui/kit/sideways.tsx), and the composer and the header have no pan. While it moves, Brain's page
 * follows the finger on a rubber band; a release short of `commit` (and not a flick) puts it back.
 *
 * The numbers and the arithmetic are here; `ui/home/SidePull.tsx` draws it. Distances in points, velocities in
 * points per second (the pan's own), positive to the right.
 */
export const SIDE_SWIPE = {
  /** The pan activates past this sideways… */
  activeOffsetX: 16,
  /** …unless the finger went this far up or down first (then the thread's scroll keeps the touch). */
  failOffsetY: 10,
  /** A touch that goes down this close to either side of the screen is the system's back gesture. */
  edge: 24,
  /** Let go past this, the page opens… */
  commit: 72,
  /** …or past this with a flick (faster than `fling` the same way). */
  flick: 32,
  fling: 600,
  /** The rubber band: the page follows the finger point for point at first and never goes further than this. */
  band: 120,
  /** How the page settles back. */
  spring: { stiffness: 380, damping: 39 },
} as const;

/** What a sideways swipe on Brain opens: the cat's page (the computer page) or Work (the tray). */
export type SideTarget = "computer" | "work";

/** The page a swipe moving `dx` brings in: right the cat's page (from the left), left Work (from the right). */
export function sideTarget(dx: number): SideTarget {
  return dx > 0 ? "computer" : "work";
}

/** The side a page comes from, and goes back to: the cat's from the left, Work's from the right. */
export function sideOf(target: SideTarget): "left" | "right" {
  return target === "computer" ? "left" : "right";
}

/**
 * Whether a release of the open page's own drag closes it: `dx` and `vx` along the screen (positive to the right),
 * `from` the side it came from. Only the way back counts, past `commit` unless flung back, or a flick past `flick`.
 */
export function sideDismissed(from: "left" | "right", dx: number, vx: number): boolean {
  const back = from === "left" ? -1 : 1;
  const distance = dx * back;
  const along = vx * back;
  if (distance >= SIDE_SWIPE.commit && along > -SIDE_SWIPE.fling) return true;
  return distance >= SIDE_SWIPE.flick && along >= SIDE_SWIPE.fling;
}

/** Whether a pan that activated may be Brain's swipe: not begun by a screen edge, where the system's back gesture is. */
export function sideSwipeCounts(options: { originX: number; width: number }): boolean {
  const { originX, width } = options;
  if (!(width > 0)) return false;
  return originX >= SIDE_SWIPE.edge && originX <= width - SIDE_SWIPE.edge;
}

/** What a release opens: past `commit` unless flung back, or a flick the same way past `flick`; else nothing (it goes back). */
export function sideSwipeOutcome(dx: number, vx: number): SideTarget | null {
  const distance = Math.abs(dx);
  if (distance === 0) return null;
  const along = Math.sign(dx) * vx;
  if (distance >= SIDE_SWIPE.commit && along > -SIDE_SWIPE.fling) return sideTarget(dx);
  if (distance >= SIDE_SWIPE.flick && along >= SIDE_SWIPE.fling) return sideTarget(dx);
  return null;
}

/** Where the page is for a finger `dx` away: point for point at first, slower and slower, never past `band`. */
export function rubberBand(dx: number): number {
  const band = SIDE_SWIPE.band;
  return dx / (1 + Math.abs(dx) / band);
}

/** `rubberBand` as an interpolation the UI thread runs (piecewise, clamped at the ends). */
export function rubberBandStops(): { inputRange: number[]; outputRange: number[] } {
  const right = [0, 8, 16, 32, 48, 72, 96, 128, 176, 240, 320, 440, 600, 900];
  const inputRange = [...right.slice(1).reverse().map((x) => -x), ...right];
  return { inputRange, outputRange: inputRange.map(rubberBand) };
}

