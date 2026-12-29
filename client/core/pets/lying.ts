import type { PetState } from "../settings/petPreview";
import drawn from "./lying.json";

/**
 * The cat on the edge of Brain's message box (ui/home/BoxCat.tsx; Labs, Feed): what it does there, and by which drawn way
 * it gets from one pose to the next. Every picture is a whole drawing with the box's edge in it, on one canvas and at one
 * scale for all pets (`lying.json`, in the drawings' points), so nothing is moved, cut or laid over it here.
 */
export type LyingPose = "rest" | "type" | "work" | "ask" | "down" | "news";
export type LyingWay = "rest-type" | "type-rest" | "rest-work" | "work-rest" | "rest-ask" | "ask-rest" | "work-ask" | "ask-work" | "rest-down" | "down-rest" | "down-news" | "news-down";
/** The poses that move: asleep and at work it breathes, asking it pats the edge, with the paper it reads and turns the page. The others hold the last picture of the way to them. */
export type LyingLoop = "rest" | "work" | "ask" | "news";

export const LYING_POSES: readonly LyingPose[] = ["rest", "type", "work", "ask", "down", "news"];
export const LYING_LOOPS: readonly LyingLoop[] = ["rest", "work", "ask", "news"];
/** How often each is played before it lies still; at work it goes on. */
export const LYING_TIMES: Record<LyingLoop, number> = { rest: 4, work: Infinity, ask: 2, news: 4 };
export const LYING_WAYS: readonly LyingWay[] = ["rest-type", "type-rest", "rest-work", "work-rest", "rest-ask", "ask-rest", "work-ask", "ask-work", "rest-down", "down-rest", "down-news", "news-down"];

/** How large it lies there, of its drawings' points: a small thing on the edge, not a figure of the page (owner 12-29). */
const SIZE = 0.65;

/** The canvas in points: its size, the edge's height on it from the top, and where the sleeping cat's body starts and ends. */
export const LYING_CANVAS: { width: number; height: number; edge: number; left: number; right: number } = {
  width: drawn.canvas.width * SIZE,
  height: drawn.canvas.height * SIZE,
  edge: drawn.canvas.edge * SIZE,
  left: drawn.canvas.left * SIZE,
  right: drawn.canvas.right * SIZE,
};

/** How long each clip takes, once through. */
export function lyingMs(pet: string, clip: LyingWay | LyingLoop): number {
  return (drawn.pets as Record<string, Record<string, number>>)[pet]![clip]!;
}

/** Points. */
export const LYING = {
  /** What it stands in above the edge: at rest the thread ends over it, and read back it passes behind it, all of it in sight. */
  height: 37,
  /** The press's target over the edge, up into the dock's own room over that: it takes nothing of the box under it. */
  target: 44,
  /** From the box's end to its body: beside Send, clear of the × of what lies on the box. */
  end: 50,
} as const;

/**
 * Its pose. Reading back comes first, so that it takes no room from what is read; then what waits for the person. While
 * something in the Feed is unread it reads the paper, whatever Brain and the person do meanwhile (owner 12-30): a question
 * it only taps for (`patted`: it did), then it reads on. The paper stands on the edge and covers nothing of the box.
 */
export function lyingPose(at: { state: PetState; asks: boolean; patted: boolean; typing: boolean; reading: boolean; news: boolean }): LyingPose {
  if (at.reading) return "down";
  if ((at.asks || at.state === "attention") && !(at.news && at.patted)) return "ask";
  if (at.state === "offline" || at.state === "homeless") return "rest";
  if (at.news) return "news";
  if (at.state !== "idle") return "work";
  if (at.typing) return "type";
  return "rest";
}

/** Asleep but for one eye: what starts with a sleeping cat starts with this one too. */
const from = (pose: LyingPose): readonly LyingPose[] => (pose === "type" ? ["type", "rest"] : [pose]);

/** The ways from one pose to another, in order: the fewest there are. */
export function lyingWays(start: LyingPose, end: LyingPose): LyingWay[] {
  let open: { at: LyingPose; ways: LyingWay[] }[] = [{ at: start, ways: [] }];
  const seen = new Set<LyingPose>([start]);
  while (open.length > 0) {
    const next: typeof open = [];
    for (const { at, ways } of open) {
      if (at === end) return ways;
      for (const way of LYING_WAYS) {
        const [a, b] = way.split("-") as [LyingPose, LyingPose];
        if (!from(at).includes(a) || seen.has(b)) continue;
        seen.add(b);
        next.push({ at: b, ways: [...ways, way] });
      }
    }
    open = next;
  }
  return [];
}

/** The pose a way ends in. */
export const lyingEnd = (way: LyingWay): LyingPose => way.split("-")[1] as LyingPose;
