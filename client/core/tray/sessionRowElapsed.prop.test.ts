// Bug ff145a139: a running Session's tray row showed the Session's age (started_at) when the daemon gave no
// running_since. Property: a running row's time is always how long this run has gone on (running_since), and
// nothing without it, whatever the Session's start.
import { expect, test } from "bun:test";
import fc from "fast-check";
import { elapsedShort } from "../sessions/activity";
import type { Worker } from "../sessions/workers";
import { sessionRow } from "./model";

const NOW = Date.parse("2026-11-13T12:00:00Z");

function worker(patch: Partial<Worker>): Worker {
  return {
    key: "s1:w", id: "w", serverId: "s1", serverName: "Desk", serverUrl: "ws://x", name: "w", status: "running",
    cwd: "/home/me/mewla", command: "claude", provider: "claude", summary: "", last_output_lines: [], updated_at: NOW - 60_000, ...patch,
  };
}

test("prop: a running row's time is this run's, never the Session's age", () => {
  fc.assert(
    fc.property(
      fc.integer({ min: 1, max: 30 * 86_400_000 }),
      fc.option(fc.integer({ min: 0, max: 86_400_000 }), { nil: undefined }),
      (age, run) => {
        const startedAt = NOW - age;
        const runningSince = run === undefined ? undefined : NOW - Math.min(run, age);
        const row = sessionRow(worker({ started_at: startedAt, running_since: runningSince }), NOW);
        expect(row.live).toBe(true);
        expect(row.end).toBe(runningSince === undefined ? "" : elapsedShort(runningSince, NOW));
      },
    ),
  );
});
