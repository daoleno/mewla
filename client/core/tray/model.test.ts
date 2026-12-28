import { describe, expect, test } from "bun:test";
import type { Worker } from "../sessions/workers";
import type { BrainCurrentWork } from "../work/types";
import { listTime } from "../sessions/listRow";
import { catState } from "../pets/cat";
import { workListOf, type WorkList } from "../work/list";
import { workWorkerLines } from "../work/workers";
import { backMark, filterTray, projectsOf, requestNamed, requestsOf, sessionRow, trayModel, workMark, type StateControlModel, type TrayInput } from "./model";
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
    workers: [], today: [], alerts: [], now: NOW, ...patch,
  };
}

/** The computer's list with these rows; the rest empty. */
function list(sections: Partial<WorkList>): WorkList {
  return { needs: [], fresh: [], progress: [], stuck: [], waiting: [], ...sections };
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
    expect(row("ask:a1")).toMatchObject({ question: "把这两页转给 Nora", source: "Brain", todo: true });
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
  test("a Session you started is one line under In progress; at rest it is in All Sessions, ended under Done", () => {
    const footer = "⏵⏵ bypass permissions on (shift+tab to cycle)";
    const m = trayModel(input({ workers: [
      worker("a", { running_since: NOW - 12 * 60_000, summary: footer, last_output_lines: [footer] }),
      worker("b", { running_since: NOW - 4 * 60_000, summary: "Rerunning the suite" }),
      worker("mh-17b3337d43f38037916f0e5b", { name: "Hello writer (mh-17b3337d43f38037916f0e5b)", status: "unknown", summary: footer }),
      worker("c", { status: "done" }),
    ] }));
    // The newest run first; no line, no clock, no dot: what runs is under the heading that says so.
    expect(m.progress.map((r) => [r.key, r.line, r.end, r.live])).toEqual([["session:b", "", "", undefined], ["session:a", "", "", undefined]]);
    expect(m.progress[0]).toMatchObject({ tile: { kind: "agent", agent: "claude" }, target: { open: "session", workerId: "b" } });
    expect(m.done.map((r) => r.key)).toEqual(["session:c"]);
    expect(JSON.stringify(m)).not.toContain("shift+tab");
    expect(JSON.stringify(m)).not.toContain("(mh-");
    // A Session blocked on something unreadable asks "Waiting for you", not its footer.
    const asks = requestsOf({ workers: [worker("q", { name: "Hello writer", status: "blocked", needs_attention: true, summary: footer })], alerts: [], now: NOW });
    expect(asks[0]).toMatchObject({ title: "Waiting for you", source: "Hello writer" });
  });

  test("Session rows elsewhere say what it does and how long this run has gone, never the terminal's text", () => {
    const row = (patch: Partial<Worker>) => sessionRow(worker("a", patch), NOW);
    expect(row({ started_at: NOW - 26 * 3_600_000, running_since: NOW - 12 * 60_000, phase: "working", summary: "⏸ manual mode on · ? for shortcuts" })).toMatchObject({ line: "Claude Code · mewla", end: "12m", live: true });
    expect(row({ running_since: NOW - 4 * 60_000, phase: "working", summary: "Rerunning the suite" })).toMatchObject({ line: "Rerunning the suite", end: "4m" });
    // No run start: only the live dot, never the Session's age.
    expect(row({ started_at: NOW - 60 * 60_000, summary: "No run start" })).toMatchObject({ end: "", live: true });
    expect(row({ phase: "verifying" }).line).toBe("Verifying");
    expect(row({ activity: "Bash curl -sI https://example.org", summary: "Claude working" }).line).toBe("Bash curl -sI https://example.org");
    // A call that comes with its parts reads as the thread's tool row does.
    expect(row({ activity: "Bash ping -c 50 127.0.0.1", activity_tool: "Bash", activity_summary: "ping -c 50 127.0.0.1" }).line).toBe("Run ping -c 50 127.0.0.1");
    expect(row({ activity: "Read /etc/hostname", activity_tool: "Read", activity_summary: "/etc/hostname" }).line).not.toMatch(/^Read \/etc/);
  });

  test("a Trigger that needs you is under Needs you by its name, with Open; it counts", () => {
    const m = trayModel(input({ triggers: [{ id: "t1", title: "PR heads", ask: "Check keeps failing" }] }));
    expect(m.needs).toHaveLength(1);
    expect(m.needs[0]).toMatchObject({ kind: "trigger", where: "trigger", source: "PR heads", ask: "Check keeps failing", triggerId: "t1", opens: true });
    expect(m.state.words).toBe("1 needs you");
  });

  test("All quiet with nothing running", () => {
    const m = trayModel(input());
    expect(m.state).toMatchObject({ kind: "quiet", words: "All quiet", dot: null, ink: false, chevron: true });
  });

  test("never All quiet while Brain is answering: Working, with the ink mark, until the turn ends", () => {
    // Audit 11-13 (r18-14, duo2-14): the capsule said "All quiet" beside "Working · 2s" in the chat.
    const working = trayModel(input({ brainTurn: true }));
    expect(working.state).toMatchObject({ kind: "working", words: "Working", dot: "ink", ink: true });
    // In progress rows and requests still say what they are; the turn's end is quiet again.
    expect(trayModel(input({ brainTurn: true, workers: [worker("a")] })).state.kind).toBe("running");
    expect(trayModel(input({ brainTurn: false })).state.kind).toBe("quiet");
  });

  test("the phone's Work button: a ring for what runs, a count for what needs you, words only while something is in the way", () => {
    const state = (kind: StateControlModel["kind"], words: string, more: Partial<StateControlModel> = {}): StateControlModel => ({ kind, words, dot: null, ink: true, chevron: true, ...more });
    expect(workMark(state("quiet", "All quiet"))).toEqual({ running: 0, badge: "", label: "Work, All quiet" });
    expect(workMark(state("quiet", "4 waiting"))).toEqual({ running: 0, badge: "", label: "Work, 4 waiting" });
    expect(workMark(state("running", "3 in progress", { count: 3 }))).toEqual({ running: 3, badge: "", label: "Work, 3 in progress" });
    expect(workMark(state("needs", "1 needs you", { count: 1, running: 0 }))).toEqual({ running: 0, badge: "1", label: "Work, 1 needs you" });
    expect(workMark(state("needs", "12 need you", { count: 12, running: 3 }))).toEqual({ running: 3, badge: "12", label: "Work, 3 in progress, 12 need you" });
    expect(workMark(state("needs", "100 need you", { count: 100 }))?.badge).toBe("99+");
    expect(workMark(state("needs", "99 need you", { count: 99 }))?.badge).toBe("99");
    // Brain answering in its own chat is no Work.
    expect(workMark(state("working", "Working"))).toEqual({ running: 0, badge: "", label: "Work, Working" });
    // Requests known while it connects still wait for the person.
    expect(workMark(state("connecting", "2 need you", { count: 2 }))?.badge).toBe("2");
    for (const [kind, words] of [["connecting", "Connecting…"], ["offline", "Offline"], ["pair", "Pair again"], ["starting", "Starting…"], ["cant_start", "Can't start"]] as const) expect(workMark(state(kind, words))).toBeNull();
  });

  test("the state has the number of rows in progress", () => {
    expect(trayModel(input({ workers: [worker("a"), worker("b")] })).state.count).toBe(2);
  });

  test("the count counts rows: a Work and the Session it runs are one row", () => {
    const m = trayModel(input({
      workers: [worker("a"), worker("b"), worker("c", { status: "done" })],
      work: list({ progress: [{ id: "w1", title: "Fix the loader", state: "Testing", provider: "claude", sessions: ["b"], ring: { stage: "moving", percent: 43 } }] }),
    }));
    expect(m.progress.map((r) => r.key)).toEqual(["session:a", "work:w1"]);
    expect(m.state).toMatchObject({ words: "2 in progress", count: 2 });
    // One line: where it stands in a word at the end, its ring; the row opens the Work, the mark its one Worker's Session (owner 11-19 16:10).
    expect(m.progress[1]).toMatchObject({ line: "", end: "Testing", mark: { kind: "percent", percent: 45, tone: "moving" }, tile: { kind: "agent", agent: "claude" }, target: { open: "work", workId: "w1" }, tileTarget: { open: "session", workerId: "b" } });
    expect(m.progress[1]!.live).toBeUndefined();
    expect(m.done.map((r) => r.key)).toEqual(["session:c"]);
  });

  test("a Work of a thing keeps a row of its own for the reply in Chat that is about it", () => {
    const m = trayModel(input({ work: list({ progress: [{ id: "w1", thing: "t1", title: "The shed", state: "Roof next", works: ["w1", "w2"], parts: [
      { id: "w1", title: "Raise the frame", state: "Bolting", section: "progress" }, { id: "w2", title: "Order the roof", line: "For the quote", section: "waiting" }] }] }) }));
    expect(m.progress.map((row) => [row.title, row.target.open, row.count])).toEqual([["The shed", "thing", 2]]);
    expect(m.parts.map((row) => [row.title, row.line || row.end, row.target])).toEqual([["Raise the frame", "Bolting", { open: "work", workId: "w1" }], ["Order the roof", "For the quote", { open: "work", workId: "w2" }]]);
  });

  test("a Work whose Worker's computer is not heard from says so; one that is there keeps its one line", () => {
    const m = trayModel(input({
      workers: [worker("a", { computer: "Attic", computer_id: "D1", computer_quiet_since: "2026-11-01T10:00:00Z" }), worker("b", { computer: "Attic" })],
      work: list({ progress: [{ id: "w1", title: "Sort the slides", state: "Sorting", sessions: ["a"] }, { id: "w2", title: "Label them", sessions: ["b"] }] }),
    }));
    expect(m.progress[0]).toMatchObject({ end: "Sorting", where: { name: "Attic", away: true } });
    expect(m.progress[1]!.where).toBeUndefined();
  });

  test("a computer before the list: a resting Trigger's Work has no row, and a Work shown under another is in its row", () => {
    const item = (work_id: string, status: string, more: Record<string, unknown> = {}) => ({ work_id, title: work_id, status, ...more });
    const out = workListOf({ current_work: [item("fix", "running"), item("check", "waiting", { shown: { merged_into: "fix" } }), item("rest", "waiting"), item("fired", "running"), item("asks", "waiting", { question: "Which one?" })] }, ["rest", "fired", "asks"]);
    expect(out.progress.map((row) => row.id)).toEqual(["fix", "fired"]);
    expect(out.progress[0]!.works).toEqual(["fix", "check"]);
    expect(out.waiting).toEqual([]);
    expect(out.needs.map((row) => row.id)).toEqual(["asks"]);
  });

  test("needs you outranks what is in progress; Brain's own prompts count", () => {
    const m = trayModel(input({
      workers: [worker("a"), worker("b", { status: "blocked", prompt: { id: "p1", kind: "permission", provider: "claude", title: "Allow?", request: "git push", options: [{ number: 1, label: "Yes" }, { number: 2, label: "No" }] } })],
      brainHost: { id: "host", prompt: { id: "hp", kind: "permission", provider: "claude", title: "Trust this folder?", options: [{ number: 1, label: "Yes, proceed" }, { number: 2, label: "No, exit" }] } },
    }));
    expect(m.state).toMatchObject({ kind: "needs", words: "2 need you", dot: "seal", ink: true });
    expect(m.needs.map((r) => r.key)).toEqual(["prompt:host:hp", "prompt:b:p1"]);
    expect(m.needs[0]!.where).toBe("brain");
    expect(m.needs[1]!.where).toBe("session");
    // The Session asking you is not also an In progress row.
    expect(m.progress.map((r) => r.key)).toEqual(["session:a"]);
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

  test("several Works in one are a row with how many; what came back ends in when, what is stuck in how long, a wait in its day", () => {
    const at = (iso: string) => iso;
    const m = trayModel(input({
      workers: [worker("b"), worker("c")],
      work: list({
        fresh: [{ id: "f", title: "Compare the plans", line: "Plan B is cheaper", at: at("2026-11-12T09:30:00Z") }],
        progress: [{ id: "g", works: ["g", "h", "i"], title: "Move to the new host", state: "Copying", sessions: ["b", "c"] }],
        stuck: [{ id: "s", title: "Reply upstream", at: at("2026-10-25T09:00:00Z") }],
        waiting: [
          { id: "t", title: "Watch the build", trigger: true, until: "2026-11-13T10:00:00Z" },
          { id: "u", title: "Year review", until: "2027-01-07T10:00:00Z" },
          { id: "v", title: "Someday" },
        ],
      }),
    }));
    expect(m.fresh[0]).toMatchObject({ key: "work:f", line: "Plan B is cheaper", end: listTime(Date.parse("2026-11-12T09:30:00Z"), new Date(NOW)), unread: true, tile: { kind: "result" } });
    expect(m.progress).toHaveLength(1);
    expect(m.progress[0]).toMatchObject({ count: 3, end: "Copying", tile: { kind: "brain" } });
    expect(m.progress[0]!.tileTarget).toBeUndefined();
    expect(m.stuck[0]).toMatchObject({ title: "Reply upstream", line: "", end: "18d" });
    expect(m.waiting.map((r) => r.end)).toEqual(["Tomorrow", "Jan 7", ""]);
    expect(m.waiting[0]!.tile).toEqual({ kind: "trigger" });
  });

  test("the projects of the open Work are chips by name, most rows first, and one filters the tray", () => {
    const m = trayModel(input({
      workers: [worker("own")],
      work: list({
        fresh: [{ id: "a", title: "A", project: "Shop" }], progress: [{ id: "b", title: "B", project: "Docs" }, { id: "c", title: "C", project: "Shop" }],
        waiting: [{ id: "d", title: "D", project: "Shop" }],
      }),
    }));
    expect(m.projects).toEqual(["Shop", "Docs"]);
    const f = filterTray(m, { project: "Shop" });
    expect([f.fresh, f.progress, f.stuck, f.waiting].map((rows) => rows.map((r) => r.key))).toEqual([["work:a"], ["work:c"], [], ["work:d"]]);
  });

  test("one project is no filter", () => {
    expect(projectsOf([{ project: "Mewla" }, { project: "Mewla" }, {}])).toEqual([]);
  });

  test("the judged progress rings a row In progress only", () => {
    const ring = { stage: "moving" as const, percent: 43 };
    const m = trayModel(input({ work: list({
      progress: [{ id: "a", title: "A", ring }, { id: "b", title: "B", ring: { stage: "last", percent: 99 } }, { id: "c", title: "C" }],
      stuck: [{ id: "d", title: "D", ring }], waiting: [{ id: "e", title: "E", ring }],
    }) }));
    expect(m.progress.map((row) => row.mark)).toEqual([{ kind: "percent", percent: 45, tone: "moving" }, { kind: "last" }, undefined]);
    expect([...m.stuck, ...m.waiting].map((row) => row.mark)).toEqual([undefined, undefined]);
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

  test("only what waits: the pill says so, soft and without a dot, and the cat naps", () => {
    const m = trayModel(input({ work: list({ waiting: [{ id: "q", title: "Docs" }, { id: "w", title: "Deploy" }] }) }));
    expect(m.state).toMatchObject({ kind: "quiet", words: "2 waiting", dot: null, ink: false });
    const cat = (t: typeof m) => catState({ kind: t.state.kind, starting: false, needs: t.needs.length, brainTurn: false, running: t.progress.length });
    expect(cat(m)).toBe("idle");
    expect(cat(trayModel(input({ workers: [worker("a")], work: list({ waiting: [{ id: "q", title: "Docs" }] }) })))).toBe("delegating");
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
    const running = list({ progress: [{ id: "w1", title: "Fixer", sessions: ["f"] }] });
    const m = trayModel(input({ workers: [asking], work: running }));
    expect(m.needs.map((r) => r.key)).toEqual(["attention:f"]);
    expect(m.progress).toEqual([]);
    expect(trayModel(input({ workers: [{ ...asking, needs_attention: false, status: "running" }], work: running })).progress.map((r) => r.key)).toEqual(["work:w1"]);
  });

  test("a Work Brain asks you about is a request", () => {
    const m = trayModel(input({ currentWork: [work("ask", { status: "needs_input", question: "Ship it?", choices: ["Yes", "No"], attention_since: new Date(NOW - 1000).toISOString() })] }));
    expect(m.needs).toHaveLength(1);
    expect(m.needs[0]).toMatchObject({ key: "work:ask", where: "work", title: "Ship it?" });
  });

  test("a computer that sends no list yet: each Work goes by its own status", () => {
    const work = workListOf({
      current_work: [
        { work_id: "r", title: "Run", status: "running", attempt_session_id: "b", unread_result: false }, { work_id: "n", title: "New", status: "done", unread_result: true },
        { work_id: "o", title: "Old", status: "done", unread_result: false }, { work_id: "k", title: "Ask", status: "waiting", question: "Ship it?", unread_result: false },
      ],
      open_work: [{ work_id: "q", title: "Later", status: "open" }, { work_id: "x", title: "Off", status: "cancelled" }],
    });
    expect(Object.fromEntries(Object.entries(work).map(([section, rows]) => [section, rows.map((row) => row.id)]))).toEqual({ needs: ["k"], fresh: ["n"], progress: ["r"], stuck: [], waiting: ["q"] });
    expect(work.progress[0]!.sessions).toEqual(["b"]);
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
  test("a prompt's tray row is titled with the call the daemon names", () => {
    const prompt = { id: "p1", kind: "permission", provider: "claude", title: "Waiting for Claude permission", tool: "Read", summary: "/etc/hostname",
      request: "Read file\nRead(/etc/hostname)\nDo you want to proceed?", options: [{ number: 1, label: "Yes" }, { number: 2, label: "No" }] } as never;
    expect(requestsOf(input({ workers: [worker("q", { status: "blocked", prompt })] }))[0]).toMatchObject({ kind: "prompt", title: "/etc/hostname" });
  });
});
