// Bug 7f558e221: once a crash was sent to the computer the hosts forgot it, so a crash loop whose runs reconnect in
// between never had three ended runs on hand and never showed. Property: over any run of app starts (each after a
// crash or an error, every kept report sent, the hosts keeping what the sheet shows or `keptForLoop` keeps), the
// sheet shows at the first start where three runs that ended lie within the loop window, and never before.
import { expect, test } from "bun:test";
import fc from "fast-check";
import { CRASH_LOOP, crashesToShow, keptForLoop, type CrashReport } from "./crash";

const MIN = 60_000;
const BASE = Date.parse("2026-11-15T08:00:00Z");

const run = fc.record({
  kind: fc.constantFrom<CrashReport["kind"]>("java", "native", "js", "js", "anr"),
  outOfMemory: fc.boolean(),
  startAfterMs: fc.integer({ min: 1_000, max: 30_000 }),
  nextCrashAfterMs: fc.integer({ min: 0, max: 8 * MIN }),
});

const ended = (report: CrashReport) => report.kind === "java" || report.kind === "native" || (report.kind === "js" && /ran out of memory/.test(report.text));

test("prop: a crash loop shows on the start that completes it, though every crash was sent between runs", () => {
  fc.assert(
    fc.property(fc.array(run, { minLength: 1, maxLength: 8 }), (runs) => {
      let kept: CrashReport[] = [];
      const all: CrashReport[] = [];
      let at = BASE;
      for (const [index, step] of runs.entries()) {
        const report: CrashReport = { id: `r${index}`, kind: step.kind, at, text: step.kind === "js" && step.outOfMemory ? "Mewla 0.4 (1)\n\nJS engine ran out of memory" : "Mewla 0.4 (1)\n\nError: boom" };
        kept.push(report);
        all.push(report);
        const now = at + step.startAfterMs;
        const endedRuns = all.filter(ended).map((r) => r.at).sort((a, b) => a - b);
        const loop = endedRuns.some((start, i) => i + CRASH_LOOP.runs - 1 < endedRuns.length && endedRuns[i + CRASH_LOOP.runs - 1]! - start <= CRASH_LOOP.withinMs);
        const shown = crashesToShow(kept);
        expect(shown.length > 0).toBe(loop);
        if (loop) return;
        // Every kept report went to the computer; the hosts keep only what is shown and what can still make a loop.
        const showing = new Set(shown.map((r) => r.id));
        kept = kept.filter((r) => showing.has(r.id) || keptForLoop(r, now));
        at = now + step.nextCrashAfterMs;
      }
    }),
  );
});
