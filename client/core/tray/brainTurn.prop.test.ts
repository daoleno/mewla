// Bug e1cc4136f: the state control said "All quiet" through a Brain turn when nothing else ran. Property: on a
// connected computer with nothing that needs the person, the control says Working (with the ink mark) exactly while
// Brain's turn runs and nothing else does; a running Session's count still leads; with no turn it is never "Working".
import { expect, test } from "bun:test";
import fc from "fast-check";
import type { Worker } from "../sessions/workers";
import { trayModel, type TrayInput } from "./model";

const NOW = Date.parse("2026-11-14T12:00:00Z");

function worker(id: string, status: Worker["status"]): Worker {
  return {
    key: `s1:${id}`, id, serverId: "s1", serverName: "Desk", serverUrl: "ws://x", name: id, status,
    cwd: "/home/me/mewla", command: "claude", provider: "claude", summary: "", last_output_lines: [], updated_at: NOW - 60_000,
  };
}

function input(patch: Partial<TrayInput>): TrayInput {
  return { hasServer: true, computerName: "atlas", connection: "connected", pairAgain: false, surface: "chat", workers: [], today: [], alerts: [], opened: {}, now: NOW, ...patch };
}

test("prop: Brain's turn reads as Working, never All quiet, until something else runs", () => {
  fc.assert(
    fc.property(fc.array(fc.constantFrom<Worker["status"]>("running", "done", "failed", "unknown"), { maxLength: 4 }), fc.boolean(), (statuses, brainTurn) => {
      const workers = statuses.map((status, index) => worker(`w${index}`, status));
      const model = trayModel(input({ workers, brainTurn }));
      if (model.runningCount > 0) {
        expect(model.state.kind).toBe("running");
      } else if (brainTurn) {
        expect(model.state.kind).toBe("working");
        expect(model.state.words).toBe("Working");
        expect(model.state.ink).toBe(true);
      } else {
        expect(model.state.kind).toBe("quiet");
      }
    }),
  );
});
