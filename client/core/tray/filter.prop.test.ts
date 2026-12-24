// Owner 12-03: the Mac's pane said "Nothing here" under "22 running" and All 26 until the app was quit. A picked filter
// stayed on after its chip left: nothing on screen could show or clear it. Property: over any run of snapshots
// (reconnects, results read, requests answered, projects coming and going) and taps on what is on screen, what filters
// is always a chip on screen, and the filter alone never leaves the list empty. (12-11: the counts are section labels now,
// not filters; the project chips are the one filter.)
import { expect, test } from "bun:test";
import fc from "fast-check";
import type { ConnectionState } from "../transport";
import type { Worker } from "../sessions/workers";
import type { WorkListRow } from "../work/list";
import { filterTray, liveFilter, trayModel, type TrayFilter, type TrayInput, type TrayModel } from "./model";

const NOW = Date.parse("2026-11-12T10:00:00Z");
const PROJECTS = ["Mewla", "data-platform", "Looper"];

type Snapshot = {
  connection: ConnectionState;
  sessions: number;
  works: { status: "running" | "done"; unread: boolean; project?: string }[];
};

function model(s: Snapshot): TrayModel {
  const workers: Worker[] = Array.from({ length: s.sessions }, (_, i) => ({
    key: `s1:w${i}`, id: `w${i}`, serverId: "s1", serverName: "Desk", serverUrl: "ws://x", name: `w${i}`, status: "running",
    cwd: "/home/me/mewla", command: "claude", provider: "claude", summary: "", last_output_lines: [], updated_at: NOW - 60_000,
  }));
  const rows = (status: "running" | "done") => s.works.flatMap((w, i): WorkListRow[] => (w.status === status && (status === "running" || w.unread) ? [{ id: `k${i}`, title: `Work ${i}`, project: w.project }] : []));
  const input: TrayInput = {
    hasServer: true, computerName: "atlas", connection: s.connection, pairAgain: false, surface: "chat",
    workers, work: { needs: [], fresh: rows("done"), progress: rows("running").filter((_, i) => i % 3 === 0), stuck: rows("running").filter((_, i) => i % 3 === 1), waiting: rows("running").filter((_, i) => i % 3 === 2) },
    today: [], alerts: [], now: NOW,
  };
  return trayModel(input);
}

const snapshot: fc.Arbitrary<Snapshot> = fc.record({
  connection: fc.constantFrom<ConnectionState>("connected", "connected", "connected", "connecting", "waiting"),
  sessions: fc.integer({ min: 0, max: 3 }),
  works: fc.array(fc.record({
    status: fc.constantFrom<"running" | "done">("running", "done"),
    unread: fc.boolean(),
    project: fc.option(fc.constantFrom(...PROJECTS), { nil: undefined }),
  }), { maxLength: 8 }),
});

type Step = { snapshot: Snapshot } | { project: string | undefined };
const step: fc.Arbitrary<Step> = fc.oneof(
  snapshot.map((s) => ({ snapshot: s })),
  fc.option(fc.constantFrom(...PROJECTS), { nil: undefined }).map((project) => ({ project })),
);

test("prop: what filters the tray is always a chip on screen, and it never leaves the list empty", () => {
  fc.assert(
    fc.property(snapshot, fc.array(step, { maxLength: 30 }), (first, steps) => {
      let m = model(first);
      let filter: TrayFilter = {};
      for (const s of steps) {
        if ("snapshot" in s) m = model(s.snapshot);
        else {
          // Tray.tsx's taps: only a button on screen can be pressed, and a tap builds on the filter as shown.
          const shown = liveFilter(m, filter);
          if (m.projects.length && (s.project === undefined || m.projects.includes(s.project))) {
            filter = { ...shown, project: s.project };
          }
        }
        // The list reads the filter as shown even before the pane lets go of a lapsed one.
        const live = liveFilter(m, filter);
        expect(filterTray(m, filter)).toEqual(filterTray(m, live));
        // Tray.tsx's effect: a lapsed filter is let go.
        filter = live;

        expect(liveFilter(m, live)).toBe(live);
        if (live.project) expect(m.projects).toContain(live.project);
        const f = filterTray(m, live);
        const listed = f.needs.length + f.fresh.length + f.progress.length + f.stuck.length + f.waiting.length + f.done.length;
        if (live.project) expect(listed).toBeGreaterThan(0);
      }
    }),
    { numRuns: 500 },
  );
});

test("a filter that still holds is the same object, so the pane's model tick does not write it again", () => {
  const m = model({ connection: "connected", sessions: 2, works: [{ status: "done", unread: true, project: "Mewla" }, { status: "running", unread: false, project: "Looper" }] });
  const picked: TrayFilter = { project: "Mewla" };
  expect(liveFilter(m, picked)).toBe(picked);
  // The project's chip goes (fewer than two projects left): its filter goes with it.
  const one = model({ connection: "connected", sessions: 2, works: [{ status: "done", unread: false, project: "Mewla" }] });
  expect(liveFilter(one, picked)).toEqual({});
});
