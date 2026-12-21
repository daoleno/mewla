import { describe, expect, test } from "bun:test";
import { FINISH, revealCaughtUp, revealedText, safeRevealEnd, startReveal, stepReveal, throughCardBlock, updateReveal, type Reveal } from "./reveal";

const REPLY = [
  "Here is the plan for the release, in order:",
  "",
  "1. **Prepare** the candidate from `main` and run the gate.",
  "2. Check the Mac and Windows proofs; the *Android* lane last.",
  "",
  "- a bullet with a [link](https://example.com/a/b) in it",
  "- 第二点：中文也一样，一个字一个字地出来。",
  "",
  "## Then",
  "",
  "| step | owner |",
  "|---|---|",
  "| tag | Brain |",
  "",
  "```sh",
  "mewla release prepare --candidate",
  "```",
  "",
  "Done. 🎉 That is all.",
].join("\n");

/** The computer's growth frames: every 220 ms, what arrived up to then (about 250 characters a second). */
function frames(text: string, perFrame = 55): string[] {
  const out: string[] = [];
  for (let end = perFrame; end < text.length; end += perFrame) out.push(text.slice(0, end));
  out.push(text);
  return out;
}

/** Runs a reply through a Reveal at 60 frames a second; returns what showed each frame. */
function run(text: string, perFrame = 55, interval = 0.22) {
  const grown = frames(text, perFrame);
  let state: Reveal | null = null;
  const shown: string[] = [];
  let t = 0;
  let next = 0;
  let doneAt = Infinity;
  while (t < 30) {
    if (next < grown.length && t >= next * interval) {
      const body = grown[next]!;
      const streaming = next < grown.length - 1;
      // A reply's first words come as a growth frame; its final text as a finished row.
      state = state ? updateReveal(state, body, t, streaming) : startReveal(body, t, true);
      if (!streaming && next === 0) state = updateReveal(state, body, t, false);
      if (!streaming) doneAt = t;
      next += 1;
    }
    if (state) {
      state = stepReveal(state, t);
      shown.push(revealedText(state));
      if (next >= grown.length && revealCaughtUp(state)) break;
    }
    t += 1 / 60;
  }
  return { shown, endedAt: t, doneAt };
}

describe("a streaming reply's words appear steadily (owner 12-04: not a run at a time)", () => {
  test("every frame shows a little more, never a whole growth frame at once", () => {
    const { shown } = run(REPLY);
    const steps = shown.slice(1).map((now, i) => now.length - shown[i]!.length);
    // The computer sends 55 characters a frame; the reveal lets out a few each screen frame.
    // The one exception is a table's header and delimiter row, which come out together (a header alone is a line of plain text).
    const jumps = steps.filter((n) => n > 16);
    expect(jumps.length).toBe(1);
    expect(jumps[0]).toBeLessThanOrEqual("| step | owner |\n|---|---|\n".length + 2);
    const growing = steps.filter((n) => n > 0).length;
    expect(growing / steps.length).toBeGreaterThan(0.7);
  });

  test("what shows is always a prefix of the reply and never shrinks", () => {
    const { shown } = run(REPLY);
    for (const [i, now] of shown.entries()) {
      expect(REPLY.startsWith(now)).toBe(true);
      if (i > 0) expect(now.length).toBeGreaterThanOrEqual(shown[i - 1]!.length);
    }
    expect(shown.at(-1)).toBe(REPLY);
  });

  test("a finished reply is all out within FINISH of its end", () => {
    const { endedAt, doneAt } = run(REPLY, 300);
    expect(endedAt - doneAt).toBeLessThanOrEqual(FINISH + 0.05);
  });

  test("it never rests where the Markdown would change shape (setext heading, list marker, bare emphasis)", () => {
    const { shown } = run(REPLY, 7, 0.03);
    for (const now of shown) {
      // A marker line shows once it is whole (the reply has its line break), never while it is being written.
      const whole = now.length === REPLY.length || REPLY[now.length] === "\n";
      if (!whole) expect(now).not.toMatch(/(^|\n)[ \t]*([-*+>#|=`]+|\d+\.?)[ \t]*$/);
      if (!whole) expect(now).not.toMatch(/[*_`[]$/);
      expect(now).not.toMatch(/[\uD800-\uDBFF]$/);
    }
  });

  test("waiting at an unsafe end does not save up a burst (12-04: 123 characters in one frame)", () => {
    let state = startReveal("Steps:\n\n1. **Mark the start and finish,**", 0, true);
    let t = 0;
    for (; t < 1; t += 1 / 60) state = stepReveal(state, t);
    // What arrived ends inside `**…`: shown up to "finish", then it waits half a second for the close.
    for (; t < 1.5; t += 1 / 60) state = stepReveal(state, t);
    state = updateReveal(state, "Steps:\n\n1. **Mark the start and finish,** making sure both have good transport links.\n2. Divide", t, true);
    const before = state.shown;
    state = stepReveal(state, t + 1 / 60);
    expect(state.shown - before).toBeLessThanOrEqual(16);
  });

  test("a row first seen mid-reply types out only its last words", () => {
    const long = REPLY.repeat(3);
    const state = startReveal(long, 0, true);
    expect(long.length - state.shown).toBeLessThanOrEqual(600);
    expect(startReveal(long, 0, false).shown).toBe(long.length);
  });

  test("a text that is not the held one grown goes on from what they share", () => {
    let state = startReveal("Hello there, friend", 0, true);
    state = { ...state, shown: 19 };
    state = updateReveal(state, "Hello there, fiend!", 0.2, true);
    expect(revealedText(state)).toBe("Hello there, f");
  });
});

describe("safeRevealEnd", () => {
  test.each([
    ["Intro:\n-", "Intro:"],
    ["Intro:\n- a", "Intro:\n- a"],
    ["Text\n=", "Text"],
    ["1", ""],
    ["Done.", "Done."],
    ["a\n12.", "a"],
    ["a\n```", "a"],
    ["a\n```sh", "a"],
    ["a\n```mer", "a"],
    ["so **", "so "],
    ["so **bo", "so **bo"],
    ["| a | b |\n|-", ""],
    ["see [", "see "],
  ])("%j ends at %j", (text, want) => {
    expect(text.slice(0, safeRevealEnd(text, text.length))).toBe(want);
  });

  // 12-04, Android: a table's header line alone showed as a line of plain text for a frame before the table came.
  test.each([
    ["Results:\n\n| Check | Before |", "Results:"],
    ["Results:\n\n| Check | Before |\n", "Results:"],
    ["Results:\n\n| Check | Before |\n| --- | --- ", "Results:"],
    ["Results:\n\n| Check | Before |\n| --- | --- |", "Results:"],
    ["Results:\n\n| Check | Before |\n| --- | --- |\n", "Results:\n\n| Check | Before |\n| --- | --- |"],
    ["Results:\n\n| Check | Before |\n| --- | --- |\n| a | 1", "Results:\n\n| Check | Before |\n| --- | --- |\n| a | 1"],
    ["Results:\n\n| Check | Before |\n| --- |\n", "Results:"],
    ["Results:\n\n| not a table\n\nAfter", "Results:\n\n| not a table\n\nAfter"],
    ["Results:\n\n| not a table\nAfter", "Results:\n\n| not a table\nAfter"],
    ["```\n| a | b |", "```\n| a | b |"],
    ["```\n| a | b |\n```\n\n| c | d |", "```\n| a | b |\n```"],
  ])("a table whose delimiter row is not whole yet is held back: %j", (text, want) => {
    expect(text.slice(0, safeRevealEnd(text, text.length))).toBe(want);
  });

  test("a table comes out whole row by row once its delimiter row is there, never as a line of pipes", () => {
    const text = "Results:\n\n| Check | Before |\n| --- | --- |\n| p95 | 41 ms |\n| 502s | 17 |\n\nDone.";
    for (let at = 0; at <= text.length; at += 1) {
      const end = safeRevealEnd(text, at);
      const head = text.slice(0, end);
      // Either no pipe line yet, or the header and its delimiter row are both out.
      if (head.includes("|")) expect(head).toContain("| --- | --- |");
    }
  });

  test("a marker or fence line the text has ended shows whole", () => {
    expect(safeRevealEnd("a\n```sh\nls", 7)).toBe(7);
    expect(safeRevealEnd("Intro:\n- \n", 8)).toBe(6);
  });
});

describe("a card's block is not typed out: the card draws it as it comes", () => {
  const before = "Here is a planner.\n\n```mewla-ui\n";
  const card = "# Plan\nSome words.\n<Slider label=\"A\" value={a} />\n";
  test("once its fence line shows, all of the block that arrived shows, closed or still open", () => {
    const open = before + card;
    expect(throughCardBlock(open, before.length)).toBe(open.length);
    expect(throughCardBlock(open, before.length + 3)).toBe(open.length);
    const closed = open + "```\n\nThat's all.";
    const close = closed.indexOf("```\n\nThat");
    expect(throughCardBlock(closed, before.length + 1)).toBe(close + 3);
    // Before the fence, and after the block, the words are typed out as ever.
    expect(throughCardBlock(closed, 5)).toBe(5);
    expect(throughCardBlock(closed, closed.length - 3)).toBe(closed.length - 3);
    // Other code is typed out.
    const code = "Run:\n```sh\necho hi\n";
    expect(throughCardBlock(code, 12)).toBe(12);
  });
  test("a reveal reaching the fence lets the card's source out in one frame", () => {
    let state = startReveal("", 0, true);
    state = updateReveal(state, before + card, 0.1, true);
    let t = 0.1;
    while (state.shown < before.length && t < 5) state = stepReveal(state, (t += 1 / 60));
    state = stepReveal(state, (t += 1 / 60));
    expect(revealedText(state)).toBe(before + card);
  });
});

