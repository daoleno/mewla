import { expect, test } from "bun:test";
import { normalizeCodexConversation } from "../conversation/conversation";
import { buildTimeline } from "./model";

const conversation = (extra: object) => normalizeCodexConversation({ available: true, events: [{ id: "u1", seq: 1, kind: "user_message", role: "user", body: "Yes, tonight.", timestamp: "2026-12-28T06:00:00Z", ...extra }] });

test("the person's bubble keeps the piece it answers, with its Work", () => {
  const [row] = buildTimeline(conversation({ work_id: "w1", title: "Checkout", reply_to: { message_id: "m1", from: "brain", words: "Shall I?" } }).events);
  expect(row).toMatchObject({ body: "Yes, tonight.", work: { id: "w1", title: "Checkout" }, reply: { messageId: "m1", from: "brain", words: "Shall I?", work: { id: "w1", title: "Checkout" } } });
});

test("a computer from before replies sends none: an ordinary message", () => {
  const [row] = buildTimeline(conversation({}).events);
  expect(row).toMatchObject({ body: "Yes, tonight." });
  expect(row).not.toHaveProperty("reply");
  const [odd] = buildTimeline(conversation({ reply_to: { words: "no id" } }).events);
  expect(odd).not.toHaveProperty("reply");
});
