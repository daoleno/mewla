import { describe, expect, test } from "bun:test";
import type { Worker } from "../sessions/workers";
import { computerWorkRow, computerWorkRows, currentWorkOf, decodeSessionWorks, shownWorkerName, workerDestination, type SessionWork } from "./computerWork";

const worker = (over: Partial<Worker>): Worker => ({
  key: "k", id: "rw-5f0c1d2e3a4b6c7d80", serverId: "s1", serverName: "desk", serverUrl: "ws://desk", name: "Harbor · Agent context (rw-5f0c1d2e3a4b6c7d80)",
  status: "done", summary: "a1b2c3d pushed. Proof tests fail 9/10 on the old head, pass 12/12 on the new", last_output_lines: [], computer: "Lab-Mini", computer_id: "1".repeat(64), ...over,
});
const work = (over: Partial<SessionWork>): SessionWork => ({ sessionId: "rw-5f0c1d2e3a4b6c7d80", workId: "w-looper", title: "Harbor · Agent context", status: "done", reviewing: false, label: "Done", ...over });

describe("A Worker's row on its computer's page", () => {
  test("is titled by its Work, else by its name without the id the other computer gave it", () => {
    expect(computerWorkRow(worker({}), work({})).title).toBe("Harbor · Agent context");
    expect(computerWorkRow(worker({}), undefined).title).toBe("Harbor · Agent context");
    // Only that exact id comes off: an id of another Worker, or text like one, stays.
    expect(shownWorkerName({ id: "rw-1", name: "Probe (rw-2)" })).toBe("Probe (rw-2)");
    expect(shownWorkerName({ id: "rw-1", name: "" })).toBe("Worker");
  });

  test("says the Work's state first and its agent's after, never from its summary", () => {
    // The summary says tests fail: the row does not read it. Its Work is what says where it stands.
    // The Work's word is its own page's (core/work/surface.ts): Done, Reviewing, Ready, Waiting.
    expect(computerWorkRow(worker({}), work({ status: "done" }))).toMatchObject({ group: "finished", state: "Done", tone: "ok", workId: "w-looper", live: false, remote: true });
    expect(computerWorkRow(worker({}), work({ status: "waiting", reviewing: true, label: "Reviewing" }))).toMatchObject({ group: "back", state: "Reviewing · agent finished", tone: "off" });
    expect(computerWorkRow(worker({}), work({ status: "waiting", label: "Ready" }))).toMatchObject({ group: "back", state: "Ready · agent finished" });
    // A failed agent on an open Work is not folded away: it stays with what came back, in red.
    expect(computerWorkRow(worker({ status: "failed" }), work({ status: "running", label: "Working" }))).toMatchObject({ group: "back", state: "Working · agent failed", tone: "failed" });
    expect(computerWorkRow(worker({ status: "failed" }), work({ status: "running", label: "Failed" }))).toMatchObject({ group: "failed", state: "Failed · agent failed" });
    expect(computerWorkRow(worker({ status: "failed" }), work({ status: "done", label: "Done" }))).toMatchObject({ group: "finished", state: "Done · agent failed", tone: "ok" });
    expect(computerWorkRow(worker({}), work({ status: "cancelled", label: "Cancelled" }))).toMatchObject({ state: "Cancelled" });
    // The computer said it serves no Work (null); not known yet (undefined) says only what its agent did.
    expect(computerWorkRow(worker({}), null)).toMatchObject({ state: "Ended · no Work", group: "finished" });
    expect(computerWorkRow(worker({}), undefined)).toMatchObject({ state: "Agent finished", group: "finished" });
    expect(computerWorkRow(worker({ status: "failed" }), null)).toMatchObject({ state: "Agent failed · no Work", group: "failed", tone: "failed" });
    expect(computerWorkRow(worker({ status: "failed" }), undefined)).toMatchObject({ state: "Agent failed", group: "failed" });
    expect(computerWorkRow(worker({}), undefined).doing).toBeUndefined();
  });

  test("puts what asks the person first, then what runs, what came back, what failed, and what ended", () => {
    const rows = computerWorkRows([
      worker({ id: "a", status: "done", updated_at: 3 }),
      worker({ id: "b", status: "running", summary: "Writing the replay test\nsecond line", updated_at: 2 }),
      worker({ id: "c", status: "running", approvals: [{ id: "ap", tool: "Bash", options: [{ id: "y", label: "Allow" }] }], updated_at: 1 }),
      worker({ id: "e", status: "blocked", updated_at: 0 }),
      worker({ id: "d", status: "done", updated_at: 4 }),
      worker({ id: "f", status: "done", updated_at: 0 }),
      worker({ id: "g", status: "failed", updated_at: 5 }),
    ], (id) => (id === "d" ? work({ sessionId: "d", workId: "w-d", status: "waiting", label: "Needs you" }) : id === "f" ? work({ sessionId: "f", workId: "w-f", status: "needs_input", label: "Reviewing" }) : null));
    expect(rows.needs.map((r) => [r.sessionId, r.state, r.asks])).toEqual([["d", "Brain asks you", "brain"], ["c", "Its agent asks you", "agent"]]);
    // Blocked is the Worker's word to Brain, not a question for the person.
    expect(rows.working).toMatchObject([{ sessionId: "b", state: "Working", doing: "Writing the replay test", live: true }, { sessionId: "e", state: "Blocked · Brain is on it" }]);
    // A Worker's request (needs_input) is Brain's to resolve: Reviewing, back from the Worker, not a question.
    expect(rows.back.map((r) => [r.sessionId, r.state])).toEqual([["f", "Reviewing · agent finished"]]);
    expect(rows.failed.map((r) => r.sessionId)).toEqual(["g"]);
    expect(rows.finished.map((r) => [r.sessionId, r.state])).toEqual([["a", "Ended · no Work"]]);
  });

  test("one row per Work however many of its Workers ran here: its most pressing one, with how many tried", () => {
    const gate = (sessionId: string) => work({ sessionId, workId: "w-gate", title: "Atlas gate", status: "waiting", label: "Ready" });
    const rows = computerWorkRows([
      worker({ id: "rw-a6", status: "failed", updated_at: 1 }),
      worker({ id: "rw-a4", status: "done", updated_at: 2 }),
      worker({ id: "rw-x", status: "done", updated_at: 3 }),
      worker({ id: "rw-y", status: "done", updated_at: 0 }),
    ], (id) => (id === "rw-a6" || id === "rw-a4" ? gate(id) : id === "rw-x" ? null : undefined));
    expect(rows.back).toMatchObject([{ sessionId: "rw-a4", workId: "w-gate", title: "Atlas gate", state: "Ready · agent finished · 2 attempts", attempts: 2, at: 2 }]);
    // No Work known: each Worker is its own row, never merged by a title.
    expect(rows.finished.map((r) => r.sessionId)).toEqual(["rw-x", "rw-y"]);
    // A Work tried again while its new Worker runs: the row is the running one.
    const running = computerWorkRows([
      worker({ id: "rw-a6", status: "failed", updated_at: 5 }),
      worker({ id: "rw-a7", status: "running", summary: "Rerunning the unit suites", updated_at: 4 }),
    ], (id) => work({ sessionId: id, workId: "w-gate", status: "running", label: "Working" }));
    expect(running.working).toMatchObject([{ sessionId: "rw-a7", state: "Working · 2 attempts", doing: "Rerunning the unit suites", at: 5 }]);
    expect(running.back).toEqual([]);
  });
});

describe("Which Work a Session serves", () => {
  test("Brain's current Work names its Attempt or a Worker that joined it", () => {
    const current = [
      { work_id: "w1", title: "Atlas · release", status: "running" as const, attempt_session_id: "rw-a" },
      { work_id: "w2", title: "Two", shown: { title: "Shown two" }, status: "waiting" as const, attention_state: "reviewing" as const, worker_sessions: [{ session_id: "rw-b" }] },
      { work_id: "w3", title: "Three", status: "waiting" as const, progress_mode: "ready" as const, attempt_session_id: "rw-c" },
    ] as never[];
    expect(currentWorkOf(current, "rw-a")).toMatchObject({ workId: "w1", title: "Atlas · release", status: "running", label: "Working" });
    expect(currentWorkOf(current, "rw-b")).toMatchObject({ workId: "w2", title: "Shown two", reviewing: true, label: "Reviewing" });
    // Its result is ready for the person to accept, as its page says.
    expect(currentWorkOf(current, "rw-c")).toMatchObject({ label: "Ready" });
    expect(currentWorkOf(current, "rw-d")).toBeUndefined();
  });

  test("the computer's answer is read field by field; a row without both ids is skipped", () => {
    expect(decodeSessionWorks({ works: [{ session_id: "rw-a", work_id: "w1", title: "T", status: "done", reviewing: false, updated_at: "2026-12-14T09:00:00Z" }, { session_id: "rw-b" }, null] }))
      .toEqual([{ sessionId: "rw-a", workId: "w1", title: "T", status: "done", reviewing: false, label: "Done", updatedAt: Date.parse("2026-12-14T09:00:00Z") }]);
    expect(decodeSessionWorks({ works: [{ session_id: "rw-a", work_id: "w1", status: "waiting", asks: true }] })[0]!.label).toBe("Needs you");
    expect(decodeSessionWorks({ works: [{ session_id: "rw-a", work_id: "w1", status: "waiting", reviewing: true }] })[0]!.label).toBe("Reviewing");
    // A result not yet with Brain: Ready, as the Work's page says it.
    expect(decodeSessionWorks({ works: [{ session_id: "rw-a", work_id: "w1", status: "waiting", review_queued: true }] })[0]!.label).toBe("Ready");
    expect(decodeSessionWorks({})).toEqual([]);
  });

  test("a tap opens the Work when it is known, else the Session with the reason, never a guess", () => {
    expect(workerDestination("rw-a", work({ workId: "w1" }), "found")).toEqual({ kind: "work", workId: "w1" });
    expect(workerDestination("rw-a", undefined, "none")).toEqual({ kind: "session", sessionId: "rw-a", why: "no_work" });
    expect(workerDestination("rw-a", undefined, "unsupported")).toEqual({ kind: "session", sessionId: "rw-a", why: "old_computer" });
  });
});
