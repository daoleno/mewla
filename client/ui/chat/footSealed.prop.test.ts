// Bug af3caf784: two "Approved" lines of a delegated Worker's command (one answered by Brain) stayed above Brain's
// composer for as long as the app ran. Property: from any computer records, a thread's foot shows exactly the five
// newest answers in that thread that a person gave and that are not older than the thread's newest row; never one
// Brain answered, never one the thread has moved past.
import { describe, expect, test } from "nsh/test";
import fc from "fast-check";
import { parseAnsweredRequest, sealedOfAnswered } from "../../core/timeline/answered";
import { footSealed, type RequestThread } from "../../core/timeline/requestCards";

const BASE = Date.UTC(2026, 10, 17, 1, 48, 0);

const record = fc.record({
  session: fc.constantFrom("mh-a", "mh-b"),
  work: fc.boolean(),
  byBrain: fc.boolean(),
  seconds: fc.integer({ min: 0, max: 600 }),
  outcome: fc.constantFrom("approved", "denied"),
});

describe("the answered lines at a thread's foot", () => {
  test("prop: only a person's answers the thread has not moved past, the five newest", () => {
    fc.assert(
      fc.property(
        fc.array(record, { maxLength: 12 }),
        fc.option(fc.integer({ min: 0, max: 600 }), { nil: undefined }),
        fc.constantFrom<RequestThread>({ brain: true }, { workerId: "mh-a" }, { workerId: "mh-b" }),
        (records, newestSeconds, thread) => {
          const wire = records.map((r, index) => ({
            id: `approval:${r.session}:a${index}`, kind: "approval", session_id: r.session, ...(r.work ? { work_id: "w1" } : {}),
            tool: "Bash", summary: `cmd ${index}`, asked: `cmd ${index}`, answer: "Allow", outcome: r.outcome,
            by: r.byBrain ? { kind: "brain", basis: "the brief" } : { kind: "device", device_name: "Mewla Web" },
            answered_at: new Date(BASE + r.seconds * 1000).toISOString(), anchor: { approval_id: `a${index}` },
          }));
          const sealed = wire.map((raw) => sealedOfAnswered(parseAnsweredRequest(raw)!, () => ""));
          const newest = newestSeconds === undefined ? undefined : BASE + newestSeconds * 1000;
          const shown = footSealed(sealed, thread, undefined, newest).map((s) => s.key);
          const expected = records
            .map((r, index) => ({ r, key: `approval:${r.session}:a${index}` }))
            .filter(({ r }) => ("brain" in thread && thread.brain ? r.work : r.session === (thread as { workerId: string }).workerId))
            .filter(({ r }) => !r.byBrain && !(newest !== undefined && newest > BASE + r.seconds * 1000))
            .slice(-5)
            .map(({ key }) => key);
          expect(shown).toEqual(expected);
        },
      ),
    );
  });
});
