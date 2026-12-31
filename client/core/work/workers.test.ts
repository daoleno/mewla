import { describe, expect, test } from "bun:test";
import type { Worker } from "../sessions/workers";
import type { WorkWorkerSession } from "./types";
import { liveWorkerIds, sameWorkWorkerLines, workDetailWorkerRow, workerName, workProject, workWorkerLines } from "./workers";

const NOW = new Date("2026-11-12T09:10:00Z");

function session(id: string, patch: Partial<Worker> = {}): Worker {
  return {
    key: `s1:${id}`, id, serverId: "s1", serverName: "Desk", serverUrl: "ws://x", name: id, status: "running",
    cwd: "/home/me/mewla", command: "claude", provider: "claude", summary: "", last_output_lines: [], updated_at: NOW.getTime(), ...patch,
  };
}

// WIRE §1's example: the first finished, the second failed, the third is live.
const rows: WorkWorkerSession[] = [
  { session_id: "worker:@a", name: "Planner", executor_id: "claude", provider: "claude", state: "done", summary: "Release plan written", live: false, joined_at: "2026-11-12T09:01:00Z", ended_at: "2026-11-12T09:03:00Z", updated_at: "2026-11-12T09:03:00Z" },
  { session_id: "worker:@b", name: "Builder", executor_id: "codex", provider: "codex", state: "failed", summary: "Build broke on Windows", live: false, joined_at: "2026-11-12T09:04:00Z", ended_at: "2026-11-12T09:06:00Z", updated_at: "2026-11-12T09:06:00Z" },
  { session_id: "worker:@c", name: "Fixer", executor_id: "claude", provider: "claude", state: "running", summary: "Rerunning the Windows build", phase: "verifying", live: true, joined_at: "2026-11-12T09:07:00Z", updated_at: "2026-11-12T09:08:00Z" },
];

describe("the Workers of a Work", () => {
  test("oldest first; finished rows read the snapshot, the live one its Session now", () => {
    const sessions = new Map([["worker:@c", session("worker:@c", { summary: "Windows build green, checking macOS", phase: "reporting" })]]);
    const lines = workWorkerLines(rows, sessions, NOW);
    expect(lines.map((l) => [l.name, l.agent, l.state, l.summary])).toEqual([
      ["Planner", "claude", "done", "Release plan written"],
      ["Builder", "codex", "failed", "Build broke on Windows"],
      ["Fixer", "claude", "running", "Windows build green, checking macOS"],
    ]);
    expect(lines[2]).toMatchObject({ time: "live", openable: true, listed: true });
    expect(lines[0]!.progress).toBeUndefined();
    // One that ended and left the list still opens: its conversation, by the agent it ran (Adam 12-04).
    expect(lines[0]).toMatchObject({ openable: true, listed: false, provider: "claude" });
    expect(lines[0]!.time).not.toBe("live");
    expect(lines.map((l) => l.stateLabel)).toEqual([undefined, "Failed", undefined]);
  });

  test("a Worker whose agent ended says it was restarted, or why not, over its last report", () => {
    const restarted = session("worker:@c", { status: "done", summary: "said hello", phase: "reporting", relaunch: { state: "restarted", line: "Restarted after a crash" } });
    expect(workWorkerLines([rows[2]!], new Map([["worker:@c", restarted]]), NOW)[0]!.summary).toBe("Restarted after a crash");
    // The line says it failed: no "Failed ·" before it.
    const gaveUp = session("worker:@c", { status: "failed", relaunch: { state: "stopped", line: "Stopped after 3 restarts" } });
    expect(workWorkerLines([rows[2]!], new Map([["worker:@c", gaveUp]]), NOW)[0]).toMatchObject({ state: "failed", stateLabel: undefined, summary: "Stopped after 3 restarts" });
    // Started again but its task was not resumed: nothing runs, so no live time.
    const halted = session("worker:@c", { status: "blocked", delegated: true, running_since: "2026-11-12T08:30:00Z", relaunch: { state: "stopped", line: "Task not resumed after a restart" } });
    const line = workWorkerLines([rows[2]!], new Map([["worker:@c", halted]]), NOW)[0]!;
    expect(line).toMatchObject({ state: "blocked", stateLabel: undefined, summary: "Task not resumed after a restart" });
    expect(line.time).not.toBe("live");
    // Held for its provider: nothing runs and nothing is asked, so no running dot and no "Needs you".
    const held = session("worker:@c", { status: "blocked", delegated: true, running_since: "2026-11-12T08:30:00Z", relaunch: { state: "waiting", line: "Waiting for Claude Code's provider" } });
    const waiting = workWorkerLines([rows[2]!], new Map([["worker:@c", held]]), NOW)[0]!;
    expect(waiting).toMatchObject({ state: "waiting", stateLabel: undefined, summary: "Waiting for Claude Code's provider" });
    expect(waiting.time).not.toBe("live");
    expect(workDetailWorkerRow(waiting, NOW.getTime())).toMatchObject({ end: "Waiting", live: undefined, needs: undefined });
  });

  test("a prompt handed to a Worker that said done is never that Done", () => {
    const row = { ...rows[0]!, live: true };
    const at = (patch: Partial<Worker>) => workWorkerLines([row], new Map([["worker:@a", session("worker:@a", { delegated: true, ...patch })]]), NOW)[0]!;
    const waiting = at({ status: "running", handed: "waiting" });
    expect(waiting.state).toBe("waiting");
    expect(workDetailWorkerRow(waiting, NOW.getTime())).toMatchObject({ end: "Waiting", live: undefined, done: undefined });
    const lost = at({ status: "unknown", handed: "not_sent" });
    expect(lost).toMatchObject({ state: "ended", stateLabel: "Not sent" });
    expect(workDetailWorkerRow(lost, NOW.getTime())).toMatchObject({ end: "Not sent", live: undefined, done: undefined });
    expect(workDetailWorkerRow(lost, NOW.getTime()).line).not.toContain("Not sent");
    // Its Session closed over the prompt: the Work's own row says so.
    const closed = workWorkerLines([{ ...rows[0]!, state: "ended", summary: undefined, handed: "not_sent" }], new Map(), NOW)[0]!;
    expect(workDetailWorkerRow(closed, NOW.getTime()).end).toBe("Not sent");
    expect(at({ status: "done" }).state).toBe("done");
  });

  test("a row says in words what is not plain running or done: Needs you, Failed, Ended", () => {
    const states = (["running", "done", "failed", "ended"] as const).map((state) => workWorkerLines([{ ...rows[0]!, state }], new Map(), NOW)[0]!.stateLabel);
    expect(states).toEqual([undefined, undefined, "Failed", "Ended"]);
    // Needs you only on a request the person answers: a prompt on its terminal.
    const asking = session("worker:@c", { status: "blocked", delegated: true, prompt: { id: "p1", kind: "signin", text: "Sign in", link: "https://example.com" } as Worker["prompt"] });
    expect(workWorkerLines([rows[2]!], new Map([["worker:@c", asking]]), NOW)[0]).toMatchObject({ state: "blocked", stateLabel: "Needs you" });
  });

  test("blocked with nothing the person can answer waits on Brain: never Needs you (owner 2026-11-19)", () => {
    // Its own report to Brain (--attention user_input), read live.
    const reported = session("worker:@c", { status: "blocked", delegated: true, attention: "user_input" } as Partial<Worker>);
    expect(workWorkerLines([rows[2]!], new Map([["worker:@c", reported]]), NOW)[0]!.state).toBe("running");
    // The list does not have its Session: live it still works for the Work; finished it has ended.
    expect(workWorkerLines([{ ...rows[2]!, state: "blocked" }], new Map(), NOW)[0]!.state).toBe("running");
    expect(workWorkerLines([{ ...rows[0]!, state: "blocked" }], new Map(), NOW)[0]!).toMatchObject({ state: "ended", stateLabel: "Ended" });
  });

  test("a live Session that settled reads its settled state; a Worker without a recorded name shows its executor, else Worker", () => {
    const sessions = new Map([["worker:@c", session("worker:@c", { status: "done" })]]);
    expect(workWorkerLines(rows, sessions, NOW)[2]).toMatchObject({ state: "done", time: expect.any(String) });
    const nameless = workWorkerLines([{ ...rows[1]!, name: undefined }, { ...rows[1]!, name: undefined, executor_id: undefined, provider: undefined }], new Map(), NOW);
    expect(nameless.map((l) => [l.name, l.agent])).toEqual([["codex", "codex"], ["Worker", "terminal"]]);
  });

  test("a name never shows the Session id the daemon appends; another parenthesis stays", () => {
    expect(workerName("Hello writer (mh-17b3337d43f38037916f0e5b)")).toBe("Hello writer");
    expect(workerName("Fix (macOS)")).toBe("Fix (macOS)");
    const live = { ...rows[2]!, session_id: "mh-17b3337d43f38037916f0e5b", name: "Hello writer (mh-17b3337d43f38037916f0e5b)" };
    expect(workWorkerLines([live], new Map(), NOW)[0]!.name).toBe("Hello writer");
  });

  test("what a live Worker does is never its terminal's footer", () => {
    const footer = "⏵⏵ bypass permissions on (shift+tab to cycle)";
    const live = { ...rows[2]!, summary: footer, phase: undefined };
    // The list has its Session, which reported nothing yet: nothing, not its state's bare word (the row's dot says it).
    const followed = workWorkerLines([live], new Map([["worker:@c", session("worker:@c", { summary: footer, last_output_lines: [footer] })]]), NOW)[0]!;
    expect(followed.summary).toBe("");
    // The list lacks it, and it reported no phase: nothing rather than the screen.
    expect(workWorkerLines([live], new Map(), NOW)[0]!.summary).toBe("");
    const manual = { ...live, summary: "⏸ manual mode on · ? for shortcuts" };
    expect(JSON.stringify(workWorkerLines([manual], new Map([["worker:@c", session("worker:@c", { summary: manual.summary })]]), NOW))).not.toContain("manual mode");
  });

  test("only live Workers fold into the Work's row", () => {
    expect(liveWorkerIds(rows)).toEqual(["worker:@c"]);
    expect(liveWorkerIds(undefined)).toEqual([]);
  });
});

describe("the project a Work is about", () => {
  test("its live Session's, else the first Worker the list still has, else none", () => {
    const sessions = new Map([["worker:@c", session("worker:@c", { cwd: "/home/me/atlas-docs/" })]]);
    const lines = workWorkerLines(rows, sessions, NOW);
    expect(lines.map((l) => l.project)).toEqual([undefined, undefined, "atlas-docs"]);
    expect(workProject("perpetuo", lines)).toBe("perpetuo");
    expect(workProject(undefined, lines)).toBe("atlas-docs");
    expect(workProject(undefined, workWorkerLines(rows, new Map(), NOW))).toBeUndefined();
  });
});

describe("a Work card's lines are news only when they say something else", () => {
  const live = () => new Map([["worker:@c", session("worker:@c", { summary: "Windows build green", phase: "reporting" })]]);
  test("another Session of the computer changing leaves the card's lines equal", () => {
    const before = workWorkerLines(rows, live(), NOW);
    const others = live();
    others.set("worker:@z", session("worker:@z", { summary: "Unrelated work", phase: "working" }));
    expect(sameWorkWorkerLines(before, workWorkerLines(rows, others, NOW))).toBe(true);
  });
  test("its own live Session's report changing is news", () => {
    const before = workWorkerLines(rows, live(), NOW);
    const after = workWorkerLines(rows, new Map([["worker:@c", session("worker:@c", { summary: "macOS green too", phase: "reporting" })]]), NOW);
    expect(sameWorkWorkerLines(before, after)).toBe(false);
    expect(sameWorkWorkerLines(before, before.slice(0, 2))).toBe(false);
  });
});

describe("where a Work's Worker runs", () => {
  test("a Worker on another computer carries that computer to its row, away while it is not heard from; a local one none", () => {
    const MINI = "0D3E".padEnd(64, "c");
    const remote = session("rw-0123456789abcdef01", { computer: "Acelabs-Mac-Mini", computer_id: MINI });
    const [line] = workWorkerLines([{ ...rows[2]!, session_id: "rw-0123456789abcdef01" }], new Map([["rw-0123456789abcdef01", remote]]), NOW);
    expect(line!.where).toEqual({ name: "Acelabs-Mac-Mini", daemonId: MINI.toLowerCase(), away: false });
    expect(workDetailWorkerRow(line!, NOW.getTime()).where).toEqual(line!.where);
    const quiet = session("rw-0123456789abcdef01", { computer: "Acelabs-Mac-Mini", computer_id: MINI, computer_quiet_since: NOW.getTime() - 60_000 });
    expect(workWorkerLines([{ ...rows[2]!, session_id: "rw-0123456789abcdef01" }], new Map([["rw-0123456789abcdef01", quiet]]), NOW)[0]!.where?.away).toBe(true);
    expect(workWorkerLines(rows, new Map([["worker:@c", session("worker:@c")]]), NOW).every((l) => l.where === undefined)).toBe(true);
  });
});
