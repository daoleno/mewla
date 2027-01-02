import { describe, expect, test } from "bun:test";
import { filterTray, trayModel, type TrayInput } from "./model";
import { searchWork } from "./search";
import { offlineLabel } from "./workReading";
import { workListOf } from "../work/list";
import { outcomeCount } from "../work/judgedProgress";
import type { Worker } from "../sessions/workers";

const now = Date.parse("2026-12-25T07:00:00Z");
const at = new Date(now - 3600_000).toISOString();
const base: TrayInput = { hasServer: true, computerName: "Desk", connection: "connected", pairAgain: false, surface: "chat", workers: [], today: [], alerts: [], now };
const work = {
  needs: [], fresh: [], progress: [{ id: "a", title: "A", project: "One", running_session: "s" }],
  waiting: [{ id: "w", title: "W", project: "One", condition: "After lunch", until: at }],
  stuck: [{ id: "b", title: "B", project: "One", at }],
  done: [{ id: "d", title: "D", project: "Two", at }, { id: "old", title: "Old", project: "One", at: "2020-01-01T00:00:00Z" }],
};

describe("Work index", () => {
  test("search respects the project and sees a condition regardless of Chat receipts", () => {
    const m = trayModel({ ...base, work: { ...work, told: { a: ["m"] } } });
    const one = filterTray(m, { project: "One" });
    expect(one.done.map((row) => row.title)).toEqual(["Old"]);
    expect(searchWork(one, "lunch").waiting[0]?.title).toBe("W");
    expect(searchWork(filterTray(m, { project: "Two" }), "lunch").waiting).toEqual([]);
    expect(filterTray(m, { project: "One", status: "stuck" }).stuck.map((row) => row.title)).toEqual(["B"]);
  });

  test("a weighted estimate of 90% does not override one completed step out of three", () => {
    const checklist = ["done", "doing", "todo"].map((state, i) => ({ id: String(i), text: state, state, weight: i ? 1 : 20 }));
    const list = workListOf({ work_list: work, current_work: [{ work_id: "a", progress: { stage: "moving", percent: 90, outcomes: checklist } }] });
    const m = trayModel({ ...base, work: list });
    expect(m.progress[0]?.mark).toEqual({ kind: "steps", done: 1, total: 3 });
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

  test("an active part wins over stale group copy and quiet devices are counted by ID", () => {
    const quiet = (id: string, computer_id?: string) => ({ id, computer: "Shared name", computer_id, computer_quiet_since: now - 1000, summary: id, phase: "working", status: "unknown" });
    const workers = [quiet("a", "C1"), quiet("b", "c1"), quiet("c", "c2"), { id: "live", status: "running", updated_at: now, summary: "Long report. ".repeat(25) }] as Worker[];
    const group = { id: "a", thing: "group", title: "Atlas 更新、分批发布", state: "Old", project: "Library", works: ["a", "b", "c", "d"],
      sessions: ["a", "b", "c", "live"], parts: [
        ...["a", "b", "c"].map((id) => ({ id, title: id, section: "waiting", sessions: [id] })),
        { id: "d", title: "Transfer", state: "核对页码", section: "progress", sessions: ["live"] },
      ] };
    const list = workListOf({ work_list: { progress: [group, { id: "other", title: "Other", running_session: "s" }] } }, [], workers, now);
    const model = trayModel({ ...base, workers, work: list });
    const read = model.progress[0]!.reading!;
    expect(read.action).toBe("核对页码");
    expect(read.running).toEqual(["核对页码"]);
    expect(read.offline.map((d) => d.affected)).toEqual([["a", "b"], ["c"]]);
    expect(offlineLabel(read.offline)).toBe("2 offline");
    expect(filterTray(model, { status: "offline" }).progress.map((row) => row.key)).toEqual(["thing:group"]);
    expect(searchWork(model, "更新、分批").progress).toHaveLength(1);
    expect(searchWork(model, "核对页码").progress).toHaveLength(1);
    expect(model.state.words).toBe("2 in progress");
    const unknown = trayModel({ ...base, workers: [quiet("a"), quiet("b")] as Worker[], work: list });
    expect(offlineLabel(unknown.progress[0]!.reading!.offline)).toBe("Offline");
  });

  test("a single Work with several live Sessions keeps the reachable action", () => {
    const workers = [
      { id: "away", status: "running", computer: "Remote", computer_id: "d", computer_quiet_since: now - 2000, phase: "working", summary: "Last report" },
      { id: "near", status: "running", phase: "working", summary: "Verify" },
      { id: "held", status: "running", handed: "waiting", summary: "Queued" },
    ] as Worker[];
    const work = workListOf({ work_list: { progress: [{ id: "m", title: "One", sessions: ["near", "held", "away"], running_session: "away" }] } }, [], workers, now);
    const model = trayModel({ ...base, workers, work });
    expect(model.progress[0]?.reading).toMatchObject({ running: ["Verify"], action: "Verify", offline: [{ affected: ["Last report"] }] });
    expect(model.state.words).toBe("1 in progress");
  });

  test("waiting uses typed evidence on both snapshots and never guesses from a title", () => {
    const until = new Date(now + 3600_000).toISOString();
    const current_work = [
      { attention_reason: "turn_done" }, { wake: { kind: "named", ref: "Printed cover proof", until } }, { wake: { kind: "due_retry", next_attempt_at: until } },
      {}, { snoozed_until: until, question: "Ready?" },
    ].map((fields, i) => ({ ...fields, work_id: String(i), title: "Review tomorrow", status: "waiting", shown: { state: "等待下一步" } }));
    for (const work_list of [undefined, { waiting: current_work.map((w) => ({ id: w.work_id, title: w.title, state: w.shown.state })) }]) {
      const work = workListOf({ current_work, work_list }, [], [], now);
      expect(Object.fromEntries(work.waiting.map((w) => [w.id, w.waitKind]))).toEqual({ 0: "review", 1: "external", 2: "check", 3: "other", 4: "check" });
      expect(work.waiting.filter((w) => w.until === until)).toHaveLength(3);
    }
  });

  test("routine checks never count, even on old servers. Real questions, failures, alerts and the same user title survive", () => {
    const items = ["no-owner:1", "unsorted:2", "note-compaction:3", "t-review:4", "daemon-down:5", "resource-pressure:6", "grant-answers:7", "overdue-waits:8", "trigger", "person"];
    const current_work = items.map((work_id) => ({ work_id, title: "Works with no owner", status: "running", attempt_session_id: "s" }));
    const workers = [{ id: "s", status: "running" }] as Worker[];
    const question = { work_id: "no-owner:q", title: "Question", question: "Continue?", status: "needs_input" };
    const failure = { work_id: "t-review:f", title: "Failed", status: "waiting", attention_reason: "turn_failed" };
    const sent = { progress: current_work.map((w) => ({ id: w.work_id, title: w.title, sessions: ["s"] })),
      needs: [{ id: question.work_id, title: question.title }], stuck: [{ id: failure.work_id, title: failure.title }] };
    for (const work_list of [undefined, sent]) {
      const work = workListOf({ current_work: [...current_work, question, failure], work_list }, ["trigger"], workers, now);
      expect(work.progress.map((w) => w.id)).toEqual(["person"]);
      expect(work.needs.map((w) => w.id)).toEqual([question.work_id]);
      const m = trayModel({ ...base, work, workers, triggers: [{ id: "check", title: "Watch", workId: "trigger", ask: "Failed" }] });
      expect(m.stuck.map((row) => row.title)).toEqual(["Failed", "Watch"]);
      expect(m.state.words).toBe("1 in progress");
    }
  });

  test("a Work-scoped report precedes Session hydration, without reading raw terminal output", () => {
    const work = workListOf({
      current_work: [{ work_id: "a", worker_sessions: [{ session_id: "s", live: true, state: "running", summary: "核对手册" }] }],
      work_list: { progress: [{ id: "a", title: "Manual", running_session: "s", sessions: ["s"] }] },
    });
    const model = trayModel({ ...base, work, workers: [{ id: "s", status: "running", summary: "terminal footer" } as Worker] });
    expect(model.progress[0]?.reading?.action).toBe("核对手册");
  });

  test("filtering maintenance out of a mixed group keeps the real row and its own Session", () => {
    const parts = [{ id: "watch", title: "Watch", trigger: true, section: "progress", running_session: "background" },
      { id: "book", title: "Illustrations", section: "progress", running_session: "work", sessions: ["work"] }];
    const work = workListOf({ work_list: { progress: [{ ...parts[0], thing: "one", works: ["watch", "book"], parts }] } });
    expect(work.progress).toHaveLength(1);
    expect(work.progress[0]).toMatchObject({ id: "book", sessions: ["work"], running_session: "work" });
    expect(trayModel({ ...base, work }).progress[0]?.target).toEqual({ open: "work", workId: "book" });
  });

  test("an unnamed park is not proof of an outside dependency and never shows a routing key", () => {
    const current_work = [
      { work_id: "a", wake: { kind: "named", ref: "operator:a" }, wait_for: "operator:a" },
      { work_id: "b", wake: { kind: "named", ref: "Signed proof" }, wait_for: "Signed proof" },
      { work_id: "c", wake: { kind: "user_input", ref: "brain-thread:c" }, wait_for: "brain-thread:c" },
    ].map((fields) => ({ ...fields, title: "Review", status: "waiting" }));
    const waiting = current_work.map((item) => ({ id: item.work_id, title: item.title, condition: item.work_id === "a" ? item.wait_for : undefined }));
    for (const work_list of [undefined, { waiting }]) {
      const work = workListOf({ work_list, current_work });
      expect(work.waiting.map((item) => [item.waitKind, item.condition])).toEqual([["other", undefined], ["external", "Signed proof"], ["other", undefined]]);
    }
  });
});
