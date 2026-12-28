import type { PieceReaction } from "./types";

/** `reactions` off the wire (`work_id`), or normalized before (`work`). */
export function normalizeReactions(raw: unknown): PieceReaction[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  const out = raw.flatMap((on: { emoji?: unknown; words?: unknown; work?: unknown; work_id?: unknown; at?: unknown } | null) => {
    if (typeof on?.emoji !== "string") return [];
    const work = on.work_id ?? on.work;
    return [{ emoji: on.emoji, words: typeof on.words === "string" ? on.words : "", ...(typeof work === "string" && work ? { work } : {}), ...(typeof on.at === "number" ? { at: on.at } : {}) }];
  });
  return out.length ? out : undefined;
}

export function sameReactions(left?: readonly PieceReaction[], right?: readonly PieceReaction[]): boolean {
  return left === right || JSON.stringify(left ?? []) === JSON.stringify(right ?? []);
}
