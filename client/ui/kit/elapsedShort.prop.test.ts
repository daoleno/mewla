// Bug 81cb2e30a: the Working line and tray rows said "1m" after 5 s and "3h" after 3 h 59 m (one elapsed form, SPEC §11).
// Property: the shown elapsed time never exceeds the true one and is short of it by less than its finest unit
// (1 s under a minute, 1 m under a day, 1 h after); a start in the future reads 0s.
import { describe, expect, test } from "nsh/test";
import fc from "fast-check";
import { elapsedShort } from "../../core/sessions/activity";

const UNIT: Record<string, number> = { s: 1_000, m: 60_000, h: 3_600_000, d: 86_400_000 };

/** "2h 57m" → its milliseconds; null for anything else. */
function parse(text: string): number | null {
  if (!/^\d+[smhd](?: \d+[smhd])?$/.test(text)) return null;
  return text.split(" ").reduce((sum, part) => sum + Number(part.slice(0, -1)) * UNIT[part.slice(-1)]!, 0);
}

describe("elapsed time", () => {
  test("prop: never more than the truth, short of it by less than its finest unit", () => {
    const now = Date.UTC(2026, 10, 13, 9, 0, 0);
    fc.assert(
      fc.property(fc.integer({ min: -3_600_000, max: 60 * 86_400_000 }), (ago) => {
        const shown = parse(elapsedShort(now - ago, now));
        expect(shown).not.toBeNull();
        const truth = Math.max(0, ago);
        const unit = shown! < 60_000 ? 1_000 : shown! < 86_400_000 ? 60_000 : 3_600_000;
        expect(shown! <= truth).toBe(true);
        expect(truth - shown! < unit).toBe(true);
      }),
    );
  });
});
