import { afterEach, beforeEach, expect, test } from "bun:test";
import { normalizeCodexConversation } from "../conversation/conversation";
import { buildTimeline } from "../timeline/model";
import type { MessageReply } from "../timeline/types";
import { keptEmoji, Reactions, REACTIONS_KEY } from "./reactions";

type Answer = { resolve: (frame: unknown) => void; reject: (error: Error) => void; body: Record<string, any> };

/** The connection as the queue sees it: a state, "connected", and requests answered by hand. */
class Link {
  state = "connected";
  asked: Answer[] = [];
  private heard = new Set<() => void>();
  on = (_: string, heard: () => void) => { this.heard.add(heard); return () => void this.heard.delete(heard); };
  request = (_: string, body: Record<string, any>) => new Promise((resolve, reject) => this.asked.push({ resolve, reject, body }));
  back() { this.state = "connected"; for (const heard of this.heard) heard(); }
}

const kept = new Map<string, string>();
const storage = { getItem: async (key: string) => kept.get(key) ?? null, setItem: async (key: string, value: string) => void kept.set(key, value), removeItem: async (key: string) => void kept.delete(key) };
const piece = (words: string, work?: string): MessageReply => ({ messageId: "m1", from: "brain", words, ...(work ? { work: { id: work, title: work } } : {}) });
const on = (emoji: string, at?: number) => ({ emoji, words: "", ...(at ? { at } : {}) });
const settle = () => new Promise((done) => setTimeout(done, 5));
const open: Reactions[] = [];
const start = (link: Link) => { const it = new Reactions("s1", link as never, storage, () => {}); open.push(it); return it; };
beforeEach(() => kept.clear());
afterEach(() => { for (const it of open.splice(0)) it.close(); });

test("an emoji shows at once and goes bound to its piece; the computer's own word of it takes over", async () => {
  const link = new Link();
  const mine = start(link);
  mine.react(piece("Shall I?", "w1"), "Ready.\nShall I?", "👍");
  expect(mine.on(piece("Shall I?", "w1"), undefined)).toBe("👍");
  expect(mine.on(piece("Shall I?", "w2"), undefined)).toBe("");
  await settle();
  expect(link.asked.map((a) => a.body)).toEqual([{ emoji: "👍", text: "Ready.\nShall I?", work_id: "w1", reply_to: { message_id: "m1", from: "brain", words: "Shall I?" } }]);
  link.asked[0]!.resolve({});
  await settle();
  expect(kept.size).toBe(0);
});

test("on a message still on its way to Brain the badge stays: the thread has no word of it yet", async () => {
  const link = new Link();
  const mine = start(link);
  mine.react(piece("Keep it"), "Keep it", "👍");
  await settle();
  link.asked[0]!.resolve({});
  await settle();
  expect(mine.on(piece("Keep it"), undefined)).toBe("👍");
  // The thread has it: from here on what the computer keeps is shown, another device's change too.
  expect(mine.on(piece("Keep it"), on("👍"))).toBe("👍");
  expect(mine.on(piece("Keep it"), undefined)).toBe("");
});

test("changed or taken back on another device before this chat was drawn again: the computer's word stands", async () => {
  // The thread as the computer sends it when the chat opens or comes back.
  const thread = (emoji: string, at: number) => {
    const events = normalizeCodexConversation({ available: true, events: [{ id: "m1", seq: 1, kind: "assistant_message", role: "assistant", body: "Hi.", timestamp: "2026-12-28T06:00:00Z", reactions: [{ emoji, words: "Hi.", at }] }] as never }).events;
    return keptEmoji((buildTimeline(events) as { reactions?: never }[])[0]!.reactions, piece("Hi."));
  };
  for (const other of ["❤️", ""]) {
    const link = new Link();
    const mine = start(link);
    mine.react(piece("Hi."), "Hi.", "👍");
    await settle();
    link.asked[0]!.resolve({ at: 20 });
    await settle();
    // What was there before the pick is no word of it.
    expect(mine.on(piece("Hi."), thread(other, 10))).toBe("👍");
    expect(mine.on(piece("Hi."), thread(other, 30))).toBe(other);
  }
});

test("put on and taken back before the computer heard of either: another device's emoji shows", async () => {
  const link = new Link();
  link.state = "connecting";
  const mine = start(link);
  mine.react(piece("Hi."), "Hi.", "👍");
  mine.react(piece("Hi."), "Hi.", "");
  await settle();
  link.back();
  await settle();
  link.asked[0]!.resolve({});
  await settle();
  expect(mine.on(piece("Hi."), on("❤️", 30))).toBe("❤️");
});

test("away, only the last one of each piece waits, over a restart, and goes once the computer is back", async () => {
  const away = new Link();
  away.state = "connecting";
  const before = start(away);
  before.react(piece("One"), "One", "👍");
  before.react(piece("Two"), "Two", "🎉");
  before.react(piece("One"), "One", "");
  await settle();
  expect(away.asked).toHaveLength(0);
  before.close();
  const link = new Link();
  link.state = "connecting";
  const after = start(link);
  await settle();
  expect([after.on(piece("One"), on("👍")), after.on(piece("Two"), undefined)]).toEqual(["", "🎉"]);
  link.back();
  for (let n = 0; n < 2; n++) { await settle(); link.asked[n]!.resolve({}); }
  await settle();
  expect(link.asked.map((a) => [a.body.reply_to.words, a.body.emoji])).toEqual([["Two", "🎉"], ["One", ""]]);
  expect(kept.has(REACTIONS_KEY + "s1")).toBe(false);
});

test("a dropped link sends it again, a refusal takes the badge back", async () => {
  const link = new Link();
  const mine = start(link);
  mine.react(piece("One"), "One", "👍");
  await settle();
  link.state = "connecting";
  link.asked[0]!.reject(new Error("Daemon is not connected."));
  await settle();
  expect(mine.on(piece("One"), undefined)).toBe("👍");
  link.back();
  await settle();
  link.asked[1]!.reject(Object.assign(new Error("that is not an emoji"), { code: "brain_react_failed" }));
  await settle();
  expect(mine.on(piece("One"), undefined)).toBe("");
  expect(link.asked).toHaveLength(2);
});

test("the computer's emoji reach the row, on the piece they name", () => {
  const conversation = normalizeCodexConversation({ available: true, events: [{ id: "m1", seq: 1, kind: "assistant_message", role: "assistant", body: "Hi.", timestamp: "2026-12-28T06:00:00Z", reactions: [{ emoji: "👍", words: "Hi.", work_id: "w1" }, { emoji: 3 }, null] }] as never });
  const [row] = buildTimeline(normalizeCodexConversation(conversation).events) as { reactions?: never }[];
  expect(keptEmoji(row!.reactions, piece("Hi.", "w1"))?.emoji).toBe("👍");
  expect(keptEmoji(row!.reactions, piece("Hi."))).toBe(undefined);
});
