import { describe, expect, test } from "bun:test";
import { wordCut } from "./wordCut";

const line = (text: string, width: number) => ({ text, width });

describe("one line cut at a word", () => {
  test("a text on one line is drawn whole", () => {
    expect(wordCut([line("Rate-limit window fix", 180)], 220, 15)).toBeNull();
  });

  test("never a space before the ellipsis: the first line's words, then …", () => {
    expect(wordCut([line("Cache layer for the ", 150), line("catalogue", 80)], 220, 15)).toBe("Cache layer for the…");
  });

  test("a first line that filled the row gives up its last word for the …", () => {
    expect(wordCut([line("Cache layer for the ", 214), line("catalogue", 80)], 220, 15)).toBe("Cache layer for…");
  });

  test("never after a hyphen or a stop: the cut keeps whole words", () => {
    expect(wordCut([line("14-day or 7-", 120), line("day trial?", 80)], 220, 15)).toBe("14-day or…");
    // The hyphen's fragment gone is room enough: no second word goes.
    expect(wordCut([line("Run git push origin fix/rate-", 216), line("limit-window", 80)], 220, 15)).toBe("Run git push origin…");
    expect(wordCut([line("Ships tonight. ", 120), line("Then the docs", 80)], 220, 15)).toBe("Ships tonight…");
  });

  test("Chinese and Japanese cut after a character: what fits stays, not only the latin word before it", () => {
    expect(wordCut([line("Mewla 每周报告核对", 214), line("清单", 34)], 220, 15)).toBe("Mewla 每周报告…");
    expect(wordCut([line("Atlas 每周报告", 150), line("weekly-digest", 90)], 220, 15)).toBe("Atlas 每周报告…");
    // What follows a latin word goes with its space.
    expect(wordCut([line("每周报告 PDF ", 214), line("清单", 34)], 220, 15)).toBe("每周报告…");
  });

  test("one word broken inside (a path) keeps the native cut", () => {
    expect(wordCut([line("/home/me/work/a-very-long-", 210), line("path", 30)], 220, 15)).toBeNull();
    // One hyphenated word with room: its first part, never "landing-…".
    expect(wordCut([line("landing-", 60), line("site", 30)], 80, 15)).toBe("landing…");
    expect(wordCut([line("0123456789abcdef", 210), line("0123", 30)], 220, 15)).toBeNull();
  });
});
