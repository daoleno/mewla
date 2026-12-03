// Owner 12-03: the Mac's pane said "Nothing here" under "22 running" and All 26 until the app was quit. A picked count
// (New, Needs you) stayed on after its number went to 0 and its button left the title: nothing on screen could show
// or clear it. Property: over any run of snapshots (reconnects, results read, requests answered, projects coming and
// going) and taps on what is on screen, what filters is always a button on screen, and one filter alone never leaves
// the list empty.
import { expect, test } from "bun:test";
import fc from "fast-check";
import type { ConnectionState } from "../transport";
import type { Worker } from "../sessions/workers";
import type { BrainCurrentWork } from "../work/types";
import { countOf, countsShown, filterTray, liveFilter, trayModel, type TrayFilter, type TrayInput, type TrayModel } from "./model";

const NOW = Date.parse("2026-11-12T10:00:00Z");
const PROJECTS = ["Mewla", "data-platform", "Looper"];
const KINDS = ["needs", "fresh", "running"] as const;

type Snapshot = {
  connection: ConnectionState;
  sessions: number;
  devices: number;
  works: { status: "running" | "done"; unread: boolean; project?: string }[];
};

function model(s: Snapshot): TrayModel {
  const workers: Worker[] = Array.from({ length: s.sessions }, (_, i) => ({
    key: `s1:w${i}`, id: `w${i}`, serverId: "s1", serverName: "Desk", serverUrl: "ws://x", name: `w${i}`, status: "running",
    cwd: "/home/me/mewla", command: "claude", provider: "claude", summary: "", last_output_lines: [], updated_at: NOW - 60_000,
  }));
  const currentWork: BrainCurrentWork[] = s.works.map((w, i) => ({
    work_id: `k${i}`, revision: 1, title: `Work ${i}`, status: w.status, unread_result: w.unread,
    ...(w.project ? { shown: { title: `Work ${i}`, line: "", project: w.project, changed_at: new Date(NOW - i * 60_000).toISOString() } } : {}),
  }));
  const input: TrayInput = {
    hasServer: true, computerName: "atlas", connection: s.connection, pairAgain: false, surface: "chat",
    workers, currentWork, devices: Array.from({ length: s.devices }, (_, i) => ({ id: `d${i}`, name: `Phone ${i}` })),
    today: [], alerts: [], opened: {}, now: NOW,
  };
  return trayModel(input);
}

const snapshot: fc.Arbitrary<Snapshot> = fc.record({
  connection: fc.constantFrom<ConnectionState>("connected", "connected", "connected", "connecting", "waiting"),
  sessions: fc.integer({ min: 0, max: 3 }),
  devices: fc.integer({ min: 0, max: 2 }),
  works: fc.array(fc.record({
    status: fc.constantFrom<"running" | "done">("running", "done"),
    unread: fc.boolean(),
    project: fc.option(fc.constantFrom(...PROJECTS), { nil: undefined }),
  }), { maxLength: 8 }),
});

type Step = { snapshot: Snapshot } | { kind: (typeof KINDS)[number] } | { project: string | undefined };
const step: fc.Arbitrary<Step> = fc.oneof(
  snapshot.map((s) => ({ snapshot: s })),
  fc.constantFrom(...KINDS).map((kind) => ({ kind })),
  fc.option(fc.constantFrom(...PROJECTS), { nil: undefined }).map((project) => ({ project })),
);

test("prop: what filters the tray is always a button on screen, and one filter alone never leaves it empty", () => {
  fc.assert(
    fc.property(snapshot, fc.array(step, { maxLength: 30 }), (first, steps) => {
      let m = model(first);
      let filter: TrayFilter = {};
      for (const s of steps) {
        if ("snapshot" in s) m = model(s.snapshot);
        else {
          // Tray.tsx's taps: only a button on screen can be pressed, and a tap builds on the filter as shown.
          const shown = liveFilter(m, filter);
          if ("kind" in s) {
            if (countsShown(m) && countOf(m, s.kind) > 0) filter = { ...shown, kind: shown.kind === s.kind ? undefined : s.kind };
          } else if (m.projects.length && (s.project === undefined || m.projects.some((p) => p.name === s.project))) {
            filter = { ...shown, project: s.project };
          }
        }
        // The list reads the filter as shown even before the pane lets go of a lapsed one.
        const live = liveFilter(m, filter);
        expect(filterTray(m, filter)).toEqual(filterTray(m, live));
        // Tray.tsx's effect: a lapsed filter is let go.
        filter = live;

        expect(liveFilter(m, live)).toBe(live);
        if (live.kind) {
          expect(countsShown(m)).toBe(true);
          expect(countOf(m, live.kind)).toBeGreaterThan(0);
        }
        if (live.project) expect(m.projects.map((p) => p.name)).toContain(live.project);
        const f = filterTray(m, live);
        const listed = f.needs.length + f.fresh.length + f.running.length + f.done.length;
        // "Nothing here" only where two filters on screen meet with nothing in common.
        if (Boolean(live.kind) !== Boolean(live.project)) expect(listed).toBeGreaterThan(0);
      }
    }),
    { numRuns: 500 },
  );
});

test("a filter that still holds is the same object, so the pane's model tick does not write it again", () => {
  const m = model({ connection: "connected", sessions: 2, devices: 1, works: [{ status: "done", unread: true, project: "Mewla" }, { status: "running", unread: false, project: "Looper" }] });
  const picked: TrayFilter = { kind: "fresh", project: "Mewla" };
  expect(liveFilter(m, picked)).toBe(picked);
  // New read: its button goes and its filter with it; the project stays while its chip does.
  const read = model({ connection: "connected", sessions: 2, devices: 1, works: [{ status: "done", unread: false, project: "Mewla" }, { status: "running", unread: false, project: "Looper" }] });
  expect(liveFilter(read, picked)).toEqual({});
  expect(liveFilter(read, { kind: "running", project: "Looper" })).toEqual({ kind: "running" });
});
