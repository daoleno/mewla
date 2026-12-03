// Bug 051b75dcc: every report the hosts kept became a sheet over the app on its next start ("Mewla hit an error" for
// each 2 s cut-off the app survived). Property: for any set of kept reports, the person is shown something exactly
// when three runs that ended (a Java or native crash, a JS engine stopped) lie within ten minutes, and then only
// those runs, newest first; errors the app survived and ANRs never show.
import { expect, test } from "bun:test";
import fc from "fast-check";
import { crashesToShow, type CrashReport } from "./crash";

const MIN = 60_000;
const LOOP_RUNS = 3;
const LOOP_MS = 10 * MIN;
const BASE = Date.parse("2026-11-15T08:00:00Z");

const report = fc.record({
  kind: fc.constantFrom<CrashReport["kind"]>("java", "native", "js", "js", "anr"),
  text: fc.constantFrom("Error: interrupted", "TypeError: x is undefined", "JS engine ran out of memory", "JS engine was stopped"),
  at: fc.integer({ min: 0, max: 40 * MIN }),
});

const ended = (r: CrashReport) => r.kind === "java" || r.kind === "native" || (r.kind === "js" && /ran out of memory|was stopped/.test(r.text));

test("prop: only a crash loop is shown, and only its ended runs", () => {
  fc.assert(
    fc.property(fc.array(report, { maxLength: 8 }), (drawn) => {
      const reports: CrashReport[] = drawn.map((r, i) => ({ id: `r${i}`, kind: r.kind, at: BASE + r.at, text: `Mewla 0.4 (1)\n\n${r.text}` }));
      const runs = reports.filter(ended).sort((a, b) => a.at - b.at);
      const loop = runs.some((first, i) => i + LOOP_RUNS - 1 < runs.length && runs[i + LOOP_RUNS - 1]!.at - first.at <= LOOP_MS);
      const shown = crashesToShow(reports);
      expect(shown.map((r) => r.id).sort()).toEqual(loop ? runs.map((r) => r.id).sort() : []);
      for (let i = 1; i < shown.length; i++) expect(shown[i - 1]!.at).toBeGreaterThanOrEqual(shown[i]!.at);
    }),
  );
});
