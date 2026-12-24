import { describe, expect, test } from "bun:test";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { pressables } from "./uiSource";

/**
 * Every phone control is at least 44 pt to the finger (SPEC §10, craft plan 12-06 S16): its own height, or its height
 * plus its `hitSlop` (SPEC §10.3: 44 × 44, so both ways). Read from the source: a pressable whose class gives it a height
 * (`size-N`, `h-N`, `h-[Npx]`) or a width (`size-N`, `w-N`) under 44 with its slop, and no `min-h`/`min-w` of 44.
 */

const UI = join(import.meta.dir, "../ui");

/** Small on purpose, each for a reason. */
const ALLOWED: { where: RegExp; why: string }[] = [
  { where: /^mac\//, why: "Mewla for Mac's window: a pointer's density (RESULT-DESIGN-PAIRS), never a finger" },
  { where: /^shell\/MacRail\.tsx:/, why: "the Mac window's toolbar and rail (28 and 30 wells, 40 count buttons), drawn only there: a pointer's density, never a finger" },
  { where: /^terminal\/MacAttachChips\.tsx:/, why: "the Mac window's attach chips, pointer only" },
  { where: /^tray\/Tray\.tsx:.*tray-running-more/, why: "the Mac tray's 'N more running', drawn only in the Mac window" },
  { where: /^shell\/LeftPane\.tsx:.*pane-handle/, why: "the wide layout's splitter: a pointer's, and a finger drags the whole pane edge" },
  { where: /^chat\/TimelineRows\.tsx:.*(ledger-thought|ledger-step)/, why: "an opened run's dense 30 pt rows stacked edge to edge: a slop would take the next row's tap (a row of its own has 7)" },
];

const STEP = 4;
function height(token: string): number | undefined {
  const px = /^(?:size|h|min-h)-\[(\d+)px\]$/.exec(token);
  if (px) return Number(px[1]);
  const step = /^(?:size|h|min-h)-(\d+(?:\.5)?)$/.exec(token);
  return step ? Number(step[1]) * STEP : undefined;
}

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name);
    if (name === "node_modules" || name.startsWith(".") || name === "testing" || name === "fixture" || name === "whatsnew") return [];
    if (statSync(path).isDirectory()) return sources(path);
    return /\.tsx$/.test(name) && !/\.test\.tsx$/.test(name) ? [path] : [];
  });
}

/** The pressables under 44 pt with their slop: "file:line  height+slop". */
export function smallTargets(file: string, source: string): string[] {
  const out: string[] = [];
  for (const { line, tag } of pressables(source)) {
    const classes = [...tag.matchAll(/class=(?:"([^"]*)"|\{`([^`]*)`\})/g)].map((m) => m[1] ?? m[2]).join(" ");
    const tokens = classes.split(/\s+/).filter((t) => !t.includes(":"));
    const minH = tokens.filter((t) => t.startsWith("min-h-")).map(height).filter((h): h is number => h !== undefined);
    if (minH.some((h) => h >= 44)) continue;
    const heights = tokens.filter((t) => !t.startsWith("w-")).map(height).filter((h): h is number => h !== undefined);
    // Width: a square (`size-N`) or a set width (`w-N`); a control sized by its words and padding is wide enough.
    const widths = tokens.filter((t) => t.startsWith("size-") || t.startsWith("w-")).map((t) => height(t.replace(/^w-/, "size-"))).filter((w): w is number => w !== undefined);
    const minW = tokens.filter((t) => t.startsWith("min-w-")).map((t) => height(t.replace(/^min-w-/, "size-"))).filter((w): w is number => w !== undefined);
    const slopOf = (edges: string[]) => {
      const object = /hitSlop=\{\{([^}]*)\}\}/.exec(tag);
      const numbers = /hitSlop=\{([^{}]*)\}/.exec(tag);
      if (object) return Math.min(...edges.map((edge) => Number(new RegExp(`${edge}: ?(\\d+)`).exec(object[1]!)?.[1] ?? 0)));
      return numbers ? Math.min(...[...numbers[1]!.matchAll(/\d+/g)].map((m) => Number(m[0]))) : 0;
    };
    const short = heights.length > 0 && Math.max(...heights) + 2 * slopOf(["top", "bottom"]) < 44;
    const narrow = widths.length > 0 && !minW.some((w) => w >= 44) && Math.max(...widths) + 2 * slopOf(["left", "right"]) < 44;
    if (short || narrow) out.push(`${file}:${line}  ${short ? "height" : ""}${short && narrow ? "+" : ""}${narrow ? "width" : ""}  ${tag.slice(0, 100)}`);
  }
  return out;
}

describe("touch targets (core/touchTargets.test.ts)", () => {
  test("every phone control is 44 pt to the finger, with its slop", () => {
    const small = sources(UI).flatMap((path) => smallTargets(relative(UI, path), readFileSync(path, "utf8")));
    expect(small.filter((s) => !ALLOWED.some((a) => a.where.test(s)))).toEqual([]);
  });

  test("the reader counts a height, a min height and a slop", () => {
    expect(smallTargets("x.tsx", `<Button onPress={f} class="size-8">x</Button>`)).toHaveLength(1);
    expect(smallTargets("x.tsx", `<Button onPress={f} hitSlop={6} class="size-8">x</Button>`)).toHaveLength(0);
    expect(smallTargets("x.tsx", `<Button onPress={f} hitSlop={{ top: 4, bottom: 4 }} class="h-9">x</Button>`)).toHaveLength(0);
    expect(smallTargets("x.tsx", `<Button onPress={f} hitSlop={{ top: 8, bottom: 8 }} class="size-7">x</Button>`)).toHaveLength(1);
    expect(smallTargets("x.tsx", `<Button onPress={f} hitSlop={8} class="size-7">x</Button>`)).toHaveLength(0);
    expect(smallTargets("x.tsx", `<Button onPress={f} class="h-8 min-h-[44px]">x</Button>`)).toHaveLength(0);
  });
});
