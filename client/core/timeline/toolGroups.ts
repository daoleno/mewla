import { isWorkingRow } from "../conversation/timeline";
import type { TimelineItem } from "./types";

/** Where a tool row stands among its neighbours: `ABOVE` and `BELOW` say another tool row is there. */
export const ABOVE = 1;
export const BELOW = 2;

type Row = { id: string; type: string };
const isTool = (row: Row | undefined) => row?.type === "activity" && !isWorkingRow(row as TimelineItem);

/**
 * Tool rows next to each other belong together: the thread keeps a message's gap only before the first and after the
 * last of them (owner 12-24). By id, the sides on which a tool row has another one; a row that stands alone is not in it.
 */
export function toolNeighbours(rows: readonly Row[]): ReadonlyMap<string, number> {
  const sides = new Map<string, number>();
  for (let index = 0; index < rows.length; index += 1) {
    if (!isTool(rows[index])) continue;
    const side = (isTool(rows[index - 1]) ? ABOVE : 0) | (isTool(rows[index + 1]) ? BELOW : 0);
    if (side) sides.set(rows[index]!.id, side);
  }
  return sides;
}

export function sameNeighbours(left: ReadonlyMap<string, number>, right: ReadonlyMap<string, number>): boolean {
  if (left.size !== right.size) return false;
  for (const [id, side] of left) if (right.get(id) !== side) return false;
  return true;
}
