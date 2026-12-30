import { expect, test } from "bun:test";
import { newestPlace, withScreenRows, withWorkScreens } from "./screenRows";
import type { TimelineItem } from "./types";

const at = (s: number) => new Date(1_800_000_000_000 + s * 1000).toISOString();
const user = (id: string, s: number) => ({ type: "message", role: "user", id, body: "go", attachments: [], timestamp: at(s) }) as unknown as TimelineItem;
const tool = (id: string, s: number, providerToolId: string, more: object = {}) => ({ type: "activity", id, timestamp: at(s), title: id, tone: "neutral", icon: "x", providerToolId, ...more }) as unknown as TimelineItem;
const said = (id: string, s: number) => ({ type: "message", role: "assistant", id, body: "ok", attachments: [], timestamp: at(s) }) as unknown as TimelineItem;

test("a Session has its screen once, after the last call that used it", () => {
  const first = [user("u1", 0), tool("a", 1, "mcp__mewla_chrome__browser_navigate"), said("m1", 2), tool("b", 3, "mcp__mewla_chrome__browser_click"), said("m2", 4)];
  expect(withScreenRows(first).map((r) => r.id)).toEqual(["u1", "a", "m1", "b", "screen:u1", "m2"]);
  const rows = withScreenRows([
    ...first, user("u2", 100), tool("c", 101, "Bash"), said("m3", 102),
    user("u3", 200), tool("d", 201, "run", { steps: [tool("e", 201, "Bash"), tool("f", 202, "browser_read")] }),
  ]);
  expect(rows.map((r) => r.id)).toEqual(["u1", "a", "m1", "b", "m2", "u2", "c", "m3", "u3", "d", "screen:u3"]);
});

test("a turn without its screen, and other browsers' commands, add nothing", () => {
  const items = [user("u1", 0), tool("a", 1, "Bash"), tool("b", 2, "agent-browser")];
  expect(withScreenRows(items)).toBe(items);
});

const ms = (s: number) => Date.parse(at(s));
const kept = (starts: number[]) => [{ id: "mh-1", work: "w1", first: ms(starts[0]!), last: ms(starts.at(-1)!), starts: starts.map(ms) }];

test("a screen no reply is about stands where its Worker began to use it, the last time only", () => {
  const items = [user("u1", 0), said("m1", 10)];
  expect(withWorkScreens(items, [], kept([12]), true).map((r) => r.id)).toEqual(["u1", "m1", "screen:w1"]);
  const later = [...items, said("m2", 600)];
  expect(withWorkScreens(later, [], kept([12, 615]), true).map((r) => r.id)).toEqual(["u1", "m1", "m2", "screen:w1"]);
});

test("a screen a reply is about is there, and nowhere else", () => {
  // The owner's chat, 12-31: the Work's reply at 04:05; its Worker went to its browser again at 06:40 and at 07:06, and
  // each time a card came under whatever was said then, a reply about a release among them.
  const items = [said("about", 0), said("other", 9_000), said("release", 10_000)];
  const places = [{ id: "about", works: ["w1"] }];
  expect(withWorkScreens(items, places, kept([1_600, 9_300, 10_900]), true)).toBe(items as never);
});

test("the newest reply about a Work is its screen's place", () => {
  const places = [{ id: "m1", works: ["w1"] }, { id: "m2", works: ["w2"] }, { id: "m3", works: ["w1", "w3"] }];
  expect(["w1", "w2", "w3", "w4"].map((work) => newestPlace(places, work))).toEqual(["m3", "m2", "m3", undefined]);
  // Brain also writes a Work's id short.
  expect(newestPlace([{ id: "m1", works: ["53d3837f-2372"] }, { id: "m2", works: ["53d3837f"] }], "53d3837f-2372")).toBe("m2");
});

test("another thread's pictures are not this one's", () => {
  const items = [user("u1", 100), said("m1", 110)];
  expect(withWorkScreens(items, [], kept([5]), true)).toBe(items as never);
  expect(withWorkScreens(items, [], kept([500]), false)).toBe(items as never);
});
