import { describe, expect, test } from "bun:test";
import { workResult } from "./result";
import type { WorkThreadItem } from "./thread";

const item = (id: string, kind: WorkThreadItem["kind"], at: string, over: Partial<WorkThreadItem> = {}): WorkThreadItem => ({ id, kind, at, ...over });

describe("A Work's first screen before outcomes", () => {
  test("shows each Worker's latest report, newest first: a Work that changed Workers shows both", () => {
    const view = workResult([
      item("d1", "dispatch", "2026-12-01T10:00:00Z", { session_id: "a", text: "the brief" }),
      item("r1", "worker", "2026-12-01T10:10:00Z", { session_id: "a", state: "failed", text: "stopped" }),
      item("d2", "dispatch", "2026-12-01T10:20:00Z", { session_id: "b" }),
      item("r2", "worker", "2026-12-01T10:30:00Z", { session_id: "b", state: "done", text: "first try" }),
      item("r3", "worker", "2026-12-01T10:40:00Z", { session_id: "b", state: "done", text: "ran it again" }),
      item("q", "brain", "2026-12-01T10:50:00Z", { text: "looks right" }),
    ], [{ sessionId: "a", name: "gate", state: "failed" }, { sessionId: "b", name: "gate-2", state: "done" }]);
    expect(view.reports.map((r) => r.id)).toEqual(["r3", "r1"]);
    expect(view.silent).toEqual([]);
  });

  test("names the Workers that ended without a report; one still running is not silent", () => {
    const view = workResult([], [{ sessionId: "a", name: "gate", state: "ended" }, { sessionId: "b", name: "probe", state: "running" }, { sessionId: "c", name: "fixer", state: "failed" }]);
    expect(view.reports).toEqual([]);
    expect(view.silent).toEqual(["gate", "fixer"]);
  });
});
