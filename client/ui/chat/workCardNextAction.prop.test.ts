// Bug 0709afd25: a Work result card showed Brain's next_action (written for Brain, not a person) as its next step.
// Property: whatever next_action a Work event carries, nothing of it reaches the card's model.
import { describe, expect, test } from "nsh/test";
import fc from "fast-check";
import { workCardModel } from "../../core/timeline/workCardModel";

const kinds = ["session.done", "session.failed", "session.needs_input", "session.stale", "session.uncertain", "session.ownership_lost"] as const;
const statuses = ["open", "running", "needs_input", "done", "failed", "cancelled"] as const;
// A token no other field can hold (they are made from other letters), so finding it means next_action leaked.
const token = fc.stringMatching(/^[0-9]{6,12}$/).map((digits) => `NEXT${digits}`);

describe("a Work result card", () => {
  test("prop: never carries Brain's next_action", () => {
    fc.assert(
      fc.property(
        fc.constantFrom(...kinds),
        fc.boolean(),
        fc.option(fc.record({ status: fc.constantFrom(...statuses), unread_result: fc.boolean() }), { nil: undefined }),
        token,
        fc.constantFrom("", "Announce it: ", "  "),
        (kind, unread, current, mark, prefix) => {
          const event = {
            event_id: "e1", kind, work_id: "w1", work_title: "Ship the docs", summary: "Docs are live.", session_id: "s1", session_name: "docs",
            occurred_at: "2026-11-12T11:20:00.000Z", unread, review_state: "resolved", session_state: "finalized", current_result: true,
            next_action: `${prefix}${mark}`,
          };
          const currentWork = current ? { work_id: "w1", revision: 1, title: "Ship the docs", ...current } : undefined;
          const card = workCardModel({ event, currentWork } as never);
          expect(JSON.stringify(card).includes(mark)).toBe(false);
        },
      ),
    );
  });
});
