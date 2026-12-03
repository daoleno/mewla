// Bug 53ae466e5: a Work's Worker read by its name with the daemon's "(mh-…)" Session id, and what it did was its
// terminal's footer (a live row's summary is the daemon reading the screen). Property: a Worker line's name is the
// row's name without exactly that id suffix (any other parenthesis stays); a live Worker never shows a terminal
// footer for what it does, from its row or its Session.
import { expect, test } from "bun:test";
import fc from "fast-check";
import type { Worker } from "../sessions/workers";
import type { WorkWorkerSession } from "./types";
import { workWorkerLines } from "./workers";

const NOW = new Date("2026-11-12T09:10:00Z");

function session(id: string, patch: Partial<Worker>): Worker {
  return {
    key: `s1:${id}`, id, serverId: "s1", serverName: "Desk", serverUrl: "ws://x", name: id, status: "running",
    cwd: "/home/me/mewla", command: "claude", provider: "claude", summary: "", last_output_lines: [], updated_at: NOW.getTime(), ...patch,
  };
}

const base = fc.stringMatching(/^[A-Z][A-Za-z0-9 ]{0,16}[a-z0-9]$/);
const tail = fc.oneof(fc.constant(""), fc.constantFrom(" (macOS)", " (v2)", " (mh)", " (mh-)"));
const hex = fc.stringMatching(/^[0-9a-f]{4,24}$/);
const footer = fc.constantFrom("⏵⏵ bypass permissions on (shift+tab to cycle)", "⏸ manual mode on · ? for shortcuts", "⏵⏵ accept edits on (shift+tab to cycle)", "  ? for shortcuts");

test("prop: a Worker line names it without the (mh-…) id and never reads its terminal footer", () => {
  fc.assert(
    fc.property(base, tail, hex, footer, footer, fc.constantFrom<Worker["status"]>("running", "unknown", "blocked"), (name, rest, id, rowScreen, sessionScreen, status) => {
      const sessionId = `mh-${id}`;
      const row: WorkWorkerSession = { session_id: sessionId, name: `${name}${rest} (${sessionId})`, provider: "claude", state: "running", summary: rowScreen, live: true, joined_at: "2026-11-12T09:00:00Z", updated_at: "2026-11-12T09:00:00Z" };
      const [line] = workWorkerLines([row], new Map([[sessionId, session(sessionId, { name: row.name, status, summary: sessionScreen })]]), NOW);
      expect(line!.name).toBe(`${name}${rest}`);
      expect(line!.summary).not.toMatch(/shift\+tab to cycle|for shortcuts|^[⏵⏸]/u);
    }),
  );
});
