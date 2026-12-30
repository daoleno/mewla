import { describe, expect, test } from "bun:test";
import type { MarkBlock } from "../history/mark";
import { headingRoom, HOLD_BLOCK, holdBlocks } from "./holdBlocks";

const words = (text: string): MarkBlock => ({ type: "paragraph", content: [{ type: "text", text }] });
const around = (block: MarkBlock) => ({ type: "custom", name: HOLD_BLOCK, children: [block] });

describe("a held piece's document cut into blocks", () => {
  test("each line of a list and of a quote is one, the list and the quote as they were", () => {
    const list: MarkBlock = { type: "list", ordered: true, items: [{ children: [words("one")] }, { children: [words("two"), { type: "list", items: [{ children: [words("inner")] }] }] }] };
    const quote: MarkBlock = { type: "blockquote", children: [words("said")] };
    expect(holdBlocks({ blocks: [list, quote] }).blocks).toEqual([
      { type: "list", ordered: true, items: [{ children: [around(words("one"))] }, { children: [around(words("two")), { type: "list", items: [{ children: [around(words("inner"))] }] }] }] },
      { type: "blockquote", children: [around(words("said"))] },
    ]);
  });

  test("code and a table are one each; pictures alone and a rule hold no words", () => {
    const code: MarkBlock = { type: "codeBlock", code: "make" };
    const table: MarkBlock = { type: "table", head: [], rows: [] };
    const picture: MarkBlock = { type: "paragraph", content: [{ type: "image", src: "a.png" }] };
    const rule: MarkBlock = { type: "rule" };
    expect(holdBlocks({ blocks: [code, table, picture, rule] }).blocks).toEqual([around(code), around(table), picture, rule]);
  });

  test("a heading keeps the room above it that it had among the others", () => {
    const heading: MarkBlock = { type: "heading", level: 2, content: [{ type: "text", text: "Next" }] };
    expect(holdBlocks({ blocks: [heading] }).blocks).toEqual([around(heading)]);
    expect(holdBlocks({ blocks: [words("before"), heading] }).blocks[1]).toEqual({ ...around(heading), attributes: { room: String(headingRoom(2, words("before"))) } });
    expect(headingRoom(2, words("before"))).toBeCloseTo(20.75);
    expect(headingRoom(3, heading)).toBe(0);
  });
});
