import { describe, expect, test } from "bun:test";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { pressables } from "./uiSource";

/**
 * Every phone control is at least 44 pt to the finger (SPEC §10, craft plan 12-06 S16): its own height, or its height
 * plus its `hitSlop` above and below. Read from the source: a pressable whose class gives it a height (`size-N`, `h-N`,
 * `h-[Npx]`) under 44 and no `min-h` of 44 or more.
 */

const UI = join(import.meta.dir, "../ui");

/** Small on purpose, each for a reason. */
const ALLOWED: { where: RegExp; why: string }[] = [
  { where: /^mac\//, why: "Mewla for Mac's window: a pointer's density (RESULT-DESIGN-PAIRS), never a finger" },
  { where: /^terminal\/MacAttachChips\.tsx:/, why: "the Mac window's attach chips, pointer only" },
  { where: /^tray\/Tray\.tsx:.*tray-running-more/, why: "the Mac tray's 'N more running', drawn only in the Mac window" },
  { where: /^chat\/TimelineRows\.tsx:.*ledger-thought/, why: "a ledger's dense 36 pt rows stacked edge to edge: a slop would take the next row's tap" },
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
    const heights = tokens.map(height).filter((h): h is number => h !== undefined);
    if (!heights.length) continue;
    const h = Math.max(...heights);
    const slopEdges = /hitSlop=\{\{([^}]*)\}\}/.exec(tag);
    const slopNumbers = /hitSlop=\{([^{}]*)\}/.exec(tag);
    const slop = slopEdges
      ? Math.min(...["top", "bottom"].map((edge) => Number(new RegExp(`${edge}: ?(\\d+)`).exec(slopEdges[1]!)?.[1] ?? 0)))
      : slopNumbers ? Math.min(...[...slopNumbers[1]!.matchAll(/\d+/g)].map((m) => Number(m[0]))) : 0;
    if (h + 2 * slop < 44) out.push(`${file}:${line}  ${h}+${slop}+${slop}  ${tag.slice(0, 100)}`);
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
    expect(smallTargets("x.tsx", `<Button onPress={f} class="h-8 min-h-[44px]">x</Button>`)).toHaveLength(0);
  });
});
