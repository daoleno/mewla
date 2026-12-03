// Bug 7c0e8550f: every move onto the direct path reset the move backoff, so a direct path that kept dying soon after
// each move was moved onto again at the first backoff every time (ping-pong). Property: over any run of moves, the wait
// before the next one is the first backoff doubled once for every failed move or moved socket that died soon since
// the last one that held (capped at the max); a swap alone never changes it.
import { expect, test } from "bun:test";
import fc from "fast-check";
import { nextMoveBackoffMs, transportTiming, type MoveOutcome } from "./transport";

/** One move: its socket did not open, or it swapped in and the moved socket later died soon or held. */
const move = fc.constantFrom<MoveOutcome[]>(["failed"], ["swapped", "died"], ["swapped", "died"], ["swapped", "held"], ["swapped"]);

test("prop: a path that keeps dying soon after each move is moved onto ever more rarely until one holds", () => {
  fc.assert(
    fc.property(fc.array(move, { minLength: 1, maxLength: 12 }), (moves) => {
      const { moveBackoffMs: first, moveBackoffMaxMs: max } = transportTiming;
      let backoff = first;
      let strikes = 0;
      for (const outcome of moves.flat()) {
        backoff = nextMoveBackoffMs(backoff, outcome);
        if (outcome === "failed" || outcome === "died") strikes += 1;
        if (outcome === "held") strikes = 0;
        expect(backoff).toBe(Math.min(first * 2 ** strikes, max));
      }
    }),
  );
});
