import { describe, expect, test } from "bun:test";
import type { Worker } from "../sessions/workers";
import { computerWorkCounts, currentWorkOf, decodeSessionWorks, workersOn, type SessionWork } from "./computerWork";

const MINI = "1".repeat(64);
const worker = (over: Partial<Worker>): Worker => ({
  key: "k", id: "rw-a", serverId: "s1", serverName: "desk", serverUrl: "ws://desk", name: "gate", status: "running", summary: "", last_output_lines: [], delegated: true, ...over,
});
const work = (over: Partial<SessionWork>): SessionWork => ({ sessionId: "rw-a", workId: "w1", title: "Atlas gate", asks: false, ...over });
const ask = { id: "ap", tool: "Bash", options: [{ id: "y", label: "Allow" }] };

describe("How much of Brain's Work is on a computer", () => {
  test("what runs is counted, what ended is not", () => {
    expect(computerWorkCounts([
      worker({ id: "a", status: "running" }),
      // Blocked is the Worker's word to Brain, not a question for the person; not heard from is not ended.
      worker({ id: "b", status: "blocked" }),
      worker({ id: "c", status: "unknown" }),
      worker({ id: "d", status: "done" }),
      worker({ id: "e", status: "failed" }),
    ], () => undefined)).toEqual({ needs: 0, working: 3 });
    expect(computerWorkCounts([], () => undefined)).toEqual({ needs: 0, working: 0 });
  });

  test("one that asks the person (Brain about its Work, or its agent) is counted as asking, not as running", () => {
    expect(computerWorkCounts([
      worker({ id: "a", approvals: [ask] }),
      worker({ id: "b", status: "done" }),
      worker({ id: "c" }),
    ], (id) => (id === "b" ? work({ sessionId: "b", workId: "w-b", asks: true }) : undefined))).toEqual({ needs: 2, working: 1 });
  });

  test("one per Work, however many of its Workers are there; a Work that asks is not also running", () => {
    const same = (id: string) => work({ sessionId: id });
    expect(computerWorkCounts([worker({ id: "a" }), worker({ id: "b" })], same)).toEqual({ needs: 0, working: 1 });
    expect(computerWorkCounts([worker({ id: "a" }), worker({ id: "b", approvals: [ask] })], same)).toEqual({ needs: 1, working: 0 });
  });

  test("a computer's Workers: Brain's that run on it, or for the computer in use the delegated ones that run here", () => {
    const all = [
      worker({ id: "here" }),
      worker({ id: "own", delegated: false }),
      worker({ id: "lent", lent_to: "Desk" }),
      worker({ id: "there", computer: "Lab-Mini", computer_id: MINI.toUpperCase() }),
    ];
    expect(workersOn(all, { reach: "current", key: "a".repeat(64) }).map((w) => w.id)).toEqual(["here"]);
    expect(workersOn(all, { reach: "via", key: MINI }).map((w) => w.id)).toEqual(["there"]);
  });
});

describe("Which Work a Session serves", () => {
  test("Brain's current Work names its Attempt or a Worker that joined it", () => {
    const current = [
      { work_id: "w1", title: "Atlas · release", status: "running" as const, attempt_session_id: "rw-a" },
      { work_id: "w2", title: "Two", shown: { title: "Shown two" }, status: "waiting" as const, attention_state: "reviewing" as const, worker_sessions: [{ session_id: "rw-b" }] },
    ] as never[];
    expect(currentWorkOf(current, "rw-a")).toMatchObject({ workId: "w1", title: "Atlas · release", asks: false });
    expect(currentWorkOf(current, "rw-b")).toMatchObject({ workId: "w2", title: "Shown two" });
    expect(currentWorkOf(current, "rw-d")).toBeUndefined();
  });

  test("the computer's answer is read field by field; a row without both ids is skipped", () => {
    expect(decodeSessionWorks({ works: [{ session_id: "rw-a", work_id: "w1", title: " T ", status: "done", asks: true, refused_by: "Mini" }, { session_id: "rw-b" }, null] }))
      .toEqual([{ sessionId: "rw-a", workId: "w1", title: "T", asks: false, refusedBy: "Mini" }]);
    // An ended Work asks nothing.
    expect(decodeSessionWorks({ works: [{ session_id: "rw-a", work_id: "w1", status: "waiting", asks: true }] })[0]!.asks).toBe(true);
    expect(decodeSessionWorks({})).toEqual([]);
  });
});
