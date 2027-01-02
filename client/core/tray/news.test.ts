import { describe, expect, test } from "bun:test";
import { filterTray, scopedTray, trayModel, type TrayInput } from "./model";
import { changesOf, historyRow, rowShows, searchWork } from "./news";
import { workListOf } from "../work/list";
import { outcomeCount } from "../work/judgedProgress";
import type { Worker } from "../sessions/workers";

const now = Date.parse("2026-12-25T07:00:00Z");
const at = new Date(now - 3600_000).toISOString();
const base: TrayInput = { hasServer: true, computerName: "Desk", connection: "connected", pairAgain: false, surface: "chat", workers: [], today: [], alerts: [], now };
const work = {
  needs: [], fresh: [], progress: [{ id: "a", title: "A", project: "One", created_at: at, running_session: "s" }],
  waiting: [{ id: "w", title: "W", project: "One", condition: "After lunch", created_at: "bad", until: at }],
  stuck: [{ id: "b", title: "B", project: "One", at }],
  done: [{ id: "d", title: "D", project: "Two", at }, { id: "old", title: "Old", project: "One", at: "2020-01-01T00:00:00Z" }],
};

describe("Changes", () => {
  test("a dated event is scoped by project and state, independently of chat and the Done shortcut", () => {
    const m = trayModel({ ...base, work });
    const all = changesOf(m, now);
    const one = filterTray(m, { project: "One" });
    const blocked = changesOf(filterTray(m, { project: "One", status: "stuck" }), now);
    expect(all).toHaveLength(3);
    expect(blocked.map((e) => e.kind)).toEqual(["Blocked"]);
    expect(changesOf(one, now).map((e) => e.kind).sort()).toEqual(["Blocked", "New"]);
    expect(one.done.map((row) => row.title)).toEqual(["Old"]);
    expect(searchWork(one, "lunch").waiting[0]?.title).toBe("W");
    expect(changesOf(trayModel({ ...base, work: { ...work, told: { a: ["m"] } } }), now)).toEqual(all);
    expect(changesOf(m, now + 8 * 86_400_000)).toEqual([]);
  });

  test("a new wait shows creation time, even offline, never the recheck or condition", () => {
    const model = trayModel({ ...base, work: { ...work, waiting: [{ ...work.waiting[0]!, title: "A", created_at: at, until: new Date(now + 3600_000).toISOString() }] } });
    const [event] = changesOf(filterTray(model, { status: "waiting" }), now);
    expect(event?.at).toBe(Date.parse(at));
    const row = historyRow(event!, "6:00 AM");
    expect(row.end).toBe("6:00 AM");
    expect([row.condition, row.until, row.where]).toEqual([undefined, undefined, undefined]);
  });

  test("Resumed needs a real run starting after the confirmed answer", () => {
    const events = (running_since: number) => changesOf(trayModel({ ...base, work,
      asks: [{ id: "reply", work_id: "a", question: "What?", places: [], asked_at: at, state: "answered", closed_at: at }],
      workers: [{ id: "s", status: "running", running_since } as Worker],
    }), now).filter((event) => event.kind === "Resumed");
    expect(events(now - 5_000_000)).toEqual([]);
    expect(events(now - 20_000)[0]?.at).toBe(now - 20_000);
  });

  test("a weighted estimate of 90% does not override one completed step out of three", () => {
    const checklist = ["done", "doing", "todo"].map((state, i) => ({ id: String(i), text: state, state, weight: i ? 1 : 20 }));
    const list = workListOf({ work_list: work, current_work: [{ work_id: "a", progress: { stage: "moving", percent: 90, outcomes: checklist } }] });
    const m = trayModel({ ...base, work: list });
    expect(m.progress[0]?.mark).toEqual({ kind: "steps", done: 1, total: 3 });
    expect(changesOf(scopedTray(m, { project: "Gone" }), now)).toEqual([]);
  });

  test("an open question about a closed Work takes precedence over its Done row", () => {
    const ask = { id: "question", work_id: "d", question: "Keep it?", state: "open" as const, places: [], asked_at: at };
    const m = trayModel({ ...base, work, asks: [ask] });
    expect(m.needs[0]?.project).toBe("Two");
    expect(m.done.map((row) => row.key)).toEqual(["work:old"]);
  });

  test("21 in progress: unrelated, idle and returned Sessions cannot inflate two Workers on one thing", () => {
    const workers = Array.from({ length: 21 }, (_, i) => ({ id: String(i), status: i === 3 ? "unknown" : "running", delegated: i % 2 === 0, updated_at: now })) as Worker[];
    const list = workListOf({ work_list: {
      progress: [{ id: "a", thing: "t", works: ["a", "b"], title: "Build", sessions: ["1", "2"] },
        { id: "back", title: "Review" }, { id: "idle", title: "Idle", sessions: ["3"] }],
      fresh: [{ id: "f", section: "waiting", title: "Waiting", at }], told: { a: ["unread"] },
    } }, [], workers, now);
    const m = trayModel({ ...base, workers, work: list });
    expect(m.progress.map((row) => row.key)).toEqual(["thing:t"]);
    expect(m.state.words).toBe("1 in progress");
    expect(m.waiting.map((row) => row.title)).toEqual(["Review", "Idle", "Waiting"]);
    expect(m.done).toEqual([]);
    expect(changesOf(m, now)).toEqual([]);
  });

  test("multiple decisions about one thing stay answerable under a single count", () => {
    const asks = ["a", "b"].map((id) => ({ id, work_id: id, places: [], question: id, state: "open" as const, asked_at: at }));
    const m = trayModel({ ...base, asks, work: { ...work, progress: [{ ...work.progress[0]!, thing: "t", works: ["a", "b"] }] } });
    expect(m.needs.map((r) => r.askId)).toEqual(["a", "b"]);
    expect(m.state.words).toBe("1 needs you");
    expect(m.progress).toEqual([]);
  });

  test("only a well formed checklist can name a denominator", () => {
    const row = { id: "a", text: "Read", state: "done" as const, weight: 1 };
    const p = { stage: "moving" as const, percent: 62 };
    expect(outcomeCount(p)).toBeUndefined();
    expect(outcomeCount({ ...p, outcomes: [row, row] })).toBeUndefined();
    expect(outcomeCount({ ...p, outcomes: [row, { ...row, id: "b", state: "doing" }] })).toEqual({ kind: "steps", done: 1, total: 2 });
  });

  test("a row counts as shown only when all of it is, a point of rounding aside", () => {
    const view = { top: 100, bottom: 500 };
    expect(rowShows({ top: 100, height: 60 }, view)).toBe(true);
    expect(rowShows({ top: 440.6, height: 60 }, view)).toBe(true);
    expect(rowShows({ top: 460, height: 60 }, view)).toBe(false);
    expect(rowShows({ top: 80, height: 60 }, view)).toBe(false);
    expect(rowShows({ top: 700, height: 60 }, view)).toBe(false);
    expect(rowShows({ top: 200, height: 0 }, view)).toBe(false);
  });
});
