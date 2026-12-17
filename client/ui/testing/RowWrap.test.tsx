import { describe, expect, open, test } from "nsh/test";

const PROBE = "./RowProbeApp.tsx";

/**
 * A row's title keeps its longest word whole when a control follows it (owner 12-17 "Appeara / nce", 12-18 "claude-o /
 * pus-5-5"): measured as the engine lays it out, at the owner's phone (363 points) and at large text, never as Chrome would.
 */
const SIZES: ReadonlyArray<{ width: number; fontScale: number }> = [{ width: 363, fontScale: 1 }, { width: 363, fontScale: 1.3 }, { width: 320, fontScale: 1.15 }];
const TITLES = ["claude-opus-5-5", "claude-sonnet-5-5-20261001", "Offline sync for the field app", "mewla-daemon.service", "Appearance", "Some long project name here"];
const TRAILING = ["button", "meter", "ranked", "state", "value", "longvalue"] as const;

describe("Row with a control after its title", () => {
  for (const size of SIZES) {
    for (const kind of TRAILING) {
      test(`${kind} at ${size.width} points, text ${size.fontScale}`, async () => {
        const rows = TITLES.flatMap((title) => [
          { title, trailing: kind },
          { title, trailing: kind, lead: true, chevron: true, subtitle: "3.5B tokens · 150 sessions" },
          { title, trailing: kind, lead: true, chevron: true, press: true, subtitle: "3.5B tokens · 150 sessions" },
          { title, trailing: kind, lead: true, chevron: true, press: true, hint: true, subtitle: "3.5B tokens · 150 sessions" },
        ]);
        const app = await open(PROBE, { platform: "android", width: size.width, height: 6000, fontScale: size.fontScale, host: { params: { rows } } });
        await app.waitFor("id:row-0");
        const failures: string[] = [];
        for (const [i, row] of rows.entries()) {
          const title = app.layout(`text:${row.title} >> nth=${rows.slice(0, i).filter((r) => r.title === row.title).length}`);
          const type = app.spanStyle(`text:${row.title} >> nth=${rows.slice(0, i).filter((r) => r.title === row.title).length}`);
          if (!title) { failures.push(`${row.title}: no frame`); continue; }
          const longest = Math.max(...row.title.split(/\s+/).map((word) => word.length));
          // At least the longest word at 0.5 of the size per letter (a little under what it measures).
          const need = Math.floor(longest * 0.5 * type.fontSize);
          if (title.width + 0.5 < need) failures.push(`${row.title} (${row.lead ? "lead+chevron" : "plain"}${row.press ? " press" : ""}${row.hint ? " hint" : ""}): ${title.width.toFixed(0)} wide, needs ${need}`);
        }
        expect(failures).toEqual([]);
      }, 30_000);
    }
  }
});
