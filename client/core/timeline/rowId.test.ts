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

  test("only a Claude reply types out; a Codex, Grok or Pi partial (no stream key) shows as it comes", () => {
    expect(typesOut(timelineRowId(event({ id: "live:msg_1:1", stream_key: "msg_1:1", partial: true })))).toBe(true);
    expect(typesOut(timelineRowId(event({ id: "codex-item-7", partial: true })))).toBe(false);
    expect(typesOut(timelineRowId(event({ id: "grok:turn-2:text", partial: true })))).toBe(false);
    expect(typesOut(timelineRowId(event({ id: "u1", kind: "user_message", role: "user" })))).toBe(false);
  });
});
