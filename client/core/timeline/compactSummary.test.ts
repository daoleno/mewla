import { describe, expect, test } from "bun:test";
import { buildTimeline } from "./model";
import type { CodexConversationEvent } from "../conversation/conversation";

// The shape the daemon projects for a real Claude /compact (daemon TestClaudeConversationMarksARealCompactionSummaryAsTheProviders):
// the summary is a user_message the provider wrote, origin "provider".
const SUMMARY = `This session is being continued from a previous conversation that ran out of context.\nSummary:\n${"1. Primary Request and Intent: tides.\n".repeat(400)}`;
const event = (id: string, seq: number, kind: CodexConversationEvent["kind"], body: string, origin?: string) =>
  ({ id, seq, kind, body, origin, timestamp: `2026-12-04T16:31:${10 + seq}Z` }) as CodexConversationEvent;

describe("a compaction", () => {
  test("is one status row, never the summary text; the conversation goes on after it", () => {
    const longReply = "A long ordinary answer. ".repeat(300);
    const items = buildTimeline([
      event("u1", 1, "user_message", "Write a note about tides"),
      event("a1", 2, "assistant_message", longReply),
      event("c1", 3, "user_message", SUMMARY, "provider"),
      event("a2", 4, "assistant_message", "Carrying on."),
    ]);
    expect(items.map((item) => item.type)).toEqual(["message", "message", "activity", "message"]);
    expect(items[2]).toMatchObject({ type: "activity", id: "c1", title: "Conversation compacted", statusKey: "done" });
    expect(JSON.stringify(items[2])).not.toContain("Primary Request");
    // Nothing else is hidden: a long ordinary reply keeps its whole text.
    expect(items[1]).toMatchObject({ type: "message", role: "assistant", body: longReply.trim() });
    expect(items[3]).toMatchObject({ type: "message", role: "assistant", body: "Carrying on." });
  });

  test("a Brain row that arrives without its text is the same row", () => {
    const items = buildTimeline([event("c1", 1, "user_message", "", "provider")]);
    expect(items).toHaveLength(1);
    expect(items[0]).toMatchObject({ type: "activity", title: "Conversation compacted" });
  });
});
