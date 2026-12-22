import { describe, expect, open, test } from "nsh/test";

const PROBE = "./RowProbeApp.tsx";

/**
 * A row's title keeps its longest word whole when a control follows it (owner 12-17 "Appeara / nce", 12-18 "claude-o /
 * pus-5-5"): measured as the engine lays it out, at the owner's phone (363 points) and at large text, never as Chrome would.
 * A word longer than the whole line beside its tile is cut on one line (the tile never leaves the title, owner 12-22).
 */
const SIZES: ReadonlyArray<{ width: number; fontScale: number }> = [{ width: 363, fontScale: 1 }, { width: 363, fontScale: 1.3 }, { width: 320, fontScale: 1.15 }];
const TITLES = ["claude-opus-5-6", "claude-sonnet-5-6-20261001", "Offline sync for the field app", "mewla-daemon.service", "Appearance", "Some long project name here"];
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
          if (title.width + 0.5 >= need) continue;
          // Narrower than the word only with the whole line to itself (all but the padding, the tile and the chevron), on one line.
          const line = app.layout(`id:row-${i}`)!.width - 32 - (row.lead ? 44 : 0) - (row.chevron ? (row.lead ? 32 : 30) : 0);
          const column = app.layout(`id:row-${i}-text`)!.width;
          if (column + 0.5 < line || title.height > type.fontSize * 2) failures.push(`${row.title} (${row.lead ? "lead+chevron" : "plain"}${row.press ? " press" : ""}${row.hint ? " hint" : ""}): ${title.width.toFixed(0)} wide, needs ${need}, line ${line.toFixed(0)}, ${title.height.toFixed(0)} tall`);
        }
        expect(failures).toEqual([]);
      }, 30_000);
    }
  }
});

/**
 * The chevron ends the row on the title's line, at the right, and the title stays beside its tile, whatever comes before
 * the chevron (owner 12-19: a Google account row, "daodaoonline@gmail.com" with an empty state slot, put its chevron on a
 * line of its own at the left). Account rows keep their name on one line (Service.tsx AccountList).
 */
describe("a row's chevron", () => {
  const EMAILS = ["daodaoonline@gmail.com", "someone.with.a.longer.name@studio.example", "sam@example.com"];
  for (const size of SIZES) {
    test(`stays at the right of the title's row at ${size.width} points, text ${size.fontScale}`, async () => {
      const rows = [
        ...EMAILS.flatMap((title) => (["none", "empty", "state", "button"] as const).flatMap((trailing) => [
          { title, trailing, oneLine: true, lead: true, chevron: true, press: true, hint: true },
          { title, trailing, oneLine: true, lead: true, chevron: true, press: true, hint: true, subtitle: "Read and search · Make changes" },
        ])),
        ...TITLES.flatMap((title) => (["none", "empty", "state", "button", "value"] as const).map((trailing) => ({ title, trailing, oneLine: false, lead: true, chevron: true, press: true, hint: true }))),
      ];
      const app = await open(PROBE, { platform: "android", width: size.width, height: 12000, fontScale: size.fontScale, host: { params: { rows } } });
      await app.waitFor("id:row-0");
      const failures: string[] = [];
      for (const [i, row] of rows.entries()) {
        const frame = app.layout(`id:row-${i}`);
        const chevron = app.layout(`id:row-${i}-chevron`);
        const title = app.layout(`text:${row.title} >> nth=${rows.slice(0, i).filter((r) => r.title === row.title).length}`);
        const name = `${row.title} (${row.trailing}${"subtitle" in row ? ", subtitle" : ""})`;
        if (!frame || !chevron || !title) { failures.push(`${name}: no frame`); continue; }
        // At the right: only the row's own side padding (16) after it.
        const right = frame.x + frame.width - (chevron.x + chevron.width);
        if (right > 17) failures.push(`${name}: chevron ${right.toFixed(0)} in from the right`);
        // Beside the title's column: its middle is not below the row's last text or control.
        if (chevron.y + chevron.height / 2 > frame.y + frame.height - 12) failures.push(`${name}: chevron on a line of its own`);
        // Every title stays beside its tile (16 padding, 40 tile), never on a line under it (owner 12-22).
        if (title.x < frame.x + 16 + 40) failures.push(`${name}: title under its tile (x ${(title.x - frame.x).toFixed(0)})`);
      }
      expect(failures).toEqual([]);
    }, 30_000);
  }
});

/**
 * A file name has no spaces, so it is one "word" wider than the row (owner 12-22: in a folder of screenshots every file
 * took three lines, the tile over the name over the size). The tile stays beside the title whatever wraps under it.
 */
describe("a row whose title is one long unbroken name", () => {
  const NAMES = ["preview-team-invite-checkout-after.png", "preview-team-invite-checkout-before-the-second-try.png", "claude-sonnet-5-6-20261001"];
  for (const size of SIZES) {
    for (const kind of ["size", "longvalue", "button"] as const) {
      test(`keeps its tile on the title's line with a ${kind} at ${size.width} points, text ${size.fontScale}`, async () => {
        const rows = NAMES.map((title) => ({ title, trailing: kind, lead: true, press: true }));
        const app = await open(PROBE, { platform: "android", width: size.width, height: 3000, fontScale: size.fontScale, host: { params: { rows } } });
        await app.waitFor("id:row-0");
        const failures: string[] = [];
        for (const [i, row] of rows.entries()) {
          const lead = app.layout(`id:row-${i}-lead`);
          const text = app.layout(`id:row-${i}-text`);
          const title = app.layout(`text:${row.title}`);
          if (!lead || !text || !title) { failures.push(`${row.title}: no frame`); continue; }
          if (title.x < lead.x + lead.width) failures.push(`${row.title}: under its tile (title x ${title.x.toFixed(0)}, tile ends ${(lead.x + lead.width).toFixed(0)})`);
          const middle = lead.y + lead.height / 2;
          if (middle < text.y || middle > text.y + text.height) failures.push(`${row.title}: tile off the title's line`);
          // Too long for the width beside its tile: cut on one line, never broken inside the word.
          if (title.height > app.spanStyle(`text:${row.title}`).fontSize * 2) failures.push(`${row.title}: ${title.height.toFixed(0)} tall`);
        }
        expect(failures).toEqual([]);
      }, 30_000);
    }
  }
});
