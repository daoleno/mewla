import { describe, expect, test } from "bun:test";
import type { Worker } from "../sessions/workers";
import type { BrainCurrentWork } from "../work/types";
import { listTime } from "../sessions/listRow";
import { catState } from "../pets/cat";
import { workWorkerLines } from "../work/workers";
import { backMark, filterTray, projectsOf, requestNamed, requestsOf, stateShortWords, trayModel, type TrayInput } from "./model";
import { workDetailWorkerRow } from "../work/workers";
import { answeredKeys, parseAnsweredRequest } from "../timeline/answered";

const NOW = Date.parse("2026-11-12T10:00:00Z");

function worker(id: string, patch: Partial<Worker> = {}): Worker {
  return {
    key: `s1:${id}`, id, serverId: "s1", serverName: "Desk", serverUrl: "ws://x", name: id, status: "running",
    cwd: "/home/me/mewla", command: "claude", provider: "claude", summary: "", last_output_lines: [], updated_at: NOW - 60_000, ...patch,
  };
}

function work(id: string, patch: Partial<BrainCurrentWork> = {}): BrainCurrentWork {
  return { work_id: id, revision: 1, title: `Work ${id}`, status: "running", unread_result: false, ...patch };
}

function input(patch: Partial<TrayInput> = {}): TrayInput {
  return {
    hasServer: true, computerName: "atlas", connection: "connected", pairAgain: false, surface: "chat",
    workers: [], today: [], alerts: [], opened: {}, now: NOW, ...patch,
  };
}

describe("a Needs you row says what is asked, over whose it is", () => {
  const question = "Which port should the search service listen on in the test setup?";
  const needs = requestsOf({
    workers: [
      worker("w-choice", { name: "search-svc", status: "blocked", prompt: { id: "p1", kind: "choice", provider: "claude", title: "Port", questions: [{ header: "Port", question, options: [{ number: 1, label: "7700" }] }] } }),
      worker("w-allow", { name: "billing", status: "blocked", approvals: [{ id: "ap", kind: "permission", tool: "Bash", summary: "git push", options: [{ id: "once", label: "Allow", scope: "once" }, { id: "deny", label: "Deny", scope: "deny" }] }] }),
      worker("w-failed", { name: "docs", status: "failed", needs_attention: true, summary: "Tests fail" }),
    ],
    brainHost: { id: "host" }, currentWork: [work("k1", { question: "How long is the trial?", shown: { title: "Pricing page" } as never }), work("k2", { title: "play-production", shown: { title: "Play production" } as never })],
    asks: [
      { id: "a1", question: "把这两页转给 Nora\n· https://docs.example.com/a\n· https://docs.example.com/b", todo: true, places: [], asked_at: "", state: "open" },
      { id: "a2", work_id: "k2", question: "Post it?", places: [], asked_at: "", state: "open" },
    ],
    alerts: [{ id: "c1", title: "Dentist" }], triggers: [{ id: "t1", title: "PR heads", ask: "Check keeps failing" }], grants: [{ id: "g1", title: "Screen Recording", reason: "", permission: "screen" }], now: NOW,
  });
  const row = (key: string) => needs.find((request) => request.key.startsWith(key))!;

  test("every kind that asks: the question whole, not its short name nor its list of links", () => {
    expect(row("prompt:w-choice")).toMatchObject({ question });
    expect(row("approval:w-allow")).toMatchObject({ question: "Run git push" });
    expect(row("work:k1")).toMatchObject({ question: "How long is the trial?", source: "Pricing page" });
    expect(row("ask:a1")).toMatchObject({ question: "把这两页转给 Nora", source: "Brain" });
    // Whose it is: the Work by the name its own row has.
    expect(row("ask:a2")).toMatchObject({ question: "Post it?", source: "Play production" });
  });

  test("what has no answer here opens what it needs, and says Open", () => {
    expect(needs.filter((request) => request.opens).map((request) => request.kind).sort()).toEqual(["alert", "attention", "grant", "trigger"]);
    expect(row("attention:w-failed").question).toBeUndefined();
    expect(row("trigger:t1").question).toBeUndefined();
  });

  test("a notification's name finds its row: by its key, by its Session, or Brain's own prompt", () => {
    expect(requestNamed(needs, "ask:a2")?.askId).toBe("a2");
    expect(requestNamed(needs, "session:w-allow")?.kind).toBe("approval");
    expect(requestNamed(needs, "session:gone")).toBeUndefined();
    expect(requestNamed(needs, "brain")).toBeUndefined();
    const host = { id: "host", prompt: { id: "p", kind: "permission", provider: "claude", title: "Run this?", options: [{ number: 1, label: "Yes" }] } } as const;
    expect(requestNamed(requestsOf({ workers: [], brainHost: host as never, alerts: [], now: NOW }), "brain")?.workerId).toBe("host");
  });
});

describe("tray model", () => {
  test("a running Session's row: its words, a live dot and how long it has run; never the terminal's text nor a bare state word", () => {
    const m = trayModel(input({ workers: [
      worker("a", { started_at: NOW - 3 * 3_600_000, running_since: NOW - 12 * 60_000, phase: "working", summary: "⏸ manual mode on · ? for shortcuts", last_output_lines: ["⏸ manual mode on · ? for shortcuts"] }),
      worker("b", { running_since: NOW - 4 * 60_000, phase: "working", summary: "Rerunning the suite" }),
      worker("d", { started_at: NOW - 60 * 60_000, phase: "working", summary: "No run start reported" }),
      worker("c", { status: "unknown", summary: '"$MEWLA_WORKER_PROGRESS_CMD" worker progress', last_output_lines: ['"$MEWLA_WORKER_PROGRESS_CMD" worker progress'] }),
    ] }));
    // Nothing reported but the footer: which agent works where, not "Working" under Running.
    expect(m.running.find((r) => r.key === "session:a")).toMatchObject({ line: "Claude Code · mewla", end: "12m", live: true });
    expect(m.running.find((r) => r.key === "session:b")).toMatchObject({ line: "Rerunning the suite", end: "4m", live: true });
    // A plain Session has no progress mark: the judged one is a Work's (§11 Progress).
    expect(m.running.find((r) => r.key === "session:b")?.mark).toBeUndefined();
    // How long this run has gone on, never the Session's age: with no run start, only the live dot.
    expect(m.running.find((r) => r.key === "session:d")).toMatchObject({ end: "", live: true });
    expect(m.idle[0]).toMatchObject({ key: "session:c", line: "Claude Code · mewla" });
    expect(m.idle[0]!.live).toBeUndefined();
    expect(JSON.stringify(m)).not.toContain("manual mode");
    expect(JSON.stringify(m)).not.toContain("MEWLA_WORKER_PROGRESS");
    // A phase still says something.
    expect(trayModel(input({ workers: [worker("v", { phase: "verifying" })] })).running[0]!.line).toBe("Verifying");
  });

  test("the live daemon's Claude Session: a footer for a summary, status unknown, an id in its name", () => {
    const footer = "⏵⏵ bypass permissions on (shift+tab to cycle)";
    const claude = worker("mh-17b3337d43f38037916f0e5b", { name: "Hello writer (mh-17b3337d43f38037916f0e5b)", status: "unknown", summary: footer, last_output_lines: [footer] });
    const joined = { session_id: claude.id, name: claude.name, provider: "claude", state: "running" as const, summary: footer, live: true, joined_at: "2026-11-12T09:00:00Z", updated_at: "2026-11-12T09:00:00Z" };
    const m = trayModel(input({ workers: [claude], openWork: [{ work_id: "q", title: "Write the hello", status: "open", worker_sessions: [joined] }] }));
    const row = m.running.find((r) => r.key === "work:q")!;
    // Never "Queued" under Running, never the footer: the Worker's agent and project.
    expect(row).toMatchObject({ quiet: true, line: "Claude Code · mewla", tile: { kind: "agent", agent: "claude" } });
    expect(m.state.words).toBe("1 queued");
    expect(JSON.stringify(m)).not.toContain("shift+tab");
    expect(JSON.stringify(m)).not.toContain("(mh-");
    // Without a Session to read, a queued Work says it has not started, not "Queued".
    const bare = trayModel(input({ openWork: [{ work_id: "q", title: "Write the hello", status: "open" }] }));
    expect(bare.running[0]!.line).toBe("Not started yet");
    const waiting = trayModel(input({ openWork: [{ work_id: "w", title: "Ship", status: "waiting", wait_for: "the deploy window" }] }));
    // Brain's wait note is Brain's shorthand: until the judge says what it waits on, the row says it asks nothing.
    expect(waiting.running[0]!.line).toBe("Nothing needed from you");
    // A Session blocked on something unreadable asks "Waiting for you", not its footer.
    const asks = requestsOf({ workers: [{ ...claude, status: "blocked", needs_attention: true }], alerts: [], now: NOW });
    expect(asks[0]).toMatchObject({ title: "Waiting for you", source: "Hello writer" });
  });

  test("a Trigger that needs you is under Needs you by its name, with Open; it counts", () => {
    const m = trayModel(input({ triggers: [{ id: "t1", title: "PR heads", ask: "Check keeps failing" }] }));
    expect(m.needs).toHaveLength(1);
    expect(m.needs[0]).toMatchObject({ kind: "trigger", where: "trigger", source: "PR heads", ask: "Check keeps failing", triggerId: "t1", opens: true });
    expect(m.state.words).toBe("1 needs you");
  });

  test("a Trigger's Work lives on its Trigger row: listed only while Brain handles a firing", () => {
    const idle = trayModel(input({ openWork: [{ work_id: "tw", title: "Trigger: CI on main", status: "open" }], triggerWorkIds: ["tw"] }));
    expect(idle.running).toEqual([]);
    expect(idle.state.words).toBe("All quiet");
    const handling = trayModel(input({ currentWork: [work("tw", { title: "Trigger: CI on main", status: "running" })], triggerWorkIds: ["tw"] }));
    expect(handling.running.map((row) => row.title)).toEqual(["Trigger: CI on main"]);
    // Any other Work is listed as before.
    const other = trayModel(input({ openWork: [{ work_id: "q", title: "Write the hello", status: "open" }], triggerWorkIds: ["tw"] }));
    expect(other.running.map((row) => row.title)).toEqual(["Write the hello"]);
  });

  test("All quiet with nothing running", () => {
    const m = trayModel(input());
    expect(m.state).toMatchObject({ kind: "quiet", words: "All quiet", dot: null, ink: false, chevron: true });
    expect(m.title).toBe("All quiet");
  });

  test("never All quiet while Brain is answering: Working, with the ink mark, until the turn ends", () => {
    // Audit 11-13 (r18-14, duo2-14): the capsule said "All quiet" beside "Working · 2s" in the chat.
    const working = trayModel(input({ brainTurn: true }));
    expect(working.state).toMatchObject({ kind: "working", words: "Working", dot: "ink", ink: true });
    expect(working.title).toBe("Working");
    expect(stateShortWords(working.state)).toBe("Working");
    // Running rows and requests still say what they are; the turn's end is quiet again.
    expect(trayModel(input({ brainTurn: true, workers: [worker("a")] })).state.kind).toBe("running");
    expect(trayModel(input({ brainTurn: false })).state.kind).toBe("quiet");
  });

  test("a collapsed capsule says the count for running and need you, the words otherwise (SPEC §11)", () => {
    expect(stateShortWords({ kind: "running", words: "3 running", dot: "ink", ink: true, chevron: true, count: 3 })).toBe("3");
    expect(stateShortWords({ kind: "needs", words: "2 need you", dot: "seal", ink: true, chevron: true, count: 2 })).toBe("2");
    expect(stateShortWords(trayModel(input()).state)).toBe("All quiet");
    expect(stateShortWords({ kind: "offline", words: "Offline", dot: "ring", ink: false, chevron: true })).toBe("Offline");
    expect(trayModel(input({ workers: [worker("a"), worker("b")] })).state.count).toBe(2);
  });

  test("the count counts rows: a Work and the Session it runs are one row", () => {
    const m = trayModel(input({
      workers: [worker("a"), worker("b"), worker("c", { status: "done" })],
      currentWork: [work("w1", { attempt_session_id: "b" })],
    }));
    expect(m.running.map((r) => r.key)).toEqual(["session:a", "work:w1"]);
    expect(m.state.words).toBe("2 running");
    expect(m.title).toBe(m.state.words);
    // The row opens the Work; the logo of the one Worker that runs it opens that Session (owner 11-19 16:10).
    expect(m.running[1]!.target).toEqual({ open: "work", workId: "w1" });
    expect(m.running[1]!.tileTarget).toEqual({ open: "session", workerId: "b" });
    expect(m.done.map((r) => r.key)).toEqual(["session:c"]);
  });

  test("needs you outranks running; Brain's own prompts count", () => {
    const m = trayModel(input({
      workers: [worker("a"), worker("b", { status: "blocked", prompt: { id: "p1", kind: "permission", provider: "claude", title: "Allow?", request: "git push", options: [{ number: 1, label: "Yes" }, { number: 2, label: "No" }] } })],
      brainHost: { id: "host", prompt: { id: "hp", kind: "permission", provider: "claude", title: "Trust this folder?", options: [{ number: 1, label: "Yes, proceed" }, { number: 2, label: "No, exit" }] } },
    }));
    expect(m.state).toMatchObject({ kind: "needs", words: "2 need you", dot: "seal", ink: true });
    // The headline counts both, as the mock's "12 running, 3 need you"; the control says only what needs you.
    expect(m.title).toBe("1 running, 2 need you");
    expect(m.needs.map((r) => r.key)).toEqual(["prompt:host:hp", "prompt:b:p1"]);
    expect(m.needs[0]!.where).toBe("brain");
    expect(m.needs[1]!.where).toBe("session");
    // The Session asking you is not also a Running row.
    expect(m.running.map((r) => r.key)).toEqual(["session:a"]);
  });

  test("one-tap only for a plain yes/no", () => {
    const plain = requestsOf({ workers: [worker("a", { approvals: [{ id: "x", tool: "Bash", summary: "rm -rf build", options: [{ id: "y", label: "Allow", scope: "once" }, { id: "n", label: "Deny", scope: "deny" }] }] })], alerts: [], now: NOW });
    expect(plain[0]!.oneTap).toEqual({ kind: "approval", workerId: "a", approvalId: "x", optionId: "y" });
    const always = requestsOf({ workers: [worker("a", { approvals: [{ id: "x", options: [{ id: "y", label: "Allow", scope: "once" }, { id: "s", label: "Always allow", scope: "always" }, { id: "n", label: "Deny", scope: "deny" }] }] })], alerts: [], now: NOW });
    expect(always[0]!.oneTap).toBeUndefined();
    const negativeDefault = requestsOf({ workers: [worker("a", { prompt: { id: "p", kind: "permission", provider: "claude", title: "?", options: [{ number: 1, label: "Yes" }, { number: 2, label: "No", selected: true }] } })], alerts: [], now: NOW });
    expect(negativeDefault[0]!.oneTap).toBeUndefined();
    const choice = requestsOf({ workers: [], brainChoice: { callId: "c1", question: "Which branch?" }, alerts: [], now: NOW });
    expect(choice[0]).toMatchObject({ key: "brain-choice:c1", where: "brain", title: "Which branch?" });
    expect(choice[0]!.oneTap).toBeUndefined();
  });

  // A delegated Session's prompt reaches the person in words: no command on the row, and no one-tap there either.
  test("a delegated permission reads as its sentence and is answered on the card", () => {
    const asking = "Asks permission to run a command: Push the release branch.";
    const options = [{ id: "y", label: "Allow", scope: "once" }, { id: "n", label: "Deny", scope: "deny" }];
    const [approval] = requestsOf({ workers: [worker("a", { delegated: true, asking, approvals: [{ id: "x", tool: "Bash", summary: "git push origin main", options }] })], alerts: [], now: NOW });
    expect(approval).toMatchObject({ title: asking, ask: asking, says: asking });
    expect(approval!.oneTap).toBeUndefined();
    const [prompt] = requestsOf({ workers: [worker("b", { delegated: true, asking, prompt: { id: "p", kind: "permission", provider: "claude", title: "Bash command", summary: "git push origin main", options: [{ number: 1, label: "Yes" }, { number: 2, label: "No" }] } })], alerts: [], now: NOW });
    expect(prompt).toMatchObject({ title: asking, ask: asking });
    expect(prompt!.oneTap).toBeUndefined();
  });

  test("a Work with several Workers is one row: Brain's mark, \"N Workers\", Work detail; its live Workers are not rows of their own", () => {
    const joined = (id: string, live: boolean) => ({ session_id: id, name: id, provider: "claude", state: live ? "running" as const : "done" as const, live, joined_at: "2026-11-12T09:00:00Z", updated_at: "2026-11-12T09:00:00Z" });
    const m = trayModel(input({
      workers: [worker("a", { status: "done" }), worker("b"), worker("c")],
      currentWork: [work("w1", { attempt_session_id: "c", worker_sessions: [joined("a", false), joined("b", true), joined("c", true)] })],
    }));
    const row = m.running.find((r) => r.key === "work:w1")!;
    // The line says what its first live Worker does; the end, how long that Worker has worked on it.
    expect(row).toMatchObject({ line: "3 Workers · Claude Code", end: "1h", live: true, tile: { kind: "brain" }, target: { open: "work", workId: "w1" } });
    expect(m.running.map((r) => r.key)).toEqual(["work:w1"]);
    expect(m.state.words).toBe("1 running");
    // A result ends in when it came back, then its check.
    const back = trayModel(input({ currentWork: [work("w2", { status: "done", unread_result: true, updated_at: "2026-11-12T09:30:00Z" })] }));
    expect(back.fresh.find((r) => r.key === "work:w2")).toMatchObject({ end: listTime(Date.parse("2026-11-12T09:30:00Z"), new Date(NOW)), done: true, unread: true });
    // One Worker: the row is that Session's.
    const one = trayModel(input({ workers: [worker("b")], currentWork: [work("w1", { worker_sessions: [joined("b", true)] })] }));
    expect(one.running).toHaveLength(1);
    expect(one.running[0]).toMatchObject({ key: "work:w1", tile: { kind: "agent", agent: "claude" }, target: { open: "work", workId: "w1" }, tileTarget: { open: "session", workerId: "b" } });
  });

  test("a Work reads as the judge wrote it, newest change first, and its project filters the tray", () => {
    const shown = (title: string, line: string, project: string, changed: string) => ({ title, line, project, changed_at: changed });
    const joined = (id: string, live: boolean) => ({ session_id: id, name: id, provider: "claude", state: live ? "running" as const : "done" as const, live, joined_at: "2026-11-12T09:00:00Z", updated_at: "2026-11-12T09:00:00Z" });
    const m = trayModel(input({
      workers: [worker("b"), worker("c")],
      currentWork: [
        work("old", { title: "ZeroGSlack67", worker_sessions: [joined("b", true)], shown: shown("0G MetaMask 预览报错", "第 7 项已修，MetaMask 根因还在查", "0G", "2026-11-12T09:10:00Z") }),
        work("new", { title: "MewlaWorkReclaim", worker_sessions: [joined("c", true)], shown: shown("任务做完自动回收", "原因已查清，修复中", "Mewla", "2026-11-12T09:58:00Z") }),
        work("bare", { title: "DpFocusMag7" }),
        work("done", { status: "done", unread_result: true, shown: shown("0G 许可证改回私有", "已推到 main", "0G", "2026-11-12T09:00:00Z") }),
      ],
    }));
    expect(m.running.map((r) => r.key)).toEqual(["work:new", "work:old", "work:bare"]);
    expect(m.running[0]).toMatchObject({ title: "任务做完自动回收", line: "原因已查清，修复中", end: "2m", project: "Mewla" });
    // Before its first judgment a Work keeps Brain's title: never a blank row.
    expect(m.running[2]!.title).toBe("DpFocusMag7");
    expect(m.fresh.map((r) => r.title)).toEqual(["0G 许可证改回私有"]);
    expect(m.projects).toEqual([{ name: "0G", count: 2 }, { name: "Mewla", count: 1 }]);
    const only0G = filterTray(m, { project: "0G" });
    expect([...only0G.fresh, ...only0G.running].map((r) => r.key)).toEqual(["work:done", "work:old"]);
  });

  test("one project is no filter", () => {
    expect(projectsOf([{ project: "Mewla" }, { project: "Mewla" }, {}])).toEqual([]);
  });

  test("a Work's row carries its judged progress while it runs, waits on Brain or is parked; never while Brain asks the person", () => {
    const moving = { stage: "moving" as const, percent: 43 };
    const m = trayModel(input({
      workers: [worker("b")],
      currentWork: [
        work("w1", { attempt_session_id: "b", progress: moving }),
        // The Worker reported: Brain reads the result, the last stretch.
        work("w2", { status: "waiting", progress: { stage: "last", percent: 99 } }),
        // Brain parked it on something it names: that asks nothing of the person (owner 2026-11-19).
        work("w3", { status: "waiting", wait_for: "The release window", progress: moving }),
        // Brain asks the person.
        work("w4", { question: "Ship it now?", choices: ["Ship", "Wait"], progress: moving }),
        // No judgment yet.
        work("w5"),
      ],
    }));
    const mark = (key: string) => [...m.running, ...m.done].find((r) => r.key === key)?.mark;
    expect(mark("work:w1")).toEqual({ kind: "percent", percent: 45, tone: "moving" });
    expect(mark("work:w2")).toEqual({ kind: "last" });
    expect(mark("work:w3")).toEqual({ kind: "percent", percent: 45, tone: "moving" });
    expect(mark("work:w4")).toBeUndefined();
    expect(mark("work:w5")).toBeUndefined();
    expect(m.running.some((r) => r.key === "work:w4")).toBe(false);
  });

  test("Work detail's Worker is a tray row: its task name without its id (the logo names the agent), what it does or where, \"● 12m\" while it works", () => {
    const footer = "⏵⏵ bypass permissions on (shift+tab to cycle)";
    const id = "mh-17b3337d43f38037916f0e5b";
    const joined = new Date(NOW - 12 * 60_000).toISOString();
    const lines = workWorkerLines([
      { session_id: id, name: `Hello writer (${id})`, provider: "claude", state: "running", summary: footer, live: true, joined_at: joined, updated_at: joined },
      { session_id: "%8", name: "builder", provider: "codex", state: "failed", summary: "Build broke on Windows", live: false, joined_at: joined, ended_at: joined, updated_at: joined },
    ], new Map([[id, worker(id, { name: `Hello writer (${id})`, status: "running", summary: footer })]]), new Date(NOW));
    const [live, failed] = lines.map((line) => workDetailWorkerRow(line, NOW));
    expect(live).toMatchObject({ title: "Hello writer", line: "mewla", end: "12m", live: true, tile: { kind: "agent", agent: "claude" }, target: { open: "session", workerId: id } });
    expect(failed).toMatchObject({ title: "builder", line: "Failed · Build broke on Windows", tile: { kind: "agent", agent: "codex" } });
    expect(failed!.live).toBeUndefined();
    // Under the eyebrow "Work · mewla" the project is not said again.
    expect(workDetailWorkerRow(lines[0]!, NOW, "mewla").line).toBe("");
  });

  test("a delegated Session's request shows in Brain's thread", () => {
    const r = requestsOf({ workers: [worker("a", { delegated: true, needs_attention: true, status: "blocked" })], alerts: [], now: NOW });
    expect(r[0]).toMatchObject({ key: "attention:a", where: "brain", kind: "attention" });
  });

  test("connection states win over counts and dim the lists", () => {
    const offline = trayModel(input({ connection: "waiting", diagnosis: "Relay unreachable · 13:40", workers: [worker("a")] }));
    expect(offline.state).toMatchObject({ kind: "offline", words: "Offline", dot: "ring", ink: false });
    expect(offline.notice).toMatchObject({ kind: "offline", title: "atlas is offline", detail: "Relay unreachable · 13:40" });
    expect(offline.notice!.actions.map((a) => a.id)).toEqual(["try_again", "details"]);
    expect(offline.dimmed).toBe(true);
    expect(trayModel(input({ connection: "connecting" })).state.words).toBe("Connecting…");
    // Connecting with a request known, the count stays in the header (craft V16): it still waits on the person.
    const asking = worker("b", { status: "blocked", needs_attention: true, summary: "Which build command?" });
    expect(trayModel(input({ connection: "connecting", workers: [asking] })).state).toMatchObject({ kind: "connecting", words: "1 needs you", dot: "seal", count: 1 });
    // Down for hours (12-01): it says since when the phone last heard from it.
    const since = trayModel(input({ connection: "waiting", offlineSince: "06:47" }));
    expect(since.state.words).toBe("Offline since 06:47");
    expect(since.notice).toMatchObject({ kind: "offline", title: "atlas has been offline since 06:47", detail: "Can't reach it" });
    const pair = trayModel(input({ connection: "waiting", pairAgain: true }));
    expect(pair.state).toMatchObject({ kind: "pair", words: "Pair again", dot: "seal", chevron: false });
    expect(pair.notice).toMatchObject({ kind: "pair", title: "Device not paired" });
  });

  test("Brain starting and can't start", () => {
    expect(trayModel(input({ surface: "waking" })).state.words).toBe("Starting…");
    const down = trayModel(input({ surface: "host_down", hostProblem: { code: "not_installed", executor: "agent", detail: "agent is not installed on this computer.", suggest_executor: "claude", installed_executors: ["claude"] } }));
    expect(down.state).toMatchObject({ kind: "cant_start", words: "Can't start", dot: "seal" });
    expect(down.notice).toMatchObject({ title: "Brain can't start", detail: "agent is not installed on this computer." });
    expect(down.notice!.actions.map((a) => a.label)).toEqual(["Use claude", "Switch executor"]);
    // Open but not ready (its own sign-in or first-run screen): the agent's words, and its terminal to answer them in.
    const notReady = { code: "not_ready", executor: "claude", detail: "Brain's claude session is open but not ready; Brain continues once it is. It shows: Select login method:", installed_executors: ["codex"] };
    const stuck = trayModel(input({ surface: "host_down", hostProblem: notReady, hostWorkerId: "brain-host" }));
    expect(stuck.notice!.detail).toBe(notReady.detail);
    expect(stuck.notice!.actions).toEqual([{ id: "open_terminal", label: "Open terminal", worker: "brain-host" }, { id: "switch_executor", label: "Switch executor" }]);
    // No Session open: nothing to open.
    expect(trayModel(input({ surface: "host_down", hostProblem: notReady })).notice!.actions.map((a) => a.id)).toEqual(["switch_executor"]);
    // Its own sign-in on its screen (sign_in): "Sign in to Claude Code", Sign in first, no screen quote.
    const signIn = trayModel(input({ surface: "host_down", hostProblem: { ...notReady, sign_in: true }, hostWorkerId: "brain-host" }));
    expect(signIn.notice).toMatchObject({ title: "Sign in to Claude Code", detail: "" });
    expect(signIn.state).toMatchObject({ kind: "cant_start", words: "Sign in" });
    expect(signIn.notice!.actions[0]).toEqual({ id: "open_terminal", label: "Sign in", worker: "brain-host" });
    // No agent on the computer (phone or Mac): the thread offers the installs; the state stays, the notice goes.
    const noAgent = trayModel(input({ surface: "host_down", installsOffered: true, hostProblem: { code: "not_installed", executor: "claude", detail: "claude is not installed", installed_executors: [] } }));
    expect(noAgent.state).toMatchObject({ kind: "cant_start", words: "Can't start" });
    expect(noAgent.notice).toBeNull();
  });

  test("Running is ordered by last opened; queued Work is quiet and not counted", () => {
    const m = trayModel(input({
      workers: [worker("a"), worker("b"), worker("c")],
      opened: { b: NOW - 10, c: NOW - 20 },
      openWork: [{ work_id: "q", title: "Queued", status: "open" }],
    }));
    expect(m.running.slice(0, 3).map((r) => r.key)).toEqual(["session:b", "session:c", "session:a"]);
    expect(m.state.words).toBe("3 running");
  });

  test("only quiet Work under Running: it says so, soft and without a dot, and the cat naps (the header, the tray and the cat agree)", () => {
    const m = trayModel(input({ openWork: [{ work_id: "q", title: "Queued", status: "open" }, { work_id: "w", title: "Waiting", status: "waiting", wait_for: "the deploy window" }] }));
    expect(m.running.map((r) => r.quiet)).toEqual([true, true]);
    // SPEC §1.2 The count: never "All quiet" over a Running section that lists rows.
    expect(m.state).toMatchObject({ kind: "quiet", words: "1 queued, 1 waiting", dot: null, ink: false });
    expect(m.title).toBe("1 queued, 1 waiting");
    const one = trayModel(input({ openWork: [{ work_id: "q", title: "Queued", status: "open" }] }));
    expect([one.state.words, one.title]).toEqual(["1 queued", "1 queued"]);
    expect(m.runningCount).toBe(0);
    const cat = (t: typeof m) => catState({ kind: t.state.kind, starting: false, needs: t.needs.length, brainTurn: false, running: t.runningCount });
    expect(cat(m)).toBe("idle");
    const busy = trayModel(input({ workers: [worker("a")], openWork: [{ work_id: "q", title: "Queued", status: "open" }] }));
    expect(busy.runningCount).toBe(1);
    expect(busy.state.words).toBe("1 running");
    expect(cat(busy)).toBe("delegating");
  });

  test("Today shows the next three; a running item opens its Session", () => {
    const at = (h: number) => Date.parse(`2026-11-12T${String(h).padStart(2, "0")}:00:00Z`);
    const m = trayModel(input({
      today: [
        { id: "past", title: "Standup", time: "8:00", at: at(8), running: false },
        { id: "run", title: "Brief", time: "9:00", at: at(9), running: true, sessionId: "w9" },
        { id: "n1", title: "Lunch", time: "12:00", at: at(12), running: false },
        { id: "n2", title: "Review", time: "15:00", at: at(15), running: false },
        { id: "n3", title: "Gym", time: "18:00", at: at(18), running: false },
      ],
    }));
    expect(m.today.map((r) => r.key)).toEqual(["today:run", "today:n1", "today:n2"]);
    expect(m.today[0]!.target).toEqual({ open: "session", workerId: "w9" });
    // Not "Running": a run whose Session is not listed says when it started.
    expect(m.today[0]!.line).toBe("Started 9:00");
    const listed = trayModel(input({ workers: [worker("w9", { running_since: NOW - 12 * 60_000, phase: "reading", summary: "Reading the news" })], today: [{ id: "run", title: "Brief", time: "9:00", at: at(9), running: true, sessionId: "w9" }] }));
    expect(listed.today[0]).toMatchObject({ line: "Reading the news", end: "12m", live: true });
    expect(m.todayCount).toBe(5);
  });

  test("a Work whose Session asks you is that Needs you row only, not also a row of its own", () => {
    const asking = worker("f", { name: "Fixer", status: "blocked", needs_attention: true, summary: "Which build command?" });
    const m = trayModel(input({
      workers: [asking],
      currentWork: [work("w1", { title: "Fixer", status: "done", unread_result: true, summary: "Ready", attempt_session_id: "f", updated_at: new Date(NOW - 1000).toISOString() })],
    }));
    expect(m.needs.map((r) => r.key)).toEqual(["attention:f"]);
    expect([...m.running, ...m.done].map((r) => r.key)).toEqual([]);
    const answered = trayModel(input({
      workers: [{ ...asking, needs_attention: false }],
      currentWork: [work("w1", { title: "Fixer", status: "done", unread_result: true, summary: "Ready", attempt_session_id: "f", updated_at: new Date(NOW - 1000).toISOString() })],
    }));
    expect(answered.fresh.map((r) => r.key)).toEqual(["work:w1"]);
  });

  test("Done shows the unread result; a Work waiting on a decision is a request", () => {
    const m = trayModel(input({
      currentWork: [
        work("read", { status: "done", unread_result: false, summary: "old", updated_at: new Date(NOW - 1000).toISOString() }),
        work("new", { status: "done", unread_result: true, summary: "fresh result", updated_at: new Date(NOW - 1000).toISOString() }),
        work("ask", { status: "needs_input", question: "Ship it?", choices: ["Yes", "No"], attention_since: new Date(NOW - 1000).toISOString() }),
      ],
    }));
    expect(m.needs.map((r) => r.key)).toContain("work:ask");
    expect(m.needs.find((r) => r.key === "work:ask")).toMatchObject({ where: "work", title: "Ship it?" });
    // A read result has left current Work; the unread one is New's row, with its dot.
    expect(m.fresh[0]).toMatchObject({ key: "work:new", unread: true, done: true, line: "fresh result" });
  });

  test("a request answered here leaves the tray and the count at once", () => {
    const asking = worker("b", { status: "blocked", prompt: { id: "p1", kind: "permission", provider: "claude", title: "Allow?", request: "git push", options: [{ number: 1, label: "Yes" }, { number: 2, label: "No" }] } });
    expect(trayModel(input({ workers: [asking] })).state.words).toBe("1 needs you");
    const m = trayModel(input({ workers: [asking], answered: new Set(["prompt:b:p1"]) }));
    expect(m.needs).toEqual([]);
    expect(m.state.kind).not.toBe("needs");
  });

  // 0.4.28 gate (lane A f25): Claude asked again, word for word, a question answered a moment earlier on another
  // device. Same screen, same prompt id: the tray said "All quiet" and the Session "Blocked" with no card, until a reload.
  test("the same question asked again needs you again", () => {
    const asked = (at: string) => worker("b", { status: "blocked", prompt: { id: "p1", kind: "permission", provider: "claude", title: "Allow?", request: "git push", options: [{ number: 1, label: "Yes" }, { number: 2, label: "No" }], asked_at: at } });
    const record = parseAnsweredRequest({
      id: "prompt:b:p1:1", kind: "permission", session_id: "b", asked: "git push", answer: "Yes", outcome: "approved", by: { kind: "device", device_name: "Web" },
      asked_at: "2026-11-25T02:10:00.123Z", answered_at: "2026-11-25T02:10:04Z", anchor: { prompt_id: "p1" },
    })!;
    const answered = new Set(answeredKeys(record));
    expect(trayModel(input({ workers: [asked("2026-11-25T02:10:00.123Z")], answered })).needs).toEqual([]);
    const again = trayModel(input({ workers: [asked("2026-11-25T02:10:09.456Z")], answered }));
    expect(again.needs.map((r) => r.key)).toEqual([`prompt:b:p1@${Date.parse("2026-11-25T02:10:09.456Z")}`]);
    expect(again.state.words).toBe("1 needs you");
  });

  // 12-15, real Claude: Brain's chat question is one request. The transcript names the tool call and the pane's prompt
  // names the same call, so the two are one row; a second, independent question is another row, however it reads.
  describe("Brain's question is counted once, by the call it names, never by its words", () => {
    const host = (callId: string | undefined, askedAt: string) => ({ id: "host", prompt: { id: "c33833e7d1fd", kind: "choice" as const, provider: "claude", title: "Retry", call_id: callId, asked_at: askedAt, questions: [{ question: "When should it run again?", options: [{ number: 1, label: "Now" }] }] } as never });
    const asked = (callId: string) => ({ callId, question: "When should it run again?" });
    const keys = (rows: { key: string }[]) => rows.map((r) => r.key);

    test("the pane's prompt and the transcript's question of one call: one request, one count", () => {
      const m = trayModel(input({ brainHost: host("toolu_B", "2026-12-15T04:11:59.404Z"), brainChoice: asked("toolu_B") }));
      expect(keys(m.needs)).toEqual(["brain-choice:toolu_B"]);
      expect(m.state.words).toBe("1 needs you");
    });

    test("asked again word for word after it was answered: needs you once, the answered call does not revive", () => {
      const record = parseAnsweredRequest({
        id: "choice:host:toolu_A", kind: "choice", session_id: "host", asked: "When should it run again?", answer: "first", outcome: "answered", by: { kind: "device", device_name: "Web" },
        asked_at: "2026-12-15T04:09:44.045Z", answered_at: "2026-12-15T04:10:20.000Z", anchor: { call_id: "toolu_A" },
      })!;
      const answered = new Set(answeredKeys(record));
      expect(answered.has("brain-choice:toolu_A")).toBe(true);
      // The first call is gone from the screen and the transcript says it is answered: nothing needs you.
      expect(trayModel(input({ answered })).needs).toEqual([]);
      const again = trayModel(input({ brainHost: host("toolu_B", "2026-12-15T04:11:59.404Z"), brainChoice: asked("toolu_B"), answered }));
      expect(keys(again.needs)).toEqual(["brain-choice:toolu_B"]);
      expect(again.state.words).toBe("1 needs you");
    });

    test("two different calls with the same words are two requests: neither is taken for the other", () => {
      const m = trayModel(input({ brainHost: host("toolu_A", "2026-12-15T04:11:59.404Z"), brainChoice: asked("toolu_B") }));
      expect(m.needs).toHaveLength(2);
      expect(m.state.words).toBe("2 need you");
    });

    test("Sessions asking the same words are one request each; answering one leaves the other", () => {
      const asking = (id: string) => worker(id, { status: "blocked", prompt: { id: "p1", kind: "permission", provider: "claude", title: "Allow?", request: "git push", options: [{ number: 1, label: "Yes" }, { number: 2, label: "No" }], asked_at: "2026-12-15T04:11:59.404Z" } });
      const both = trayModel(input({ workers: [asking("a"), asking("b")] }));
      expect(keys(both.needs).sort()).toEqual([`prompt:a:p1@${Date.parse("2026-12-15T04:11:59.404Z")}`, `prompt:b:p1@${Date.parse("2026-12-15T04:11:59.404Z")}`]);
      const answered = new Set([`prompt:a:p1@${Date.parse("2026-12-15T04:11:59.404Z")}`]);
      const left = trayModel(input({ workers: [asking("a"), asking("b")], answered }));
      expect(keys(left.needs)).toEqual([`prompt:b:p1@${Date.parse("2026-12-15T04:11:59.404Z")}`]);
      expect(left.state.words).toBe("1 needs you");
    });
  });

  test("no computer: no state control", () => {
    expect(trayModel(input({ hasServer: false })).state.kind).toBe("none");
  });
});

describe("Back's connection mark (SPEC §1.3)", () => {
  test("offline and connecting are grey, Pair again red; any other state has none", () => {
    expect(backMark("offline")).toEqual({ tone: "grey", label: "Back · Offline" });
    expect(backMark("connecting")).toEqual({ tone: "grey", label: "Back · Connecting" });
    expect(backMark("pair")).toEqual({ tone: "red", label: "Back · Pair again" });
    for (const kind of ["quiet", "running", "needs", "starting", "cant_start", "none"] as const) expect(backMark(kind)).toBeNull();
  });
});

describe("the daemon's run fields (WIRE §7, §9)", () => {
  test("a running Session says the call it started last and how long this run has gone, not since it was created", () => {
    const m = trayModel(input({ workers: [
      worker("r", { started_at: NOW - 26 * 3_600_000, running_since: NOW - 3 * 60_000, activity: "Bash curl -sI https://example.org", summary: "Claude working" }),
    ] }));
    expect(m.running[0]).toMatchObject({ key: "session:r", line: "Bash curl -sI https://example.org", end: "3m", live: true });
  });

  test("a call that comes with its parts reads as the thread's tool row does, not the tool's name glued to its input", () => {
    const m = trayModel(input({ workers: [
      worker("r", { running_since: NOW - 60_000, activity: "Bash ping -c 50 127.0.0.1", activity_tool: "Bash", activity_summary: "ping -c 50 127.0.0.1" }),
      worker("f", { running_since: NOW - 60_000, activity: "Read /etc/hostname", activity_tool: "Read", activity_summary: "/etc/hostname" }),
    ] }));
    expect(m.running.find((r) => r.key === "session:r")!.line).toBe("Run ping -c 50 127.0.0.1");
    expect(m.running.find((r) => r.key === "session:f")!.line).not.toMatch(/^Read \/etc/);
  });

  test("a prompt's tray row is titled with the call the daemon names", () => {
    const prompt = { id: "p1", kind: "permission", provider: "claude", title: "Waiting for Claude permission", tool: "Read", summary: "/etc/hostname",
      request: "Read file\nRead(/etc/hostname)\nDo you want to proceed?", options: [{ number: 1, label: "Yes" }, { number: 2, label: "No" }] } as never;
    expect(requestsOf(input({ workers: [worker("q", { status: "blocked", prompt })] }))[0]).toMatchObject({ kind: "prompt", title: "/etc/hostname" });
  });
});

test("a quiet Work under Running ends in its state in words, never a date (SPEC 1.2, §11 Tray row end)", () => {
  const m = trayModel(input({ openWork: [
    { work_id: "q", title: "Docs", status: "open", updated_at: "2026-11-11T09:00:00Z" },
    { work_id: "w", title: "Deploy", status: "waiting", wait_for: "the deploy window", updated_at: "2026-11-11T09:00:00Z" },
  ] }));
  expect(m.running.find((r) => r.key === "work:q")?.end).toBe("Queued");
  expect(m.running.find((r) => r.key === "work:w")?.end).toBe("Waiting");
  expect(m.running.every((r) => r.live || r.end === "Queued" || r.end === "Waiting")).toBe(true);
});

test("the tray's headline counts what works, not the quiet Work under Running", () => {
  const m = trayModel(input({ workers: [worker("a")], openWork: [{ work_id: "q", title: "Docs", status: "open" }] }));
  expect(m.title).toBe("1 running");
});
