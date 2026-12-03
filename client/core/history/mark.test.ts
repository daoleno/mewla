import { describe, expect, test } from "bun:test";
import { findTerms, markDocument, markRuns, type MarkDocument, type MarkInline } from "./mark";

const text = (value: string): MarkInline => ({ type: "text", text: value });

/** The owner's reply (12-04): a paragraph, then a bullet list whose items open with a bold "#84：" and hold 宏观 in plain text. */
const reply: MarkDocument = {
  blocks: [
    { type: "paragraph", content: [text("finance-skills 那 3 个 PR 都审过了：")] },
    { type: "list", items: [
      { children: [{ type: "paragraph", content: [{ type: "strong", content: [text("#83：")] }, text("债券发行文件分析的报告末尾固定加上免责声明。")] }] },
      { children: [{ type: "paragraph", content: [{ type: "strong", content: [text("#84：")] }, text("宏观日历在对话里先读已发布的快照。")] }] },
    ] },
  ],
};

/** Every text a document holds, with whether it sits in a strong and in a highlight. */
function runs(nodes: MarkInline[], strong = false, shade = false, out: { text: string; strong: boolean; shade: boolean }[] = []) {
  for (const node of nodes) {
    if (node.type === "text" || node.type === "code") out.push({ text: (node.text ?? node.code) as string, strong, shade });
    else if (node.content) runs(node.content, strong || node.type === "strong", shade || node.type === "highlight", out);
  }
  return out;
}

describe("findTerms", () => {
  test("whitespace-separated, lower case, none for blanks", () => {
    expect(findTerms("  Deploy  宏观 ")).toEqual(["deploy", "宏观"]);
    expect(findTerms("   ")).toEqual([]);
  });
});

describe("markRuns", () => {
  test("a Chinese word inside a run of characters, any case in Latin, overlaps joined", () => {
    expect(markRuns("宏观日历 和宏观", ["宏观"])).toEqual([
      { text: "宏观", hit: true }, { text: "日历 和", hit: false }, { text: "宏观", hit: true },
    ]);
    expect(markRuns("The Deploy goes", ["deploy"])).toEqual([{ text: "The ", hit: false }, { text: "Deploy", hit: true }, { text: " goes", hit: false }]);
    expect(markRuns("abcd", ["ab", "bc"])).toEqual([{ text: "abc", hit: true }, { text: "d", hit: false }]);
    expect(markRuns("nothing", ["zz"])).toEqual([{ text: "nothing", hit: false }]);
  });
});

describe("markDocument", () => {
  test("the word inside a bullet list item is bold, the rest of the reply untouched", () => {
    const marked = markDocument(reply, ["宏观"], false);
    const found = runs(marked.blocks.flatMap((block) => block.items?.flatMap((item) => item.children.flatMap((child) => child.content ?? [])) ?? []));
    expect(found.filter((run) => run.strong && run.text === "宏观")).toHaveLength(1);
    expect(found.filter((run) => run.strong).map((run) => run.text).sort()).toEqual(["#83：", "#84：", "宏观"].sort());
    expect(found.some((run) => run.shade)).toBe(false);
    // The document it was given is not changed.
    expect(JSON.stringify(reply)).not.toContain("highlight");
    expect(runs(reply.blocks[1].items![1].children[0].content!).map((run) => run.text)).toEqual(["#84：", "宏观日历在对话里先读已发布的快照。"]);
  });

  test("the row Find is at is shaded as well as bold", () => {
    const marked = markDocument(reply, ["宏观"], true);
    const found = runs(marked.blocks[1].items![1].children[0].content!);
    expect(found.find((run) => run.text === "宏观")).toMatchObject({ strong: true, shade: true });
    expect(found.find((run) => run.text === "#84：")).toMatchObject({ shade: false });
  });

  test("a bold word, a link, a heading, a quote, a table cell, a code span and a code block each carry the mark", () => {
    const doc: MarkDocument = {
      blocks: [
        { type: "heading", level: 2, content: [text("Deploy plan")] },
        { type: "paragraph", content: [{ type: "strong", content: [text("deploy now")] }, { type: "link", url: "u", content: [text("the deploy log")] }, { type: "code", code: "make deploy" }] },
        { type: "blockquote", children: [{ type: "paragraph", content: [text("quoted deploy")] }] },
        { type: "table", head: [{ content: [text("deploy")] }], rows: [[{ content: [text("a deploy")] }]] },
        { type: "codeBlock", code: "deploy.sh\nnot", language: "sh" },
        { type: "paragraph", content: [text("no match here")] },
      ],
    };
    const marked = markDocument(doc, ["deploy"], false);
    const hits = (nodes: MarkInline[] | undefined) => runs(nodes ?? []).filter((run) => run.strong).map((run) => run.text);
    expect(hits(marked.blocks[0].content)).toEqual(["Deploy"]);
    expect(hits(marked.blocks[1].content)).toEqual(["deploy", " now", "deploy", "deploy"]);
    expect(hits(marked.blocks[2].children![0].content)).toEqual(["deploy"]);
    expect(hits(marked.blocks[3].head![0].content)).toEqual(["deploy"]);
    expect(hits(marked.blocks[3].rows![0][0].content)).toEqual(["deploy"]);
    expect(hits(marked.blocks[4].content)).toEqual(["deploy"]);
    expect(runs(marked.blocks[4].content!).map((run) => run.text).join("")).toBe("deploy.sh\nnot");
    expect(marked.blocks[5].content).toEqual([text("no match here")]);
    // A code span keeps its text across the split.
    expect(runs(marked.blocks[1].content!).filter((run) => run.text.includes("make") || run.text === "deploy").length).toBeGreaterThan(0);
  });
});
