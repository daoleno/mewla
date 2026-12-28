import { describe, expect, test } from "bun:test";
import { askPieceOf, pieceBody, pieceOf, pieceWords, replyPieces } from "./pieces";

const work = (id: string, title: string) => `[${title}](mewla://brain/work/${id})`;

describe("a reply cut into the pieces one can hold", () => {
  test("each Work's part is one piece, its header with all its words; what comes before is its own", () => {
    const body = `Both are one word from done.\n\n${work("w-a", "Pricing")}\n\n14 or 7 days?\n\n- a\n- b\n\n${work("w-b", "Checkout")}\n\nFixed. Ship tonight?`;
    const pieces = replyPieces(body);
    expect(pieces.map((p) => p.work?.id)).toEqual([undefined, "w-a", "w-b"]);
    expect(pieces[1]!.source).toBe(`${work("w-a", "Pricing")}\n\n14 or 7 days?\n\n- a\n- b`);
    expect(pieces[2]!.work).toEqual({ id: "w-b", title: "Checkout" });
  });

  test("a Work named inside a sentence is no part of its own", () => {
    expect(replyPieces(`See ${work("w-a", "Pricing")} for that.`)).toHaveLength(1);
    expect(replyPieces(`${work("w-a", "Pricing")} is waiting.`)[0]!.work).toBeUndefined();
  });

  test("a paragraph keeps the list, table, quote or code under it; the next paragraph is another piece", () => {
    const body = "Three steps:\n\n1. one\n\n   more of one\n\n2. two\n\nThen this.\n\n```js\nconst a = 1;\n\nb\n```\n\n> said\n\nLast.";
    expect(replyPieces(body).map((p) => p.source)).toEqual([
      "Three steps:\n\n1. one\n\n   more of one\n\n2. two",
      "Then this.\n\n```js\nconst a = 1;\n\nb\n```\n\n> said",
      "Last.",
    ]);
  });

  test("a heading takes the first paragraph under it", () => {
    expect(replyPieces("## Costs\n\nDown 12 %.\n\nStorage is up.").map((p) => p.source)).toEqual(["## Costs\n\nDown 12 %.", "Storage is up."]);
  });

  test("put together again the pieces are the reply, whatever it holds", () => {
    const bodies = ["", "One.", "a\nb\n\nc", "~~~\n\nx\n\n~~~\n\ny", "$$\nx\n\ny\n$$\n\nz", "| a |\n|---|\n| 1 |\n\nafter", "- a\n\n- b\n\nc\n\n    code\n\nd", "\n\nlate\n\n\n\nstart\n"];
    for (const body of bodies) {
      expect(replyPieces(body).map((p) => p.source).join("\n\n").replace(/\n{3,}/g, "\n\n").trim()).toBe(body.replace(/\n{3,}/g, "\n\n").trim());
    }
  });

  test("a fence that never closes and links defined elsewhere leave the reply whole", () => {
    expect(replyPieces("a\n\n```\nb\n\nc")).toHaveLength(1);
    expect(replyPieces("See [x][1].\n\nAnd more.\n\n[1]: https://example.com")).toHaveLength(1);
  });
});

describe("the words that say which piece was meant", () => {
  test("plain words, one line, short; a Work's part leaves its title out", () => {
    expect(pieceWords(`${work("w-a", "Pricing")}\n\n**14** or [7 days](https://x.y)?\n\n- \`a\``)).toBe("14 or 7 days? a");
    expect(pieceWords("字".repeat(400)).length).toBeLessThanOrEqual(160);
  });

  test("the piece is found again by its words, and by its Work first", () => {
    const body = `Same.\n\n${work("w-a", "A")}\n\nReady?\n\n${work("w-b", "B")}\n\nReady?`;
    const pieces = replyPieces(body);
    expect(pieceOf(pieces, { work: "w-b", words: "Ready?" })).toBe(2);
    expect(pieceOf(pieces, { words: "Same." })).toBe(0);
    expect(pieceOf(pieces, { words: "gone" })).toBe(-1);
    // A few of its words, picked with the system's handles.
    expect(pieceOf(replyPieces("One.\n\nThe invoice is due on Friday."), { words: "due on Friday" })).toBe(1);
  });
});

test("what the computer reads of a piece: its words as written, its asks readable, the Work's title left out, a question at its end kept", () => {
  expect(pieceBody("[Checkout](mewla://brain/work/w-check)\n\nThe `fix` is written.\n\n```mewla-ask\nPost the clip?\n+ Post\n- No\n```")).toMatch(/^The `fix` is written\.\n\nPost the clip\?\n- Post\n- No/);
  expect(pieceBody("**[Checkout](mewla://brain/work/w-check)**: done.")).toBe("done.");
  const long = pieceBody(`${"Word ".repeat(4_000)}\n\nShall I?`);
  expect([long.length, long.endsWith("Shall I?")]).toEqual([8_000, true]);
});

test("an answer's quote finds the piece that asks its question, cut short or without its list", () => {
  const body = "Two things.\n\n```mewla-ask\nWhich copy should stay?\n· the newest\n+ Newest\n- Both\n```\n\n```mewla-ask\nPost the **clip** to [X](https://x.com) tonight, or hold it until Friday?\n+ Post\n- Hold\n```";
  const pieces = replyPieces(body);
  const asking = (words: string) => pieces[askPieceOf(pieces, words)]?.source ?? "";
  expect(asking("Which copy should stay? · the newest")).toContain("Which copy");
  expect(asking("Post the clip to X tonight, or hold it…")).toContain("tonight");
  expect(askPieceOf(pieces, "Something never asked?")).toBe(-1);
});
