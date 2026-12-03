// Bug 76d4fad7b: a Work Brain parked read as asking the person: its card showed Brain's own wait note (`wait_for`)
// and lost its progress mark. Property: for a waiting Work with no question from Brain, whatever its wait note, the
// card never shows that note and draws the same progress mark it would without one.
import { expect, test } from "bun:test";
import fc from "fast-check";
import type { BrainWorkEventKind, BrainWorkResultEvent } from "./brainWorkEvent";
import type { BrainCurrentWork } from "./types";
import { workCardModel } from "./workCardModel";

const event = (kind: BrainWorkEventKind): BrainWorkResultEvent => ({
  event_id: "e1", kind, work_id: "w1", work_title: "Ship the docs", summary: "Docs are live.", session_id: "s1", session_name: "docs",
  occurred_at: "2026-11-12T11:20:00.000Z", unread: true, review_state: "resolved", session_state: "finalized", current_result: true,
});

const note = fc.stringMatching(/^[a-z]{3,10}( [a-z0-9:%-]{1,10}){0,4}$/).map((text) => `WAITNOTE ${text}`);
const progress = fc.option(
  fc.oneof(
    fc.integer({ min: 1, max: 98 }).map((percent) => ({ stage: "moving" as const, percent })),
    fc.constant({ stage: "last" as const, percent: 99 }),
  ),
  { nil: undefined },
);
const kind = fc.constantFrom<BrainWorkEventKind>("session.done", "session.failed", "session.needs_input", "session.stale", "session.uncertain", "session.ownership_lost");

test("prop: a parked Work's card never shows Brain's wait note and keeps its progress mark", () => {
  fc.assert(
    fc.property(note, progress, kind, fc.option(fc.constantFrom("Building", "Docs build"), { nil: undefined }), (waitFor, stage, eventKind, summary) => {
      const work: BrainCurrentWork = { work_id: "w1", revision: 1, title: "Ship the docs", status: "waiting", unread_result: false, progress: stage, summary, wait_for: waitFor };
      const card = workCardModel({ event: event(eventKind), currentWork: work });
      const unparked = workCardModel({ event: event(eventKind), currentWork: { ...work, wait_for: undefined } });
      expect(card.kind).toBe("live");
      expect(card.summary).not.toContain("WAITNOTE");
      expect(card.mark).toEqual(unparked.mark);
    }),
  );
});
