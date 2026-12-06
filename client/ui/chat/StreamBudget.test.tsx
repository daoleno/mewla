import { describe, expect, open, test } from "nsh/test";

// A streaming reply is parsed every frame while it types out (Timeline's `marked`). Parsed whole, a frame cost more
// the longer the reply grew; with its settled blocks kept (core/timeline/streamParse.ts), a frame parses only the
// block still arriving. The craft gate's budget (plan 12-06 §6.3): a frame's parse stays within 4 ms on average, in
// NSH's own engine, for a 12 KB reply typed out 8 characters a frame (testing/StreamBudgetApp.tsx).

const numbers = (text: string) => text.split(" ").slice(1).map(Number);

describe("a streaming reply's parse per frame", () => {
  test("stays within 4 ms on average for a 12 KB reply, and ends with the whole parse's blocks", async () => {
    const app = await open("../testing/StreamBudgetApp.tsx");
    await app.waitFor("id:split", { timeout: 120_000 });
    const texts = app.texts();
    const [length] = numbers(texts.find((t) => t.startsWith("length "))!);
    const [split, splitBlocks] = numbers(texts.find((t) => t.startsWith("split "))!);
    const [whole, wholeBlocks] = numbers(texts.find((t) => t.startsWith("whole "))!);
    console.log(`stream parse: split ${split} ms/frame, whole ${whole} ms/frame, ${length} chars`);
    expect(length).toBeGreaterThan(11_000);
    // Against the whole parse on the same engine in the same run (about a third of it here): what the kept blocks
    // save, whatever the machine's load. The 4 ms is the craft budget's ceiling, about twelve times what it costs.
    expect(split).toBeLessThan(whole);
    expect(split).toBeLessThan(4);
    expect(splitBlocks).toBe(wholeBlocks);
    // Every frame draws what a whole parse would.
    expect(texts).toContain("differ 0");
  });
});
