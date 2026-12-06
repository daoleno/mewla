import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { pressables } from "./uiSource";

/**
 * The component state matrix (craft plan 12-06 §6.2): every pressable the kit and the tray draw has the press at
 * touch-down with its release fade (`style={PRESS} activeStyle={PRESSED}`, ui/kit/press.ts), a hover well for a
 * pointer (`hover:`), a focus ring for a keyboard (`focus-visible:`) and a disabled look where it can be disabled
 * (`disabled:`). Pages build from these, so a page inherits the states instead of writing its own.
 *
 * Read from the source: each `<Button …>` and each `<View … onPress=…>` opening tag, braces balanced.
 */

const UI = join(import.meta.dir, "../ui");
const FILES = ["kit/kit.tsx", "kit/Menu.tsx", "kit/ChoiceRow.tsx", "kit/Segmented.tsx", "kit/wait.tsx", "tray/Tray.tsx", "tray/StateControl.tsx", "chat/RequestCard.tsx"];

/** Pressables that are not controls, each for a reason. */
const EXEMPT: { id: string; why: string }[] = [
  { id: 'testID="tray-scrim"', why: "the tray's backdrop: a tap outside closes it; it fades with the tray, and Back or Escape is the keyboard's way" },
];

/** What a pressable lacks of the matrix. */
function lacks(tag: string): string[] {
  const out: string[] = [];
  if (EXEMPT.some((e) => tag.includes(e.id))) return out;
  if (!/activeStyle=\{PRESSED\}|activeStyle=\{\s*PRESSED\s*\}/.test(tag)) out.push("press");
  if (!/\bhover:/.test(tag)) out.push("hover");
  if (!/\bfocus-visible:/.test(tag)) out.push("focus");
  if (/\bdisabled=/.test(tag) && !/\bdisabled:/.test(tag)) out.push("disabled");
  return out;
}

describe("the component state matrix (core/stateMatrix.test.ts)", () => {
  for (const file of FILES) {
    test(`${file}: every pressable has press, hover, focus and disabled`, () => {
      const source = readFileSync(join(UI, file), "utf8");
      const missing = pressables(source).map(({ line, tag }) => ({ at: `${file}:${line}`, lacks: lacks(tag) })).filter((p) => p.lacks.length);
      expect(missing).toEqual([]);
    });
  }

  test("the reader finds a tag's end past arrow functions and nested braces", () => {
    const tags = pressables(`<Button onPress={() => go({ a: 1 })} class="hover:bg-accent">x</Button><View class="a" /><View onPress={f}>y</View>`);
    expect(tags.map((t) => t.tag)).toEqual([`<Button onPress={() => go({ a: 1 })} class="hover:bg-accent">`, `<View onPress={f}>`]);
  });
});
