import { describe, expect, test } from "bun:test";
import type { TimelineItem } from "../timeline/types";
import { feedCostLine, feedForm, feedNearEnd, feedNew, feedResult, feedReveal, feedRows, feedSourceLine, feedTalk, readFeed, type Feed } from "./feed";

const card = (id: string, more: object = {}) => ({ id, headline: `Card ${id}`, why: "Because.", url: `https://example.com/${id}`, source: "Example", published: "2030-03-04", ...more });
type Made = { id: string; made_at: string; seen?: boolean; follows?: string; cards: object[] };
const feed = (rounds: Made[], more: object = {}): Feed => readFeed({ enabled: true, rounds, ...more });
const many = (id: string, count: number) => Array.from({ length: count }, (_, i) => card(`${id}${i}`));
const message = (id: string, role: "user" | "assistant", body: string, about = "") => ({ type: "message", id, role, body, attachments: [], ...(about ? { work: { id: about, title: "T", card: true } } : {}) }) as TimelineItem;
const ids = (rows: readonly { id: string }[]) => rows.map((row) => row.id);
const dayOf = (at: string) => at.slice(0, 10);

describe("the feed", () => {
  test("is read as far as it holds: a card with no page, and a round with no card, are none", () => {
    const now = readFeed({ enabled: true, trouble: 3, rounds: [{ id: "r1", made_at: "x", cards: [card("a"), card("b", { url: "" }), null] }, { id: "r2", cards: [] }, "no"], said: [{ at: "t", text: "Less sport" }, {}] });
    expect(now.rounds.map((round) => ids(round.cards))).toEqual([["a"]]);
    expect([now.trouble, now.said.length, now.making]).toEqual(["", 1, false]);
    expect(readFeed(null)).toEqual({ enabled: false, making: false, after: "", trouble: "", rounds: [], said: [], cost: null });
  });

  test("what it cost is the last round's and the last 30 days', with a plus when a step had no price", () => {
    const line = (cost: object) => feedCostLine(readFeed({ enabled: true, cost }).cost!);
    expect(line({ last_usd: 0.468, days30_usd: 12.3 })).toBe("Last round $0.47 · 30 days $12.30");
    expect(line({ last_usd: 0.2, days30_usd: 1234.5, more: true })).toBe("Last round $0.20+ · 30 days $1,234.50+");
    expect(readFeed({ enabled: true, cost: null }).cost).toBeNull();
  });

  test("a line stands where the day changes, not between two rounds of one day", () => {
    const now = feed([{ id: "r2", made_at: "2030-03-05T06:30", cards: [card("a")] }, { id: "r3", made_at: "2030-03-05T09:00", follows: "r2", cards: [card("b")] }, { id: "r1", made_at: "2030-03-04T06:30", cards: [card("c", { saved: true }), card("d", { saved: true, less: true })] }]);
    expect(ids(feedRows(now, { dayOf }))).toEqual(["day:r2", "a", "b", "day:r1", "c", "d"]);
    expect(ids(feedRows(now, { dayOf, saved: true }))).toEqual(["day:r1", "c"]);
  });

  test("the cat is at work where the next round will stand", () => {
    const rounds = [{ id: "r2", made_at: "2030-03-05", cards: [card("a")] }, { id: "r1", made_at: "2030-03-04", cards: [card("c")] }];
    expect(ids(feedRows(feed(rounds, { making: true }), { dayOf }))).toEqual(["making", "day:r2", "a", "day:r1", "c"]);
    expect(ids(feedRows(feed(rounds, { making: true, after: "r2" }), { dayOf }))).toEqual(["day:r2", "a", "making", "day:r1", "c"]);
  });

  test("the next is asked for as the end of the newest nears, and once", () => {
    const rounds = [{ id: "r2", made_at: "2030-03-05", cards: many("a", 10) }, { id: "r1", made_at: "2030-03-04", cards: many("z", 10) }];
    expect(feedNearEnd(feed(rounds), new Set(["a0", "a1"]))).toBeNull();
    expect(feedNearEnd(feed(rounds), new Set(["a5"]))).toBe("r2");
    // Being made, off, or down among earlier days: nothing is asked.
    expect(feedNearEnd(feed(rounds, { making: true }), new Set(["a9"]))).toBeNull();
    expect(feedNearEnd({ ...feed(rounds), enabled: false }, new Set(["a9"]))).toBeNull();
    expect(feedNearEnd(feed(rounds), new Set(["z4"]))).toBeNull();
    // With the next one there, it is that one's end.
    const more = [rounds[0]!, { id: "r3", made_at: "2030-03-05", follows: "r2", cards: many("b", 10) }, rounds[1]!];
    expect(feedNearEnd(feed(more), new Set(["a9"]))).toBeNull();
    expect(feedNearEnd(feed(more), new Set(["b7"]))).toBe("r3");
  });

  test("a scheduled action's result is on top under its name, and the end that asks for more is the feed's own", () => {
    const from = { item: "i", run: "x", title: "Digest" };
    const rounds = [{ id: "d", made_at: "2030-03-05", from, cards: many("d", 4), more: 3 }, { id: "r2", made_at: "2030-03-05", cards: many("a", 10) }, { id: "r1", made_at: "2030-03-04", cards: many("z", 10) }];
    const now = feed(rounds as Made[]);
    expect(feedSourceLine(now.rounds[0]!.cards[0]!, new Date(2030, 5))).toBe("Digest · Example · Mar 4");
    expect(feedSourceLine(now.rounds[1]!.cards[0]!, new Date(2030, 5))).toBe("Example · Mar 4");
    expect(ids(feedRows(now, { dayOf })).slice(0, 7)).toEqual(["day:d", "d0", "d1", "d2", "d3", "more:d", "a0"]);
    expect([feedNearEnd(now, new Set(["d3"])), feedNearEnd(now, new Set(["a7"]))]).toEqual([null, "r2"]);
    expect([feedResult(now, "i")?.id, feedResult(now, "j"), feedResult({ ...now, enabled: false }, "i")]).toEqual(["d", undefined, undefined]);
  });

  test("a round made while they read is not news of its own", () => {
    const seen = { id: "r2", made_at: "2030-03-05", seen: true, cards: [card("a")] };
    expect(feedNew(feed([seen, { id: "r3", made_at: "2030-03-05", follows: "r2", cards: [card("b")] }]))).toBe(false);
    expect(feedNew(feed([{ ...seen, seen: false }]))).toBe(true);
    expect(feedNew(null)).toBe(false);
  });

  test("a card's size is what it has to say", () => {
    expect([card("a", { picture: "/p" }), card("a"), card("a", { why: "", picture: "/p" })].map((one) => feedForm({ why: "", picture: "", ...one }))).toEqual(["picture", "words", "small"]);
  });

  test("what was said about a card stands with it: their words, and Brain's until their next", () => {
    const rows = [message("1", "user", "Is it sold here?", "a"), message("2", "assistant", "Yes."), message("3", "assistant", "From March."), message("4", "user", "Thanks"), message("5", "assistant", "Sure."), message("6", "user", "And there?", "b")];
    expect(feedTalk(rows, "a")).toEqual([{ id: "1", text: "Is it sold here?", files: [], replies: [{ id: "2", text: "Yes." }, { id: "3", text: "From March." }] }]);
    expect(feedTalk(rows, "c")).toEqual([]);
    const sent = { ...message("7", "user", "", "a"), attachments: [{ name: "plan.pdf" }] } as TimelineItem;
    expect(feedTalk([sent], "a")).toEqual([{ id: "7", text: "", files: ["plan.pdf"], replies: [] }]);
  });

  test("the stream moves only for what is hidden: to its end, or to the question when the answer is taller than the page", () => {
    const page = { from: 100, to: 700 };
    expect(feedReveal({ top: 200, bottom: 600, ...page, start: false })).toBe(0);
    expect(feedReveal({ top: 500, bottom: 900, ...page, start: false })).toBe(200);
    expect(feedReveal({ top: 300, bottom: 1500, ...page, start: false })).toBe(800);
    expect(feedReveal({ top: 300, bottom: 1500, ...page, start: true })).toBe(200);
    expect(feedReveal({ top: 500, bottom: 900, ...page, start: true })).toBe(200);
    // It went over the page's top by itself: back to the question.
    expect(feedReveal({ top: 40, bottom: 1500, ...page, start: true })).toBe(-60);
  });

  test("the source line has the page's day, and its year when that is not this one", () => {
    expect(feedSourceLine({ source: "Example", published: "2030-03-04" }, new Date(2030, 5, 1))).toBe("Example · Mar 4");
    expect(feedSourceLine({ source: "Example", published: "2029-12-30" }, new Date(2030, 0, 2))).toBe("Example · Dec 30, 2029");
    expect(feedSourceLine({ source: "Example", published: "" })).toBe("Example");
  });
});
