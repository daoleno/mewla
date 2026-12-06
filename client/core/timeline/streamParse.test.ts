import { describe, expect, test } from "bun:test";
import { createStreamParser, settledEnd } from "./streamParse";

// A stand-in parser: one block per paragraph, so a split shows as the same blocks a whole parse gives.
const paragraphs = (text: string) => ({ blocks: text.split(/\n\s*\n/).map((p) => p.trim()).filter(Boolean) });

describe("a streaming reply parsed a piece at a time (craft S08)", () => {
  test("the settled part ends before the last block that starts on its own", () => {
    expect(settledEnd("One.\n\nTwo\nis still")).toBe(6);
    expect(settledEnd("One.\n\nTwo.\n\nThree\n")).toBe(12);
    expect(settledEnd("Only one paragraph so far")).toBe(0);
  });

  test("never inside a code fence, a list, a quote, a table or an indented block", () => {
    expect(settledEnd("Intro.\n\n```\na\n\nb\n")).toBe(8);
    expect(settledEnd("- one\n\n- two\n")).toBe(0);
    expect(settledEnd("1. one\n\n2. two\n")).toBe(0);
    expect(settledEnd("> a\n\n> b\n")).toBe(0);
    expect(settledEnd("| a |\n\n| b |\n")).toBe(0);
    expect(settledEnd("- item\n\n    more of it\n")).toBe(0);
  });

  test("a line still growing is not a block yet", () => {
    expect(settledEnd("One.\n\nTw")).toBe(0);
    expect(settledEnd("One.\n\nTwo\n")).toBe(6);
  });

  test("the blocks equal a whole parse, frame by frame, and the settled part is parsed once", () => {
    const text = "First paragraph here.\n\nSecond one, a bit longer.\n\n```\ncode\n\nmore code\n```\n\nThird.\n\n".repeat(12) + "Fourth and last.";
    let calls = 0;
    const counted = (t: string) => { calls += t.length; return paragraphs(t); };
    const parse = createStreamParser(counted);
    for (let n = 1; n <= text.length; n++) expect(parse(text.slice(0, n)).blocks).toEqual(paragraphs(text.slice(0, n)).blocks);
    // Parsed whole every frame, the work would be the sum of every prefix; split, it stays near the tail's.
    const whole = (text.length * (text.length + 1)) / 2;
    expect(calls).toBeLessThan(whole / 4);
  });

  test("a body that does not extend the last starts over", () => {
    const parse = createStreamParser(paragraphs);
    parse("Alpha.\n\nBeta");
    expect(parse("Other.\n\nText").blocks).toEqual(["Other.", "Text"]);
  });
});
