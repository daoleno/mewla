// The table the daemon's rules are held to (daemon/brain/work_list_test.go TestWorkListTable): what it sends for each
// case, the app lists row for row, and its pill counts those rows.
import { describe, expect, test } from "bun:test";
import type { Worker } from "../sessions/workers";
import { placedSurface, sectionOf, workListOf } from "../work/list";
import { brainWorkSurface } from "../work/surface";
import { trayModel } from "./model";
import table from "./testdata/work-list.json";

const NOW = Date.parse(table.now);
type Case = { name: string; works: { work: Record<string, unknown> }[]; workers: { id: string; status: string }[]; asks: never[]; pill: string; list: unknown };

describe("the Work page draws the computer's list", () => {
  for (const c of table.cases as unknown as Case[]) {
    test(c.name, () => {
      const snapshot = { current_work: c.works.map((item) => item.work), asks: c.asks, work_list: c.list };
      const work = workListOf(snapshot);
      const workers = c.workers.map((w) => ({ key: w.id, id: w.id, serverId: "s", serverName: "Desk", serverUrl: "ws://x", name: w.id, status: w.status, cwd: "/w", command: "claude", provider: "claude", summary: "", last_output_lines: [] }) as Worker);
      const m = trayModel({ hasServer: true, computerName: "Desk", connection: "connected", pairAgain: false, surface: "chat", workers, currentWork: snapshot.current_work as never, asks: c.asks, work, today: [], alerts: [], now: NOW });
      expect(m.state.words).toBe(c.pill);
      expect(m.needs).toHaveLength(work.needs.length);
      for (const section of ["progress", "stuck", "waiting"] as const) {
        expect(m[section].map((row) => row.key)).toEqual(work[section].map((row) => (row.thing ? `thing:${row.thing}` : `work:${row.id}`)));
      }
      // Never one Work in two places, nor one more on its page than on the list.
      const ids = [...work.needs, ...work.progress, ...work.stuck, ...work.waiting, ...(work.done ?? [])].flatMap((row) => row.works ?? [row.id]);
      expect(new Set(ids).size).toBe(ids.length);
      const placed = placedSurface(brainWorkSurface(snapshot.current_work as never, [], NOW), work);
      for (const slip of placed.slips) {
        if (sectionOf(work, slip.workId) === "progress") expect(slip.group).not.toBe("waiting");
        if (sectionOf(work, slip.workId) === "waiting") expect(slip.group).not.toBe("running");
      }
    });
  }
});
