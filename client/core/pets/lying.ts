import type { PetState } from "../settings/petPreview";

/**
 * The cat on the edge of Brain's message box (ui/home/BoxCat.tsx; Labs, Feed): how each of its states lies there. Points.
 */
/** The press's target over the edge: it takes nothing of the box under it. */
export const LYING = {
  width: 68,
  height: 48,
  /** From the box's end to the target. */
  end: 20,
  /** Where a strip over the box has its own × at that end, the cat lies clear of it. */
  endBesideClose: 52,
  nap: 66,
  sit: 61,
} as const;

export interface LyingPose {
  state: PetState;
  size: number;
  /** The edge's height on the picture, as a share of it from the top: what is lower is behind the box. */
  edge: number;
  /** Its body behind the edge and the paws over it, or in front of the edge whole (its laptop stands on it). */
  paws: boolean;
}

/** `down`: the person reads back in the thread, and the cat goes down behind the edge to its eyes and paws. */
export function lyingPose(state: PetState, down = false): LyingPose {
  const nap = state === "idle" || state === "offline";
  const size = nap ? LYING.nap : LYING.sit;
  if (down) return { state, size, edge: nap ? 0.66 : 0.5, paws: true };
  if (nap) return { state, size, edge: 0.84, paws: true };
  if (state === "waking") return { state, size, edge: 0.8, paws: true };
  return { state, size, edge: state === "laptop" ? 0.95 : 0.93, paws: false };
}

/** The middle of each sleeping pet's paws, from the picture's middle, as a share of it. */
export const PAWS_AT: Record<string, number> = { p05: -0.19, p11: -0.125, p12: -0.2, p13: -0.17, p14: -0.08, p15: -0.145 };

/**
 * The newspaper beside the cat says something new is in the Feed, and only when the cat has nothing of Brain's to say: it
 * sleeps, Brain asks nothing, and the person neither types nor reads back.
 */
export function newsBeside(at: { news: boolean; state: PetState; asks: boolean; typing: boolean; reading: boolean }): boolean {
  return at.news && at.state === "idle" && !at.asks && !at.typing && !at.reading;
}
