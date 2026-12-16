import { describe, expect, test } from "bun:test";
import { sessionMark, sessionStateWord } from "./workerStatusPresentation";

describe("the Session header's state word", () => {
  test("its agent's restart while that is the news, else its status", () => {
    expect(sessionStateWord({ status: "running", relaunch: { state: "restarting", line: "Restarting after a crash" } })).toBe("Restarting");
    expect(sessionStateWord({ status: "done", relaunch: { state: "restarted", line: "Restarted after a crash" } })).toBe("Restarted");
    expect(sessionStateWord({ status: "failed", relaunch: { state: "stopped", line: "Stopped after 3 restarts" } })).toBe("Stopped");
    expect(sessionStateWord({ status: "blocked", relaunch: { state: "waiting", line: "Waiting for Claude Code's provider" } })).toBe("Waiting");
    expect(sessionStateWord({ status: "failed" })).toBe("Failed");
  });
});

describe('sessionMark', () => {
  test('the connection, then the end, then the restart, then the status', () => {
    const running = { status: 'running' as const };
    expect(sessionMark({ connected: false, ended: true, worker: running })).toBe('offline');
    expect(sessionMark({ connected: true, ended: true, worker: running })).toBe('ended');
    expect(sessionMark({ connected: true, ended: false, worker: { status: 'unknown', relaunch: { state: 'restarting' } as never } })).toBe('running');
    expect(sessionMark({ connected: true, ended: false, worker: { status: 'running', relaunch: { state: 'waiting' } as never } })).toBe('waiting');
    expect(sessionMark({ connected: true, ended: false, worker: running })).toBe('running');
    expect(sessionMark({ connected: true, ended: false, worker: { status: 'blocked' } })).toBe('needs');
    expect(sessionMark({ connected: true, ended: false, worker: { status: 'failed' } })).toBe('failed');
    expect(sessionMark({ connected: true, ended: false, worker: { status: 'done' } })).toBe('done');
    expect(sessionMark({ connected: true, ended: false, worker: { status: 'unknown' } })).toBe('idle');
    expect(sessionMark({ connected: true, ended: false, worker: null })).toBe('idle');
  });
});
