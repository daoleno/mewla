import { describe, expect, test } from "bun:test";
import type { CodexConversationEvent } from "../conversation/conversation";
import { timelineRowId, typesOut } from "./rowId";

const event = (extra: Partial<CodexConversationEvent>): CodexConversationEvent =>
  ({ id: "e1", seq: 3, kind: "assistant_message", role: "assistant", body: "Hello", ...extra }) as CodexConversationEvent;

describe("a reply's row", () => {
  test("a Claude reply text block is one row by its stream key, live or final", () => {
    expect(timelineRowId(event({ id: "live:msg_1:2", stream_key: "msg_1:2", partial: true }))).toBe("reply:msg_1:2");
    expect(timelineRowId(event({ id: "s:abc", stream_key: "msg_1:2" }))).toBe("reply:msg_1:2");
    expect(timelineRowId(event({ id: "", kind: "user_message" }))).toBe("user_message:3");
  });

  test("a Pi reply text block is one row by its stream key too: the live row and Pi's final row are the same row", () => {
    expect(timelineRowId(event({ id: "live:pi:1776612296307:1", stream_key: "pi:1776612296307:1", partial: true }))).toBe("reply:pi:1776612296307:1");
    expect(timelineRowId(event({ id: "a1-text", stream_key: "pi:1776612296307:1" }))).toBe("reply:pi:1776612296307:1");
  });

  test("a Codex reply is one row by its item id's stream key: the app-server's live row and the rollout's final row", () => {
    expect(timelineRowId(event({ id: "live:codex:msg_9:1", stream_key: "codex:msg_9:1", partial: true }))).toBe("reply:codex:msg_9:1");
    expect(timelineRowId(event({ id: "codex-rollout-12", stream_key: "codex:msg_9:1" }))).toBe("reply:codex:msg_9:1");
    expect(typesOut(timelineRowId(event({ id: "live:codex:msg_9:1", stream_key: "codex:msg_9:1", partial: true })))).toBe(true);
  });

  test("only a keyed reply types out; a keyless Codex or Grok partial shows as it comes", () => {
    expect(typesOut(timelineRowId(event({ id: "live:msg_1:1", stream_key: "msg_1:1", partial: true })))).toBe(true);
    expect(typesOut(timelineRowId(event({ id: "codex-item-7", partial: true })))).toBe(false);
    expect(typesOut(timelineRowId(event({ id: "grok:turn-2:text", partial: true })))).toBe(false);
    expect(typesOut(timelineRowId(event({ id: "u1", kind: "user_message", role: "user" })))).toBe(false);
  });
});
