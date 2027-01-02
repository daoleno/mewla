import { describe, expect, test } from "bun:test";
import type { TimelineItem } from "../timeline/types";
import { feedADay, feedCameTo, feedNew, feedResult, feedReveal, feedRows, feedRowValue, feedSource, feedSpent, feedTalk, feedTalked, feedTime, filmLength, readCards, readFeed, withHour, withRead, type Feed, type FeedRow } from "./feed";

const card = (id: string, more: object = {}) => ({ id, headline: `Card ${id}`, why: "Because.", url: `https://example.com/${id}`, source: "Example", published: "2030-03-04", ...more });
type Made = { id: string; made_at: string; seen?: boolean; cards: object[] };
const feed = (rounds: Made[], more: object = {}): Feed => readFeed({ enabled: true, rounds, ...more });
const many = (id: string, count: number) => Array.from({ length: count }, (_, i) => card(`${id}${i}`));
const message = (id: string, role: "user" | "assistant", body: string, about = "") => ({ type: "message", id, role, body, attachments: [], ...(about ? { work: { id: about, title: "T", card: true } } : {}) }) as TimelineItem;
const ids = (rows: readonly { id: string }[]) => rows.map((row) => row.id);
/** The rows as they read, the quiet ones in brackets. */
const told = (rows: readonly FeedRow[]) => rows.map((row) => (row.kind === "card" && row.read ? `(${row.id})` : row.id));

describe("the feed", () => {
  test("is read as far as it holds: a card with no page, and a round with no card, are none", () => {
    const now = readFeed({ enabled: true, trouble: 3, rounds: [{ id: "r1", made_at: "x", cards: [card("a"), card("b", { url: "" }), null] }, { id: "r2", cards: [] }, "no"], said: [{ at: "t", text: "Less sport" }, {}] });
    expect(now.rounds.map((round) => ids(round.cards))).toEqual([["a"]]);
    expect([now.trouble, now.said.length, now.making]).toEqual(["", 1, false]);
    expect(readFeed(null)).toEqual({ enabled: false, making: false, empty: false, trouble: "", needs: "", rounds: [], said: [], cost: null, hours: [] });
  });

  test("what it took is the sum of its seven days, ≈ when a step had no price; the thirty only when they are more", () => {
    const by_day = [["2030-03-01", 0], ["2030-03-02", 1.2], ["2030-03-03", 0.8]].map(([day, usd]) => ({ day, usd }));
    const now = (cost: object) => readFeed({ enabled: true, cost });
    expect(feedSpent(now({ days7_usd: 2.5, days30_usd: 2, by_day }).cost)).toEqual({ usd: 2, week: "$2.00", month: "", days: by_day.slice(1) as never });
    expect(feedSpent(now({ days30_usd: 1234.5, more: true, by_day }).cost)).toMatchObject({ week: "≈ $2.00", month: "≈ $1,234.50" });
    // An older computer says no days: the figure is its own, without a picture.
    expect(feedSpent(now({ days7_usd: 6.1, days30_usd: 6.1 }).cost)).toEqual({ usd: 6.1, week: "$6.10", month: "", days: [] });
    expect([feedSpent(null), feedSpent(now({ by_day: [{ day: "2030-03-01", usd: 0 }] }).cost)]).toEqual([null, null]);
    expect([feedRowValue(now({ days7_usd: 6.1, days30_usd: 9 }), true), feedRowValue(now({ days30_usd: 9 }), true), feedRowValue(now({ days7_usd: 6.1 }), false), feedRowValue(null, true)]).toEqual(["$6.10 this week", "On", "Off", "On"]);
  });

  test("a day costs what the rounds that are on take; an older computer's is as measured", () => {
    const now = readFeed({ enabled: true, hours: [{ hour: "morning", at: "07:30", on: true, usd: 0.7 }, { hour: "noon", at: "12:00", on: true, usd: 0.4 }, { hour: "midnight", at: "00:00", on: true, usd: 9 }] });
    expect(now.hours.map((one) => one.hour)).toEqual(["morning", "noon"]);
    expect([feedADay(now.hours), feedADay(withHour(now, "noon", false).hours), feedADay(withHour(withHour(now, "noon", false), "morning", false).hours), feedADay([])]).toEqual(["≈ $1.10", "≈ $0.70", "$0.00", "≈ $1.50"]);
  });

  test("one card after another, the newest on top: neither the order the computer sends nor what was read moves one", () => {
    const now = feed([{ id: "r2", made_at: "2030-03-05T06:30Z", cards: [card("a", { read: true }), card("b")] }, { id: "r3", made_at: "2030-03-05T09:00Z", cards: [card("c", { read: true })] }, { id: "r1", made_at: "2030-03-04T06:30Z", cards: [card("d", { saved: true }), card("e", { saved: true, less: true })] }]);
    expect(told(feedRows(now, { read: readCards(now) }))).toEqual(["(c)", "(a)", "b", "d", "e"]);
    // Read while the page is open: nothing changes until it is opened again.
    const after = withRead(now, new Set(["b"]));
    expect(told(feedRows(after, { read: readCards(now) }))).toEqual(["(c)", "(a)", "b", "d", "e"]);
    expect(told(feedRows(after, { read: readCards(after) }))).toEqual(["(c)", "(a)", "(b)", "d", "e"]);
    // Among the saved ones none is quiet.
    expect(told(feedRows(now, { saved: true, read: new Set(["d"]) }))).toEqual(["d"]);
  });

  test("what a page has to see is read as far as it holds", () => {
    const see = (more: object) => { const one = feed([{ id: "r", made_at: "x", cards: [card("a", more)] }]).rounds[0]!.cards[0]!; return [one.pictures.length, one.film?.kind ?? null, one.film?.seconds ?? null]; };
    const still = { path: "/s.jpg", width: 480, height: 270 };
    expect(see({ pictures: [{ path: "/p.jpg", width: 1000, height: 600 }, { path: "/q.jpg" }, "no"], film: { kind: "youtube", url: "https://www.youtube.com/watch?v=x", seconds: 83.4, still } })).toEqual([1, "youtube", 83]);
    expect(see({ picture: "/p.jpg", film: { kind: "file", url: "https://example.com/v.mp4" } })).toEqual([0, null, null]);
    expect(see({ film: { kind: "file", url: "javascript:1", still } })).toEqual([0, null, null]);
    expect([filmLength(5), filmLength(83), filmLength(3723)]).toEqual(["0:05", "1:23", "1:02:03"]);
  });

  test("what waits stands nowhere yet; Saved holds only what is kept", () => {
    const rounds = [{ id: "r2", made_at: "2030-03-05", cards: [card("a"), card("b", { saved: true })] }, { id: "r1", made_at: "2030-03-04", cards: [card("c")] }];
    expect(told(feedRows(feed(rounds)))).toEqual(["a", "b", "c"]);
    expect(told(feedRows(feed(rounds), { waiting: new Set(["b"]) }))).toEqual(["a", "c"]);
    expect(told(feedRows(feed(rounds), { saved: true, waiting: new Set(["b"]) }))).toEqual(["b"]);
  });

  test("a feed the computer lacks something for is off, and says what", () => {
    expect([readFeed({ enabled: false, needs: "Pi needs an extension to search the web." }), readFeed({ enabled: true, needs: "Pi needs an extension to search the web." })].map(({ enabled, needs }) => [enabled, needs])).toEqual([[false, "Pi needs an extension to search the web."], [true, ""]]);
  });

  test("what a look came to is said only when it came to nothing", () => {
    expect([feedCameTo(feed([])), feedCameTo(feed([], { empty: true })), feedCameTo(feed([], { trouble: "No.", empty: true })), feedCameTo(null)]).toEqual(["", "Nothing new", "No.", ""]);
  });

  test("a picture's look and a cover's words are taken as the computer gives them, and left out when they are no such thing", () => {
    const one = readFeed({ enabled: true, rounds: [{ id: "r", made_at: "2030-03-05", cards: [
      card("a", { cover: { lines: [" The kettle ", "", "that waits"], stress: "waits", emoji: "🫖", subject: "life" }, pictures: [{ path: "/a", width: 9, height: 9, look: { x: 0.2, y: 3, shape: 1.16, ground: "#FFFFFF" } }, { path: "/b", width: 9, height: 9, look: { kind: "words", x: 0.5, y: 0.5, shape: 1, ground: "red" } }] }),
      card("b", { cover: { lines: [] }, pictures: [{ path: "/c", width: 9, height: 9, look: "none" }] }),
    ] }] }).rounds[0]!.cards;
    expect(one[0]!.cover).toEqual({ lines: ["The kettle", "that waits"], stress: "waits", emoji: "🫖", subject: "life" });
    expect(one[0]!.pictures.map((picture) => picture.look)).toEqual([{ kind: "cut", x: 0.2, y: 1, shape: 1.16, ground: "#FFFFFF" }, { kind: "words", x: 0.5, y: 0.5, shape: 1, ground: "" }]);
    expect([one[1]!.cover, one[1]!.pictures[0]!.look]).toEqual([null, null]);
  });

  test("a scheduled action's result is on top under its name", () => {
    const from = { item: "i", run: "x", title: "Digest" };
    const rounds = [{ id: "d", made_at: "2030-03-05", from, cards: many("d", 4), more: 3 }, { id: "r2", made_at: "2030-03-05", cards: many("a", 10) }, { id: "r1", made_at: "2030-03-04", cards: many("z", 10) }];
    const now = feed(rounds as Made[]);
    expect(now.rounds.slice(0, 2).map((round) => feedSource(round.cards[0]!, round.madeAt).site)).toEqual(["Digest · Example", "Example"]);
    expect(told(feedRows(now)).slice(0, 6)).toEqual(["d0", "d1", "d2", "d3", "more:d", "a0"]);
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
    expect([...feedTalked(rows)]).toEqual(["a", "b"]);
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

  test("a card says when it came, and its page's day only when that is clearly older", () => {
    const now = new Date(2030, 2, 5, 12).getTime();
    const ago = (minutes: number) => new Date(now - minutes * 60_000).toISOString();
    expect([0, 12, 60 * 9 + 5, 60 * 24, 60 * 24 * 70].map((minutes) => feedTime(ago(minutes), now))).toEqual(["now", "12m", "9h", "Mar 4", "Dec 25, 2029"]);
    expect([feedTime(ago(-5), now), feedTime("", now)]).toEqual(["now", ""]);
    const line = (published: string) => feedSource({ source: "example.com", published }, ago(120), now);
    expect(line("2030-03-01")).toEqual({ site: "example.com", when: "2h" });
    expect(line("2030-02-10").when).toBe("2h · page from Feb 10");
    expect(line("2019-12-05").when).toBe("2h · page from Dec 5, 2019");
    expect(line("").when).toBe("2h");
  });
});
