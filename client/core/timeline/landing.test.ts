import { describe, expect, test } from "bun:test";
import { landingStep } from "./landing";

/** A list whose rows above the target are placed by estimates: each scroll lands `drift` off, less each time. */
function land(card: { inRow: number; height: number; below: number }, drifts: number[]) {
  const room = { under: 100, viewport: 800 };
  let aim = room.under;
  let was: number | undefined;
  for (let step = 0; step < 20; step += 1) {
    // The end of the thread stops the list: `below` is all there is under the card.
    const top = Math.max(aim + card.inRow + (drifts[step] ?? 0), room.viewport - card.below - card.height);
    const next = landingStep({ top, height: card.height, ...room, aim, was });
    if (next.there) return { top, step };
    was = top;
    aim = next.aim;
  }
  return null;
}

describe("the list goes to a card, not to its reply", () => {
  test("a card at the end of a long reply is in view whole, however far down it is", () => {
    const at = land({ inRow: 1640, height: 296, below: 5000 }, [0])!;
    expect(at.top).toBeGreaterThanOrEqual(100);
    expect(at.top + 296).toBeLessThanOrEqual(800);
  });

  test("rows placed by estimates are corrected until it is there", () => {
    const at = land({ inRow: 900, height: 300, below: 5000 }, [2400, -1300, 700, 0])!;
    expect(at.top).toBeGreaterThanOrEqual(100);
    expect(at.top + 300).toBeLessThanOrEqual(800);
  });

  test("a card taller than the screen stands from its top", () => {
    expect(land({ inRow: 1200, height: 1100, below: 5000 }, [])!.top).toBe(100);
  });

  test("the newest card, by the thread's end, is as far up as the list goes, and that is there", () => {
    expect(land({ inRow: 500, height: 900, below: 20 }, [])).not.toBeNull();
  });
});
