import { describe, expect, test } from "bun:test";
import type { TimelineItem } from "../timeline/types";
import { feedCostLine, feedLine, feedNew, feedResult, feedReveal, feedRows, feedSourceLine, feedStrip, feedTalk, filmLength, readCards, readFeed, STRIP, withRead, type Feed, type FeedRow } from "./feed";

const card = (id: string, more: object = {}) => ({ id, headline: `Card ${id}`, why: "Because.", url: `https://example.com/${id}`, source: "Example", published: "2030-03-04", ...more });
type Made = { id: string; made_at: string; seen?: boolean; cards: object[] };
const feed = (rounds: Made[], more: object = {}): Feed => readFeed({ enabled: true, rounds, ...more });
const many = (id: string, count: number) => Array.from({ length: count }, (_, i) => card(`${id}${i}`));
const message = (id: string, role: "user" | "assistant", body: string, about = "") => ({ type: "message", id, role, body, attachments: [], ...(about ? { work: { id: about, title: "T", card: true } } : {}) }) as TimelineItem;
const ids = (rows: readonly { id: string }[]) => rows.map((row) => row.id);
const dayOf = (at: string) => at.slice(0, 10);
/** The rows as they read: what stands over a card, then the card. */
const told = (rows: readonly FeedRow[]) => rows.map((row) => (row.kind === "card" && row.label ? `${row.label.kind === "day" ? dayOf(row.label.at) : row.label.kind} ${row.id}` : row.id));

describe("the feed", () => {
  test("is read as far as it holds: a card with no page, and a round with no card, are none", () => {
    const now = readFeed({ enabled: true, trouble: 3, rounds: [{ id: "r1", made_at: "x", cards: [card("a"), card("b", { url: "" }), null] }, { id: "r2", cards: [] }, "no"], said: [{ at: "t", text: "Less sport" }, {}] });
    expect(now.rounds.map((round) => ids(round.cards))).toEqual([["a"]]);
    expect([now.trouble, now.said.length, now.making]).toEqual(["", 1, false]);
    expect(readFeed(null)).toEqual({ enabled: false, making: false, empty: false, trouble: "", rounds: [], said: [], cost: null });
  });

  test("what it cost is the last round's, the last 7 days' and the last 30's, with a plus when a step had no price", () => {
    const line = (cost: object) => feedCostLine(readFeed({ enabled: true, cost }).cost!);
    expect(line({ last_usd: 0.468, days7_usd: 6.1, days30_usd: 12.3 })).toBe("Last $0.47 · Week $6.10 · Month $12.30");
    expect(line({ last_usd: 0.2, days7_usd: 40, days30_usd: 1234.5, more: true })).toBe("Last $0.20+ · Week $40.00+ · Month $1,234.50+");
    expect(readFeed({ enabled: true, cost: null }).cost).toBeNull();
  });

  test("a line stands where the day changes, not between two rounds of one day", () => {
    const now = feed([{ id: "r2", made_at: "2030-03-05T06:30", cards: [card("a")] }, { id: "r3", made_at: "2030-03-05T09:00", cards: [card("b")] }, { id: "r1", made_at: "2030-03-04T06:30", cards: [card("c", { saved: true }), card("d", { saved: true, less: true })] }]);
    expect(told(feedRows(now, { dayOf }))).toEqual(["2030-03-05 a", "b", "2030-03-04 c", "d"]);
    expect(told(feedRows(now, { dayOf, saved: true }))).toEqual(["2030-03-04 c"]);
  });

  test("what was read when the page opened is its headline; New stands over the rounds untouched, Earlier where the others begin", () => {
    const rounds = [{ id: "r3", made_at: "2030-03-05T13:00", cards: [card("a"), card("b")] }, { id: "r2", made_at: "2030-03-05T06:30", cards: [card("c", { read: true }), card("d"), card("e", { read: true }), card("f", { read: true })] }, { id: "r1", made_at: "2030-03-04", cards: [card("g", { read: true })] }];
    const now = feed(rounds);
    const rows = feedRows(now, { dayOf, read: readCards(now) });
    expect(told(rows)).toEqual(["new a", "b", "earlier c", "d", "e", "f", "2030-03-04 g"]);
    expect(rows.map((row) => row.kind === "card" && `${row.look}${row.first ? " first" : ""}${row.last ? " last" : ""}`)).toEqual(["full first", "full last", "read first last", "full first last", "read first", "read last", "read first last"]);
    // Read while the page is open: nothing changes until it is opened again.
    const after = withRead(now, new Set(["a", "b", "d"]));
    expect(feedRows(after, { dayOf, read: readCards(now) }).map((row) => row.kind === "card" && row.look)).toEqual(["full", "full", "read", "full", "read", "read", "read"]);
    expect(told(feedRows(after, { dayOf, read: readCards(after) }))).toEqual(["2030-03-05 a", "b", "c", "d", "e", "f", "2030-03-04 g"]);
    // Among the saved ones all of each is there.
    const kept = feed([{ id: "r1", made_at: "2030-03-04", cards: [card("g", { read: true, saved: true })] }]);
    expect(feedRows(kept, { dayOf, saved: true, read: readCards(kept) })).toMatchObject([{ look: "full", label: { kind: "day" } }]);
  });

  test("what a page has to see is read as far as it holds", () => {
    const see = (more: object) => { const one = feed([{ id: "r", made_at: "x", cards: [card("a", more)] }]).rounds[0]!.cards[0]!; return [one.pictures.length, one.film?.kind ?? null, one.film?.seconds ?? null]; };
    const still = { path: "/s.jpg", width: 480, height: 270 };
    expect(see({ pictures: [{ path: "/p.jpg", width: 1000, height: 600 }, { path: "/q.jpg" }, "no"], film: { kind: "youtube", url: "https://www.youtube.com/watch?v=x", seconds: 83.4, still } })).toEqual([1, "youtube", 83]);
    expect(see({ picture: "/p.jpg", film: { kind: "file", url: "https://example.com/v.mp4" } })).toEqual([0, null, null]);
    expect(see({ film: { kind: "file", url: "javascript:1", still } })).toEqual([0, null, null]);
    expect([filmLength(5), filmLength(83), filmLength(3723)]).toEqual(["0:05", "1:23", "1:02:03"]);
  });

  test("one picture is never cut; several stand at one height with the next one's edge in sight", () => {
    const [wide, tall, panorama] = [{ path: "/w", width: 1000, height: 500 }, { path: "/t", width: 500, height: 1000 }, { path: "/p", width: 1000, height: 200 }];
    expect(feedStrip([wide], 326)).toEqual([{ width: 326, height: 163 }]);
    expect(feedStrip([tall], 326)).toEqual([{ width: 102, height: STRIP.height }]);
    expect(feedStrip([panorama, tall, wide], 326)).toEqual([{ width: 326 - STRIP.peek, height: STRIP.height }, { width: STRIP.least, height: STRIP.height }, { width: 326 - STRIP.peek, height: STRIP.height }]);
    expect(feedStrip([wide], 700)[0]!.height).toBe(STRIP.wide);
  });

  test("one line on top says what the computer is about, and what waits stands nowhere yet", () => {
    const rounds = [{ id: "r2", made_at: "2030-03-05", cards: [card("a"), card("b")] }, { id: "r1", made_at: "2030-03-04", cards: [card("c")] }];
    const line = feedLine(feed(rounds, { making: true }));
    expect(told(feedRows(feed(rounds), { dayOf, line }))).toEqual(["line", "2030-03-05 a", "b", "2030-03-04 c"]);
    expect(told(feedRows(feed(rounds), { dayOf, line, saved: true }))).toEqual([]);
    expect(told(feedRows(feed(rounds), { dayOf, waiting: new Set(["b"]) }))).toEqual(["2030-03-05 a", "2030-03-04 c"]);
    expect(told(feedRows(feed(rounds), { dayOf, waiting: new Set(["a", "b"]) }))).toEqual(["2030-03-04 c"]);
  });

  test("the line: it looks, it found nothing, why it could not; else none", () => {
    const rounds = [{ id: "r2", made_at: "2030-03-05", cards: [card("a")] }];
    const state = (more: object, asking = false) => feedLine(feed(rounds, more), asking)?.state;
    expect([state({}), state({}, true), state({ making: true, trouble: "No." }), state({ empty: true }), state({ trouble: "No." })]).toEqual([undefined, "looking", "looking", "nothing", "trouble"]);
    expect(feedLine(feed(rounds, { trouble: "No." }))?.text).toBe("No.");
    // Without a card the middle of the page says it.
    expect([feedLine(feed([], { trouble: "No." })), feedLine(feed([], { empty: true })), feedLine(null, true), feedLine({ ...feed(rounds, { making: true }), enabled: false })]).toEqual([null, null, null, null]);
  });

  test("a scheduled action's result is on top under its name", () => {
    const from = { item: "i", run: "x", title: "Digest" };
    const rounds = [{ id: "d", made_at: "2030-03-05", from, cards: many("d", 4), more: 3 }, { id: "r2", made_at: "2030-03-05", cards: many("a", 10) }, { id: "r1", made_at: "2030-03-04", cards: many("z", 10) }];
    const now = feed(rounds as Made[]);
    expect(feedSourceLine(now.rounds[0]!.cards[0]!, new Date(2030, 5))).toBe("Digest · Example · Mar 4");
    expect(feedSourceLine(now.rounds[1]!.cards[0]!, new Date(2030, 5))).toBe("Example · Mar 4");
    expect(told(feedRows(now, { dayOf })).slice(0, 6)).toEqual(["2030-03-05 d0", "d1", "d2", "d3", "more:d", "a0"]);
    expect(feedRows(now, { dayOf }).slice(3, 6).map((row) => row.kind === "card" && [row.first, row.last])).toEqual([[false, true], false, [true, false]]);
    expect([feedResult(now, "i")?.id, feedResult(now, "j"), feedResult({ ...now, enabled: false }, "i")]).toEqual(["d", undefined, undefined]);
  });

  test("it has something new while a card of the last days is unread, whatever round was looked at", () => {
    const now = Date.parse("2030-03-05T12:00Z");
    const round = (cards: object[], made_at = "2030-03-05T06:30Z") => feed([{ id: "r2", made_at, seen: true, cards }]);
    expect(feedNew(round([card("a", { read: true })]), now)).toBe(false);
    expect(feedNew(round([card("a", { read: true }), card("b")]), now)).toBe(true);
    expect(feedNew(round([card("a", { less: true })]), now)).toBe(false);
    expect(feedNew(round([card("a")], "2030-03-01T06:30Z"), now)).toBe(false);
    expect(feedNew(null)).toBe(false);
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
