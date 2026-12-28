import { describe, expect, test } from "bun:test";
import { askAt, askBlocks, askOrdinal, isAskLanguage, parseAsk, questionParts, questionTitle, readableAsks, recommendedFirst, type BrainAsk } from "./asks";

const TWO = "Ready.\n\n```mewla-ask work=w-1\nPost the clip to X?\n+ Post it\n- Not yet\n```\n\nAnd:\n\n```mewla-ask\nSign in to the test account\n```\n\n```ts\nconst a = 1;\n```";

describe("what Brain asks in a reply", () => {
  test("a block is its question, its answers and the one Brain picks; without answers it is something to do", () => {
    const blocks = askBlocks(TWO);
    expect(blocks).toHaveLength(2);
    expect(parseAsk(blocks[0]!.info, blocks[0]!.source)).toEqual({ settled: false, answer: "", question: "Post the clip to X?", choices: ["Post it", "Not yet"], recommended: "Post it", todo: false });
    expect(parseAsk(blocks[1]!.info, blocks[1]!.source)).toMatchObject({ question: "Sign in to the test account", choices: [], todo: true });
    expect(parseAsk("mewla-ask a7 settled", "Post it")).toMatchObject({ id: "a7", settled: true, answer: "Post it" });
    // A kind of phone data is the computer's to say (BrainAsk.connect), not the block's.
    expect(parseAsk("mewla-ask connect=sms", "Connect SMS?")).toEqual({ settled: false, answer: "", question: "Connect SMS?", choices: [], todo: true });
  });

  test("a question keeps its lines; its title is what it asks, without the list and the addresses it gives", () => {
    const text = "把下面几个页面转给 Nora\n她只看文案：\n· https://docs.example.com/a\n· https://docs.example.com/b\n然后给 Theo";
    expect(parseAsk("mewla-ask", text)).toMatchObject({ question: text, todo: true });
    expect(questionTitle(text)).toBe("把下面几个页面转给 Nora 她只看文案：");
    expect(questionParts(text).rest).toBe("· https://docs.example.com/a\n· https://docs.example.com/b\n然后给 Theo");
    expect(questionTitle("Read [the plan](https://docs.example.com/plan) and **say yes**?")).toBe("Read the plan and say yes?");
    expect(questionTitle("https://docs.example.com/a")).toBe("https://docs.example.com/a");
  });

  test("Brain's pick is the first answer, the others in Brain's order", () => {
    expect(recommendedFirst(["a", "b", "c"], "b")).toEqual(["b", "a", "c"]);
    expect(recommendedFirst(["a", "b"], "gone")).toEqual(["a", "b"]);
    expect(recommendedFirst(["a", "b"])).toEqual(["a", "b"]);
  });

  test("a block closed with two backticks is whole", () => {
    expect(parseAsk("mewla-ask", "Sign in to the store\n``")).toMatchObject({ question: "Sign in to the store", todo: true });
    expect(parseAsk("mewla-ask a7 settled", "Post it\n``").answer).toBe("Post it");
  });

  test("a block drawn from the reply is found by its text, while it is still being written too", () => {
    expect(askOrdinal(TWO, "Sign in to the test account\n")).toBe(1);
    expect(askOrdinal("```mewla-ask\nPost the clip\n+ Po", "Post the clip")).toBe(0);
    expect(askOrdinal(TWO, "const a = 1;")).toBe(-1);
    expect(isAskLanguage("mewla-ask a7 settled")).toBe(true);
    expect(isAskLanguage("mewla-asks")).toBe(false);
  });

  test("a fence inside another fence is that fence's text", () => {
    expect(askBlocks("````md\n```mewla-ask\nPost?\n```\n````")).toEqual([]);
  });

  test("a block is the ask the computer keeps for its place; asked again, only the newest place is live", () => {
    const ask: BrainAsk = { id: "a1", question: "Post?", places: [{ message_id: "m1", block: 0 }, { message_id: "m4", block: 1 }], settles: [{ message_id: "m5", block: 0 }], asked_at: "", state: "open" };
    expect(askAt([ask], "m1", 0)).toEqual({ ask, newest: false });
    expect(askAt([ask], "m4", 1)).toEqual({ ask, newest: true });
    expect(askAt([ask], "m5", 0)).toEqual({ ask, newest: false });
    expect(askAt([ask], "m4", 0)).toBeNull();
  });

  test("a copy reads as words", () => {
    expect(readableAsks("Ready.\n\n```mewla-ask\nPost it?\n+ Post it\n- Not yet\n```")).toBe("Ready.\n\nPost it?\n- Post it\n- Not yet");
    expect(readableAsks("```mewla-ask a1 settled\nPost it\n```\nPosting.")).toBe("✓ Post it\nPosting.");
  });
});
