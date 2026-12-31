import { describe, expect, test } from "bun:test";
import type { AgentDisplay } from "./screen";
import { standsAsPage, cardScreen, parseKept, parseStill, saysChinese, screenActs, stepWords } from "./still";

const display = (over: Partial<AgentDisplay> = {}): AgentDisplay => ({ id: "mh-1", width: 1280, height: 800, apps: 0, browser: 1, idle_s: 0, work: "w1", blank: false, ...over });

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

describe("a still in a view", () => {
  const still = (width: number, height: number) => ({ width, height });
  test("stands as the page in about its own shape, and is a picture of one in any other", () => {
    const phone = { width: 390, height: 776 };
    expect(standsAsPage(still(720, 1433), phone)).toBe(true);
    // Another phone, a little taller.
    expect(standsAsPage(still(720, 1560), phone)).toBe(true);
    expect(standsAsPage(still(720, 450), phone)).toBe(false);
    expect(standsAsPage(still(720, 402), { width: 820, height: 1100 })).toBe(false);
    expect(standsAsPage(still(720, 1433), { width: 1100, height: 760 })).toBe(false);
    expect(standsAsPage(still(720, 450), { width: 1100, height: 760 })).toBe(true);
    expect(standsAsPage(still(720, 450), { width: 0, height: 0 })).toBe(true);
  });
});

describe("what a card has of its agent's screen", () => {
  const now = Date.now();
  const kept = [{ id: "mh-0", work: "w1", first: now - 900_000, last: now - 800_000 }, { id: "mh-1", work: "w1", first: now - 590_000, last: now - 1_000 }];
  const runs = () => true;
  const ended = () => false;
  test("the picture stands in the chat while the agent works there", () => {
    expect(cardScreen({ work: "w1" }, [display()], kept, runs)).toEqual({ worker: "mh-1", live: true, shown: true });
    // Between two calls it thinks, or runs a command: a picture that came and went would move the chat each time.
    expect(cardScreen({ work: "w1" }, [display({ idle_s: 100 })], kept, runs)).toEqual({ worker: "mh-1", live: true, shown: true });
  });
  test("done, only its line, and the last picture is a press away", () => {
    const last = { worker: "mh-1", live: false, shown: false };
    expect(cardScreen({ work: "w1" }, [], kept, ended)).toEqual(last);
    // Its window is still there, on about:blank as the owner's 0G Worker left it 12-31.
    expect(cardScreen({ work: "w1" }, [display({ blank: true })], kept, ended)).toEqual(last);
  });
  test("done, on an older computer that does not say whether its window is empty, the last picture", () => {
    expect(cardScreen({ work: "w1" }, [display({ blank: undefined })], kept, ended)).toEqual({ worker: "mh-1", live: false, shown: false });
  });
  // 12-31, the owner's phone: a done agent's page opened as a desktop-wide picture of it.
  test("done, or at rest, with its page still there, the press opens the page itself", () => {
    const page = { worker: "mh-1", live: true, shown: false };
    expect(cardScreen({ work: "w1" }, [display()], kept, ended)).toEqual(page);
    expect(cardScreen({ work: "w1" }, [display({ idle_s: 200 })], kept, runs)).toEqual(page);
    expect(cardScreen({ worker: "mh-1" }, [display()], [], ended)).toEqual(page);
  });
  test("a page left for the person stays: it is what the turn was for", () => {
    for (const theirs of [{ handoff: true }, { left: true }]) {
      expect(cardScreen({ work: "w1" }, [display({ ...theirs, idle_s: 900 })], [], ended)).toEqual({ worker: "mh-1", live: true, shown: true });
    }
  });
  test("a stopped agent's screen is a press away as it stands, to go on with", () => {
    expect(cardScreen({ work: "w1" }, [display({ stopped: true })], kept, runs)).toEqual({ worker: "mh-1", live: true, shown: false });
  });
  test("a screen with nothing on it, and one nobody has a picture of, is none", () => {
    expect(cardScreen({ worker: "mh-1" }, [display({ browser: 0 })], [], runs)).toBeNull();
    expect(cardScreen({ worker: "mh-1" }, [display({ blank: true })], [], ended)).toBeNull();
    expect(cardScreen({ work: "w2" }, [display()], kept, runs)).toBeNull();
    expect(cardScreen({}, [display({ work: undefined })], [], runs)).toBeNull();
    expect(cardScreen({ worker: "mh-1" }, [display()], [], runs)).toEqual({ worker: "mh-1", live: true, shown: true });
  });
});
