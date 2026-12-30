import { describe, expect, test } from "bun:test";
import type { AgentDisplay } from "./screen";
import { cardScreen, parseKept, parseStill, saysChinese, screenActs, stepWords, workSpans } from "./still";

const display = (over: Partial<AgentDisplay> = {}): AgentDisplay => ({ id: "mh-1", width: 1280, height: 800, apps: 0, browser: 1, idle_s: 0, work: "w1", ...over });

describe("what the agent does, in words", () => {
  test("in the language its task is written in", () => {
    const step = { do: "click", what: "Sign in" };
    expect(stepWords(step, "Read the glibc story")).toBe("Pressing “Sign in”");
    expect(stepWords(step, "读 glibc 那篇文章")).toBe("点「Sign in」");
    expect(stepWords({ do: "read" }, "Two facts", "en.wikipedia.org")).toBe("Reading en.wikipedia.org");
    expect(stepWords({ do: "something new" }, "x")).toBe("Working on the page");
    expect(stepWords(undefined, "x")).toBe("");
  });
  test("Japanese is not taken for Chinese", () => {
    expect(saysChinese("領収書を探す")).toBe(false);
    expect(saysChinese("查退款进度")).toBe(true);
    expect(saysChinese("Refund")).toBe(false);
  });
  test("an agent acts during a call and a moment after it", () => {
    expect(screenActs(display({ idle_s: 10 }), true)).toBe(true);
    expect(screenActs(display({ idle_s: 300 }), true)).toBe(false);
    expect(screenActs(display(), false)).toBe(false);
    expect(screenActs(display({ handoff: true }), true)).toBe(false);
    expect(screenActs(undefined, true)).toBe(false);
  });
});

describe("a picture from the computer", () => {
  test("is read, and anything else is none", () => {
    const body = JSON.stringify({ seq: 7, at: 5, width: 720, height: 450, webp: "AAAA", edge: "#f6f6ef" });
    expect(parseStill(body)).toEqual({ seq: 7, at: 5, width: 720, height: 450, src: "data:image/webp;base64,AAAA", edge: "#f6f6ef" });
    expect(parseStill("<html>")).toBeNull();
    expect(parseStill(JSON.stringify({ width: 1, height: 1 }))).toBeNull();
    expect(parseStill(JSON.stringify({ width: 1, height: 1, webp: "A", edge: "red;" }))?.edge).toBeUndefined();
    expect(parseKept([{ id: "a", first: 1, last: 2 }, { id: 3 }, null])).toEqual([{ id: "a", first: 1, last: 2 }]);
    expect(parseKept(undefined)).toEqual([]);
  });
});

describe("one card per screen and turn", () => {
  const now = Date.now();
  test("the newest card has the live screen, the one before it its own last picture", () => {
    const spans = workSpans([
      { id: "r1", at: now - 600_000, works: ["w1"] },
      { id: "r2", at: now - 300_000, works: ["w2"] },
      { id: "r3", at: now - 60_000, works: ["w1", "w1"] },
    ]);
    const first = spans.get("r1\nw1")!;
    const newest = spans.get("r3\nw1")!;
    expect(first).toEqual({ since: now - 720_000, until: now - 60_000 });
    expect(newest).toEqual({ since: now - 60_000 });
    const kept = [{ id: "mh-1", work: "w1", first: now - 590_000, last: now - 1_000 }];
    expect(cardScreen({ work: "w1" }, newest, [display()], kept)).toEqual({ worker: "mh-1", live: true });
    expect(cardScreen({ work: "w1" }, first, [display()], kept)).toEqual({ worker: "mh-1", live: false, before: now - 60_000 });
    expect(cardScreen({ work: "w2" }, spans.get("r2\nw2")!, [display()], kept)).toBeNull();
  });
  test("the reply that tells the result has no second copy of the last picture", () => {
    const spans = workSpans([{ id: "r1", at: now - 600_000, works: ["w1"] }, { id: "r2", at: now - 1_000, works: ["w1"] }]);
    const kept = [{ id: "mh-1", work: "w1", first: now - 500_000, last: now - 30_000 }];
    const idle = [display({ idle_s: 30 })];
    expect(cardScreen({ work: "w1" }, spans.get("r2\nw1")!, idle, kept)).toBeNull();
    expect(cardScreen({ work: "w1" }, spans.get("r1\nw1")!, idle, kept)).toEqual({ worker: "mh-1", live: false, before: now - 1_000 });
  });
  test("a reply after the work is done shows no old picture again", () => {
    const kept = [{ id: "mh-1", work: "w1", first: now - 900_000, last: now - 800_000 }];
    expect(cardScreen({ work: "w1" }, { since: now - 60_000 }, [], kept)).toBeNull();
    expect(cardScreen({ work: "w1" }, { since: now - 60_000 }, [display({ idle_s: 800 })], kept)).toBeNull();
  });
  test("a screen with nothing on it is no picture", () => {
    expect(cardScreen({ worker: "mh-1" }, { since: now }, [display({ browser: 0 })], [])).toBeNull();
    expect(cardScreen({ worker: "mh-1" }, { since: now }, [display()], [])).toEqual({ worker: "mh-1", live: true });
    expect(cardScreen({}, { since: now }, [display({ work: undefined })], [])).toBeNull();
  });
});
