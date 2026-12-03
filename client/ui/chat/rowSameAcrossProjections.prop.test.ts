// Bug b0da188ef: every Brain snapshot drew Brain's whole thread anew (the page flashed, a thread read back up jumped
// to its end): rows were compared by their callbacks' identity, and each projection makes new closures.
// Property: two projections of the same row (fresh closures, the same ones present) are semantically equal; a row
// that gains or loses an action is not.
import { describe, expect, test } from "nsh/test";
import fc from "fast-check";
import { timelineItemsSemanticEqual } from "../../core/timeline/timelineItemsSemanticEqual";
import type { TimelineItem } from "../../core/timeline/types";

type Shape =
  | { type: "message"; id: string; body: string; role: "user" | "assistant"; pending: boolean; retry: boolean; discard: boolean }
  | { type: "brain-work-event"; id: string; kind: string; summary: string; unread: boolean; press: boolean };

const shape: fc.Arbitrary<Shape> = fc.oneof(
  fc.record({
    type: fc.constant("message" as const), id: fc.string({ minLength: 1, maxLength: 8 }), body: fc.string({ maxLength: 40 }),
    role: fc.constantFrom("user" as const, "assistant" as const), pending: fc.boolean(), retry: fc.boolean(), discard: fc.boolean(),
  }),
  fc.record({
    type: fc.constant("brain-work-event" as const), id: fc.string({ minLength: 1, maxLength: 8 }),
    kind: fc.constantFrom("session.done", "session.failed", "session.needs_input"), summary: fc.string({ maxLength: 40 }), unread: fc.boolean(), press: fc.boolean(),
  }),
);

/** One projection of the row: every call makes its closures anew, as the timeline's projection does. */
function project(s: Shape): TimelineItem {
  const timestamp = "2026-11-13T09:00:00.000Z";
  if (s.type === "message") {
    return {
      type: "message", id: s.id, role: s.role, timestamp, body: s.body, pending: s.pending, attachments: [],
      ...(s.retry ? { onRetryPending: () => s.id } : {}),
      ...(s.discard ? { onDiscardPending: () => s.id } : {}),
    } as TimelineItem;
  }
  const event = {
    event_id: `e-${s.id}`, kind: s.kind, work_id: "w1", work_title: "Ship the docs", summary: s.summary, session_id: "s1", session_name: "docs",
    occurred_at: timestamp, unread: s.unread, review_state: "resolved", session_state: "finalized", current_result: true,
  };
  return {
    type: "brain-work-event", id: s.id, timestamp, event, events: [event],
    ...(s.press ? { onPress: () => s.id } : {}),
  } as unknown as TimelineItem;
}

describe("a timeline row across projections", () => {
  test("prop: fresh closures alone never make a row new", () => {
    fc.assert(fc.property(shape, (s) => {
      expect(timelineItemsSemanticEqual(project(s), project(s))).toBe(true);
    }));
  });

  test("prop: a row that gains or loses an action is new", () => {
    fc.assert(fc.property(shape, (s) => {
      const other: Shape = s.type === "message" ? { ...s, retry: !s.retry } : { ...s, press: !s.press };
      expect(timelineItemsSemanticEqual(project(s), project(other))).toBe(false);
    }));
  });
});
