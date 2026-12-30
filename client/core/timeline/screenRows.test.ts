import { expect, test } from "bun:test";
import { withScreenRows, withWorkScreens } from "./screenRows";
import type { TimelineItem } from "./types";

const at = (s: number) => new Date(1_800_000_000_000 + s * 1000).toISOString();
const user = (id: string, s: number) => ({ type: "message", role: "user", id, body: "go", attachments: [], timestamp: at(s) }) as unknown as TimelineItem;
const tool = (id: string, s: number, providerToolId: string, more: object = {}) => ({ type: "activity", id, timestamp: at(s), title: id, tone: "neutral", icon: "x", providerToolId, ...more }) as unknown as TimelineItem;
const said = (id: string, s: number) => ({ type: "message", role: "assistant", id, body: "ok", attachments: [], timestamp: at(s) }) as unknown as TimelineItem;

test("a turn that used its screen has one row, after its last call that did", () => {
  const rows = withScreenRows([
    user("u1", 0), tool("a", 1, "mcp__mewla_chrome__browser_navigate"), said("m1", 2), tool("b", 3, "mcp__mewla_chrome__browser_click"), said("m2", 4),
    user("u2", 100), tool("c", 101, "Bash"), said("m3", 102),
    user("u3", 200), tool("d", 201, "run", { steps: [tool("e", 201, "Bash"), tool("f", 202, "browser_read")] }),
  ]);
  expect(rows.map((r) => r.id)).toEqual(["u1", "a", "m1", "b", "screen:u1", "m2", "u2", "c", "m3", "u3", "d", "screen:u3"]);
  expect(rows[4]).toMatchObject({ since: Date.parse(at(0)), until: Date.parse(at(200)) });
  expect((rows[11] as { until?: number }).until).toBeUndefined();
});

test("a turn without its screen, and other browsers' commands, add nothing", () => {
  const items = [user("u1", 0), tool("a", 1, "Bash"), tool("b", 2, "agent-browser")];
  expect(withScreenRows(items)).toBe(items);
});

const ms = (s: number) => Date.parse(at(s));
const kept = (starts: number[]) => [{ id: "mh-1", work: "w1", first: ms(starts[0]!), last: ms(starts.at(-1)!), starts: starts.map(ms) }];

test("a Worker's screen stands in Brain's thread where it began to be used, and stays there", () => {
  const items = [user("u1", 0), said("m1", 10)];
  expect(withWorkScreens(items, [], kept([12]), true).map((r) => r.id)).toEqual(["u1", "m1", `screen:w1:${ms(12)}`]);
  const later = [...items, said("m2", 200)];
  // The report that names the Work afterwards does not take the picture with it.
  const places = [{ id: "m2", at: ms(200), works: ["w1"] }];
  expect(withWorkScreens(later, places, kept([12]), true).map((r) => r.id)).toEqual(["u1", "m1", `screen:w1:${ms(12)}`, "m2"]);
});

test("a reply that heads its part with the Work is the picture's place", () => {
  const items = [user("u1", 0), said("m1", 10), user("u2", 600), said("m2", 610)];
  const places = [{ id: "m1", at: ms(10), works: ["w1"] }];
  expect(withWorkScreens(items, places, kept([25]), true)).toBe(items as never);
  // Sent back to it in a later turn without the Work's name: that turn has its own.
  expect(withWorkScreens(items, places, kept([25, 615]), true).map((r) => r.id)).toEqual(["u1", "m1", "u2", "m2", `screen:w1:${ms(615)}`]);
});

test("another thread's pictures are not this one's", () => {
  const items = [user("u1", 100), said("m1", 110)];
  expect(withWorkScreens(items, [], kept([5]), true)).toBe(items as never);
  expect(withWorkScreens(items, [], kept([500]), false)).toBe(items as never);
});
