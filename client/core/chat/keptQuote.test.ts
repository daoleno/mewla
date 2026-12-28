import { expect, test } from "bun:test";
import { DRAFT_MAX_AGE_MS } from "../conversation/draft";
import type { MessageReply } from "../timeline/types";
import { keepQuote, keptQuote } from "./keptQuote";

const kept = new Map<string, string>();
const storage = { getItem: async (key: string) => kept.get(key) ?? null, setItem: async (key: string, value: string) => void kept.set(key, value), removeItem: async (key: string) => void kept.delete(key) };
const reply: MessageReply = { messageId: "m1", from: "brain", words: "Shall I?", text: "Ready. Shall I?" };

test("a quote is one computer's chat's, for as long as a draft", async () => {
  keepQuote(storage, "s1", "t1", reply, 1_000);
  expect(await keptQuote(storage, "s1", "t1", 2_000)).toEqual(reply);
  expect(await keptQuote(storage, "s1", "t2", 2_000)).toBeNull();
  expect(await keptQuote(storage, "s2", "t1", 2_000)).toBeNull();
  expect(await keptQuote(storage, "s1", "t1", 1_001 + DRAFT_MAX_AGE_MS)).toBeNull();
  keepQuote(storage, "s1", "t1", null);
  expect(kept.size).toBe(0);
  kept.set("mewla:v1:brain_quote:s1", "{");
  expect(await keptQuote(storage, "s1", "t1")).toBeNull();
});
