/**
 * Brain's sideways swipes on a phone (owner 12-17: 「左滑…把点击猫猫头像之后的那个界面唤出来，右滑的时候把 work 唤出来，但是不能
 * 干扰…浏览 brain 历史的时候稍微滑了一下就被唤出来」). On Brain's thread a finger moving left brings the cat's page in from
 * the right, as every pushed page comes, so the system's Back (iOS's edge swipe to the right, Android's Back) takes
 * it out the way it came; a finger moving right brings Work (the tray) in from the left, the drawer's side.
 *
 * What keeps it out of the way of reading: the pan is decided natively, once per touch — it activates only after
 * `activeOffsetX` sideways before `failOffsetY` up or down (a drag within about 32° of level), and a touch that
 * moved up or down first is the thread's scroll for the rest of its life, whatever it drifts after. A touch that
 * starts by a screen edge is the system's (Android's Back on both edges, iOS's edge swipe), one on a code block or a
 * table is theirs (ui/kit/sideways.ts), and the composer and the header have no pan. While it moves, Brain's page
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

/** The page a swipe moving `dx` brings in: left the cat's page (from the right), right Work (from the left). */
export function sideTarget(dx: number): SideTarget {
  return dx < 0 ? "computer" : "work";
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

/**
 * Whether Markdown holds a table (a row of cells over a `---` delimiter row): a reply with one scrolls sideways inside
 * itself, and no view of the app's is around the table alone (it is drawn inside the text), so a swipe begun anywhere
 * on that reply is left to it.
 */
export function holdsTable(markdown: string): boolean {
  const lines = markdown.split("\n");
  return lines.some((line, i) => i > 0 && lines[i - 1]!.includes("|") && /^[ \t|:-]+$/.test(line) && line.includes("|") && line.includes("-"));
}
