import { describe, expect, test } from "bun:test";
import { offeredSuggestion } from "./suggestion";
import { initialInterfaceChatThreadState, interfaceChatThreadReducer, type InterfaceChatThreadState } from "./thread";
import type { CodexConversationEvent } from "./conversation";

const said = (kind: "user_message" | "assistant_message", seq: number, origin?: string): CodexConversationEvent => ({ id: `e${seq}`, seq, kind, body: "x", ...(origin ? { origin } : {}) });

function thread(events: CodexConversationEvent[], running = false): InterfaceChatThreadState {
  const state = initialInterfaceChatThreadState("server::session");
  const activity = { id: "turn", status: running ? ("running" as const) : ("completed" as const), started_at: "2026-01-02T03:04:05Z" };
  return { ...state, suggestion: "run the tests", conversation: { available: true, events, activity } };
}

const replied = [said("user_message", 1), said("assistant_message", 2)];

describe("offeredSuggestion", () => {
  test("offers it once the reply is in", () => {
    expect(offeredSuggestion(thread(replied), false)).toBe("run the tests");
    expect(offeredSuggestion(thread([...replied, said("user_message", 3, "provider")]), false)).toBe("run the tests");
  });

  test("not while a reply streams", () => {
    expect(offeredSuggestion(thread(replied, true), false)).toBe("");
  });

  test("not from a send until its reply", () => {
    expect(offeredSuggestion(thread([...replied, said("user_message", 3)]), false)).toBe("");
    const sent = interfaceChatThreadReducer(thread(replied), {
      type: "add_pending_user_message",
      message: { id: "p1", createdAt: "2026-01-02T03:04:05Z", body: "go", sentText: "go", attachments: [], lifecycle: "pending", dispatchRequestId: "r1" },
    });
    expect(sent.suggestion).toBe("");
    expect(offeredSuggestion({ ...sent, suggestion: "run the tests" }, false)).toBe("");
  });

  test("not while the person has something to act on", () => {
    expect(offeredSuggestion(thread(replied), true)).toBe("");
  });

  test("a stream that starts again forgets it, and takes the new one only", () => {
    const again = interfaceChatThreadReducer(thread(replied), { type: "stream_start", generation: 2 });
    expect(again.suggestion).toBe("");
    expect(interfaceChatThreadReducer(again, { type: "suggestion", suggestion: "old", generation: 1 }).suggestion).toBe("");
    expect(interfaceChatThreadReducer(again, { type: "suggestion", suggestion: "new", generation: 2 }).suggestion).toBe("new");
  });
});
