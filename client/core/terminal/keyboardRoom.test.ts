import { describe, expect, test } from "bun:test";
import { GROUP_PADDING, terminalGroupPadding, terminalTight } from "./keyboardRoom";

describe("the terminal over the keyboard on a short window", () => {
  test("a phone on its side keeps a prompt and its answer in view (SE 49 pt, 18 Pro 58 pt groups in the audit)", () => {
    for (const room of [49, 58]) {
      expect(terminalTight({ keyboard: 206, room })).toBe(true);
    }
  });

  test("a tall window and a hidden keyboard keep the usual padding", () => {
    expect(terminalTight({ keyboard: 264, room: 285 })).toBe(false); // Duo inner on its side
    expect(terminalTight({ keyboard: 336, room: 398 })).toBe(false); // Duo inner upright
    expect(terminalTight({ keyboard: 0, room: 49 })).toBe(false);
    expect(terminalGroupPadding(false)).toEqual(GROUP_PADDING);
  });

});
