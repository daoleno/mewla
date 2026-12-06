import { describe, expect, open, test } from "nsh/test";

const HARNESS = "./testing/OneLineHarness.tsx";

describe("one line cut at a word (NSH's cut lands after a space or a hyphen)", () => {
  test("a line that fits is whole; a cut one ends with a word and …, never a space or a dash before it", async () => {
    const app = await open(HARNESS);
    await app.waitFor("id:words");
    await app.wait(300);
    expect(app.texts()).toContain("Flaky checkout");
    // The headless layout reports a wrapped text as one line (onTextLayout): nothing is cut there. The cut itself needs
    // a text engine: `nsh test --target web --browser <chrome> kit/OneLine.test.tsx`.
    await app.waitUntil(() => !app.shows("text:0 lines"));
    if (app.shows("text:1 lines")) {
      expect(app.texts()).toContain("Cache layer for the catalogue service");
      return;
    }
    await app.waitUntil(() => app.texts().filter((t) => t.endsWith("…")).length === 2);
    const cut = app.texts().filter((t) => t.endsWith("…"));
    for (const line of cut) {
      expect(line).not.toMatch(/[\s\-–—,.]…$/u);
      expect(app.layout(`text:${line}`)!.width).toBeLessThanOrEqual(220);
    }
    expect(cut[0]!.startsWith("Cache layer")).toBe(true);
    // Read out whole.
    expect(app.shows("label:Cache layer for the catalogue service")).toBe(true);
  });
});
