// Bug d814ca95a: a host's empty answer at epoch 0 (a program on the alternate screen from the start) read as out of
// step, so the view resynced, and was voided, every 750 ms. Property: a view that holds nothing never resyncs on any
// run of empty epoch-0 answers, whatever their pane, grid or modes; and the history it holds stays empty.
import { expect, test } from "bun:test";
import fc from "fast-check";
import { TerminalHistoryModel, type HistoryDelta } from "./history";

const emptyAnswer: fc.Arbitrary<HistoryDelta> = fc.record({
  pane_id: fc.constantFrom("%0", "%1", "p1", ""),
  cols: fc.integer({ min: 2, max: 300 }),
  rows: fc.integer({ min: 2, max: 120 }),
  alternate: fc.boolean(),
  mouse: fc.boolean(),
}).map((modes) => ({ ...modes, epoch: 0, reset: false, first: 0, from: 0, next: 0, lines: [] }));

test("prop: empty epoch-0 answers to an empty view are in step, never a resync", () => {
  fc.assert(
    fc.property(fc.boolean(), fc.array(emptyAnswer, { minLength: 1, maxLength: 6 }), (cleared, answers) => {
      const model = new TerminalHistoryModel();
      if (cleared) model.clear();
      for (const answer of answers) {
        expect(model.applyDelta(answer)).not.toBe("resync");
        expect(model.lines).toEqual([]);
      }
    }),
  );
});
