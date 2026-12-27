import { describe, expect, test } from "bun:test";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";

/**
 * The pages draw with the tokens, never with numbers of their own (craft plan 12-06, root cause ①: the SPEC and the
 * tokens existed, nothing held the pages to them, and 21 type sizes, 19 radii and hard-coded motion followed).
 *
 * - Type: `text-display|title|body|message|sub|caption|code|term` (SPEC §10.2) and `stat`, `micro`, `mac-*` (nsh.json
 *   `tailwind.fontSize`). Never `text-[13px]`, `text-sm`, `leading-[…]` or a `fontSize:` number.
 * - Radius: `rounded-(--radius-control|group|bubble|sheet|menu)`, `rounded-full`, or Tailwind's named steps for small
 *   marks (sm 4, md 6, lg 8, xl 12, 2xl 16, 3xl 24, measured in NSH). Never `rounded-[9px]`.
 * - Motion: `motion.*`, `moves.*`, `curve()`, `PRESS`, `animateLayout()` (core/motion/tokens.ts). Never a literal
 *   `duration:` or `delay:` in milliseconds.
 * - Colour: theme classes or `color(name)` (ui/kit/colors.ts). Never a hex or `rgba(` in a page.
 *
 * Lines are read as written; a comment line is skipped. `client/scripts/ui-tokens.sh` prints the same measures.
 */

const UI = join(import.meta.dir, "../ui");

type Rule = "type" | "radius" | "motion" | "colour";

const RULES: Record<Rule, RegExp> = {
  type: /\btext-\[[0-9.]+(px)?\]|\btext-(xs|sm|base|lg|xl|[2-9]xl)\b|\bleading-\[[0-9.]+(px)?\]|\bfontSize: ?[0-9]/,
  radius: /\brounded(-[trbl]{1,2})?-\[[0-9.]+(px)?\]/,
  motion: /\b(duration|delay|transitionDuration|transitionDelay|animationDuration|animationDelay): ?[0-9]/,
  colour: /#[0-9A-Fa-f]{6}([0-9A-Fa-f]{2})?\b|#[0-9A-Fa-f]{3}\b|\brgba?\(/,
};

/** Files that keep numbers of their own for good, each for a reason. */
const ALLOWED: { file: string; rules: Rule[]; why: string }[] = [
  { file: "icons/AgentIcon.tsx", rules: ["colour"], why: "the agents' own brand colours (SPEC §10.4: a mark keeps its colours)" },
  { file: "more/extensions/AgentMailMark.tsx", rules: ["motion"], why: "the mark's mail choreography (ears, rise), art timed frame by frame, not UI motion" },
  { file: "terminal/TerminalPane.tsx", rules: ["colour"], why: "the terminal's own palette (its well is black in both themes)" },
  { file: "screens/OnboardingScanner.tsx", rules: ["colour"], why: "the camera's finder over live video, white on any picture" },
  { file: "screenfloat/ScreenFloat.tsx", rules: ["colour"], why: "the floating screen's frame over another app's pixels" },
  { file: "more/friends/parts.tsx", rules: ["colour"], why: "media overlays on a picture or video, readable on any image" },
  { file: "chat/comic/Paper.tsx", rules: ["colour", "motion"], why: "a comic's paper and the crayon drawing on it: art, the same in both themes, timed as a drawing" },
  { file: "season/Christmas.tsx", rules: ["colour"], why: "snow, drawn: its shades and the cats' ink (art, not a page), gone with the season" },
  { file: "whatsnew/scenes.tsx", rules: ["type", "radius"], why: "What's New pictures: the app drawn in miniature, at its own scale (art, not a page)" },
];

/**
 * Not clean yet: the craft waves move these onto the tokens and take them off this list. A file on it that is clean
 * fails too, so the list only shrinks. Empty, every rule is an error everywhere.
 */
const NOT_YET: Partial<Record<Rule, string[]>> = {};

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name);
    if (name === "node_modules" || name.startsWith(".")) return [];
    if (statSync(path).isDirectory()) return name === "testing" || name === "fixture" ? [] : sources(path);
    return /\.tsx$/.test(name) && !/\.test\.tsx$/.test(name) ? [path] : [];
  });
}

/** Each rule's offending lines, by file: "file:line  text". */
function offences(): Record<Rule, Map<string, string[]>> {
  const found = { type: new Map(), radius: new Map(), motion: new Map(), colour: new Map() } as Record<Rule, Map<string, string[]>>;
  for (const path of sources(UI)) {
    const file = relative(UI, path);
    readFileSync(path, "utf8").split("\n").forEach((line, index) => {
      const code = line.trim();
      if (code.startsWith("//") || code.startsWith("*") || code.startsWith("/*")) return;
      for (const rule of Object.keys(RULES) as Rule[]) {
        if (!RULES[rule].test(line)) continue;
        const list = found[rule].get(file) ?? [];
        list.push(`${file}:${index + 1}  ${code.slice(0, 140)}`);
        found[rule].set(file, list);
      }
    });
  }
  return found;
}

describe("the pages draw with the tokens (core/uiTokens.test.ts)", () => {
  const found = offences();
  for (const rule of Object.keys(RULES) as Rule[]) {
    test(`${rule}: no numbers of a page's own`, () => {
      const allowed = new Set(ALLOWED.filter((a) => a.rules.includes(rule)).map((a) => a.file));
      const pending = new Set(NOT_YET[rule] ?? []);
      const unexpected = [...found[rule].entries()].filter(([file]) => !allowed.has(file) && !pending.has(file)).flatMap(([, lines]) => lines);
      expect(unexpected).toEqual([]);
      // The list only shrinks: a file moved onto the tokens leaves it.
      expect([...pending].filter((file) => !found[rule].has(file))).toEqual([]);
    });
  }

  test("every allowed file still needs it and says why", () => {
    for (const a of ALLOWED) {
      expect(a.why.length).toBeGreaterThan(10);
      for (const rule of a.rules) expect(`${a.file} ${rule}: ${found[rule].has(a.file)}`).toBe(`${a.file} ${rule}: true`);
    }
  });
});
