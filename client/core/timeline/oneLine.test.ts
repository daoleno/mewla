import { describe, expect, test } from "bun:test";
import { oneLine } from "./oneLine";

describe("a one-line place shows one sentence (craft V03)", () => {
  test("the first of several, without its full stop", () => {
    expect(oneLine("11 files moved to tokens. Review passed yesterday.")).toBe("11 files moved to tokens");
    expect(oneLine("Rewriting the quickstart.")).toBe("Rewriting the quickstart");
  });
  test("a question, an exclamation and an abbreviation do not end the first sentence", () => {
    expect(oneLine("14-day or 7-day trial? The copy says both.")).toBe("14-day or 7-day trial? The copy says both");
    expect(oneLine("Use tokens, e.g. ink. Then review.")).toBe("Use tokens, e.g. ink. Then review");
    expect(oneLine("Shipped v0.4. Next week more.")).toBe("Shipped v0.4. Next week more");
    expect(oneLine("Wait...")).toBe("Wait...");
    expect(oneLine("  two\n lines  ")).toBe("two lines");
  });
});
