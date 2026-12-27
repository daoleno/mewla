import { describe, expect, open, test } from "nsh/test";

const HARNESS = "./testing/Harness.tsx";
const NOW = Date.now();

const worker = (id: string, patch: Record<string, unknown> = {}) => ({
  key: `s1:${id}`, id, serverId: "s1", serverName: "atlas", serverUrl: "ws://x", name: id, status: "running",
  cwd: "/home/me/mewla", command: "claude", provider: "claude", summary: "", last_output_lines: [], updated_at: NOW - 60_000, ...patch,
});

const permission = (id: string) => ({ id, kind: "permission", provider: "claude", title: "Run this command?", request: "git push", options: [{ number: 1, label: "Yes" }, { number: 2, label: "No" }] });

describe("the tray", () => {
  test("a touch holds the order: rows that change place wait for the finger to lift and list.settle after, then move once (craft S11)", async () => {
    const at = (id: string, updated: number) => worker(id, { cwd: `/home/me/${id}`, running_since: updated });
    const app = await open(HARNESS, { host: { params: { workers: [at("alpha", NOW - 60_000), at("beta", NOW - 30_000)] } }, platform: "android" });
    await app.waitFor("text:2 in progress");
    await app.press("id:state-control");
    await app.waitFor("id:tray");
    const order = () => app.texts().filter((t) => t === "alpha" || t === "beta");
    const before = order();
    await app.dragAndHold("id:tray-progress >> id:tray-row >> nth=0", { x: 0, y: 20 });
    // The other one becomes the newest: its own order would swap them.
    const [first, second] = before;
    await app.host.send("app.workers", [at(first!, NOW - 90_000), at(second!, NOW - 1_000)]);
    await app.wait(300);
    expect(order()).toEqual(before);
    // A finger resting longer than list.settle still holds it (wave-4 designer veto).
    await app.wait(1_200);
    expect(order()).toEqual(before);
    await app.drop();
    await app.wait(300);
    expect(order()).toEqual(before);
    await app.wait(1_200);
    expect(order()).toEqual([second, first]);
  }, 20_000);

  test("the state control and In progress say the same count", async () => {
    const app = await open(HARNESS, { host: { params: { workers: [worker("alpha"), worker("beta"), worker("gamma", { status: "done" })] } }, platform: "android" });
    await app.waitFor("text:2 in progress");
    await app.press("id:state-control");
    await app.waitFor("id:tray");
    // The state control says it in words; the tray's title is "Work" and In progress carries the same number.
    expect(app.texts().filter((t) => t === "2 in progress").length).toBe(1);
    expect(app.texts()).toContain("Work");
    expect(app.shows("id:tray-progress >> text:2")).toBe(true);
    expect(app.count("id:tray-progress >> id:tray-row")).toBe(2);
    expect(app.shows("id:tray-done")).toBe(true);
  }, 20_000);

  test("the header's options glyph opens Services; + is New session", async () => {
    const app = await open(HARNESS, { host: { params: { workers: [worker("alpha")] } }, platform: "android" });
    await app.waitFor("text:1 in progress");
    await app.press("id:state-control");
    await app.waitFor("id:tray");
    expect(app.shows("label:Options")).toBe(true);
    expect(app.shows("label:New session")).toBe(true);
    app.onDialog(() => null);
    await app.press("id:tray-menu");
    await app.waitUntil(() => app.dialogs().some((dialog) => dialog.buttons.includes("Services") && !dialog.buttons.includes("Sort")));
  }, 20_000);

  test("in progress is an ink dot, connecting and offline a ring: the dot follows the state it opened in", async () => {
    const app = await open(HARNESS, { host: { params: { workers: [worker("alpha")], connection: "connecting" } }, platform: "android" });
    await app.waitFor("text:Connecting…");
    expect(app.shows("id:state-dot-ring")).toBe(true);
    await app.host.send("app.connection", "connected");
    await app.waitFor("text:1 in progress");
    expect(app.shows("id:state-dot-ink")).toBe(true);
    expect(app.shows("id:state-dot-ring")).toBe(false);
    await app.host.send("app.connection", "waiting");
    await app.waitFor("text:Offline");
    expect(app.shows("id:state-dot-ring")).toBe(true);
    expect(app.shows("id:state-dot-ink")).toBe(false);
  }, 20_000);

  test("an In progress row is one line: its name and where it stands in a word, no line, dot, clock or terminal text", async () => {
    const footer = "⏸ manual mode on · ? for shortcuts";
    const brain = { host_worker: { id: "host", name: "brain", status: "running" }, chat_thread_id: "t1", current_work: [], work_list: {
      progress: [{ id: "w1", works: ["w1", "w2", "w3"], title: "Move to the new host", state: "Copying", line: "Half of it is over", sessions: [] }],
    } };
    const app = await open(HARNESS, { host: { params: { brain, workers: [worker("alpha", { cwd: "/home/me/alpha", running_since: NOW - 12 * 60_000, summary: footer, last_output_lines: [footer] })] } }, platform: "android" });
    await app.waitFor("text:2 in progress");
    await app.press("id:state-control");
    await app.waitFor("id:tray");
    for (const said of ["alpha", "Move to the new host", "3", "Copying"]) expect(app.shows(`id:tray-progress >> text:${said}`)).toBe(true);
    expect(app.count("id:tray-progress >> id:row-line")).toBe(0);
    expect(app.count("id:tray-progress >> id:row-live")).toBe(0);
    expect(app.texts()).not.toContain("12m");
    expect(app.texts().some((t) => t.includes("manual mode"))).toBe(false);
  }, 20_000);

  test("a Work whose Worker's computer is not heard from says so under its name, with where it stands kept", async () => {
    const brain = { host_worker: { id: "host", name: "brain", status: "running" }, chat_thread_id: "t1", current_work: [], work_list: {
      progress: [{ id: "w1", title: "Sort the slides", state: "Sorting", sessions: ["far"] }],
    } };
    const app = await open(HARNESS, { host: { params: { brain, workers: [worker("far", { computer: "Attic", computer_id: "d1", computer_quiet_since: new Date(NOW - 600_000).toISOString() })] } }, platform: "android" });
    await app.waitFor("text:1 in progress");
    await app.press("id:state-control");
    await app.waitFor("id:tray-progress >> id:row-where");
    for (const said of ["Sort the slides", "Attic offline", "Sorting"]) expect(app.shows(`id:tray-progress >> text:${said}`)).toBe(true);
  }, 20_000);

  test("Stuck, and Waiting past three, fold into rows that open in place; three or fewer that wait are listed", async () => {
    const waits = (n: number) => Array.from({ length: n }, (_, i) => ({ id: `w${i}`, title: `Thing ${i}`, line: "For the reply" }));
    const brainWith = (n: number) => ({ host_worker: { id: "host", name: "brain", status: "running" }, chat_thread_id: "t1", work_list: {
      stuck: [{ id: "s1", title: "Reply upstream", at: new Date(NOW - 18.5 * 86_400_000).toISOString() }], waiting: waits(n),
    } });
    const app = await open(HARNESS, { host: { params: { brain: brainWith(3) } }, platform: "android" });
    await app.waitFor("text:3 waiting");
    await app.press("id:state-control");
    await app.waitFor("id:tray-waiting");
    expect(app.count("id:tray-waiting >> id:tray-row")).toBe(3);
    expect(app.shows("id:tray-waiting-toggle")).toBe(false);
    expect(app.shows("text:Reply upstream")).toBe(false);
    await app.press("id:tray-stuck-toggle");
    await app.waitFor("id:tray-stuck >> text:Reply upstream");
    expect(app.shows("id:tray-stuck >> text:18d")).toBe(true);
    await app.host.send("app.brain", brainWith(4));
    await app.waitFor("id:tray-waiting-toggle");
    expect(app.count("id:tray-waiting >> id:tray-row")).toBe(0);
    await app.press("id:tray-waiting-toggle");
    await app.waitUntil(() => app.count("id:tray-waiting >> id:tray-row") === 4);
  }, 20_000);

  test("a Work in progress has its judged progress as a ring round its tile, spoken rounded to 5, never written; a Session on its own has none", async () => {
    const brain = { host_worker: { id: "host", name: "brain", status: "running" }, chat_thread_id: "t1", current_work: [
      { work_id: "w1", revision: 1, title: "Ship the docs", status: "running", unread_result: false, attempt_session_id: "alpha", attempt_delegated: true, progress: { stage: "moving", percent: 43 } },
      { work_id: "w2", revision: 1, title: "Fix sync", status: "running", unread_result: false, progress: { stage: "back", percent: 58, back: "More was asked" } },
      { work_id: "w3", revision: 1, title: "Write the brief", status: "running", unread_result: false, progress: { stage: "last", percent: 99 } },
    ] };
    const app = await open(HARNESS, { host: { params: { brain, workers: [worker("alpha", { phase: "verifying" }), worker("beta", { phase: "verifying" })] } }, platform: "android" });
    await app.press("id:state-control");
    await app.waitFor("id:tray");
    await app.waitFor("label:45 percent");
    expect(app.count("id:progress-mark")).toBe(3);
    expect(app.shows("label:60 percent, sent back")).toBe(true);
    expect(app.shows("label:Last stretch")).toBe(true);
    // The ring is the only sign: no percentage is written anywhere (the label speaks it).
    expect(app.texts().some((text) => /\d+ ?%/.test(text))).toBe(false);
    // The sent-back reason is Work detail's.
    expect(app.texts()).not.toContain("More was asked");
  }, 20_000);

  test("a request is counted, needs you outranks what is in progress, and a plain yes/no gets Approve", async () => {
    const app = await open(HARNESS, { host: { params: { workers: [worker("alpha"), worker("beta", { status: "blocked", prompt: permission("p1") })] } }, platform: "android" });
    await app.waitFor("text:1 needs you");
    await app.press("id:state-control");
    await app.waitFor("id:tray-needs");
    expect(app.shows("id:tray-approve")).toBe(true);
    expect(app.texts()).toContain("git push");
    expect(app.count("id:tray-progress >> id:tray-row")).toBe(1);
  }, 20_000);

  test("a row is kept while the tray is made again (each second, each update): a tap spanning one still opens the Session", async () => {
    const app = await open(HARNESS, { host: { params: { workers: [worker("alpha")] } }, platform: "android" });
    await app.waitFor("text:1 in progress");
    await app.press("id:state-control");
    await app.waitFor("id:tray-progress >> text:mewla");
    await app.dragAndHold("id:tray-progress >> id:tray-row", { x: 0, y: 0 });
    // A new list (new objects, the same Session): the row under the finger takes the new name and stays.
    await app.host.send("app.workers", [worker("alpha", { cwd: "/home/me/site" })]);
    await app.waitFor("id:tray-progress >> text:site");
    await app.drop();
    await app.waitFor("id:session-page");
  }, 20_000);

  test("a failed Session in Needs you ends in Open, which opens it; a blocked one still ends in Answer (Brain 11-14)", async () => {
    const app = await open(HARNESS, { host: { params: { workers: [
      worker("alpha", { status: "failed", needs_attention: true, summary: "Tests fail" }),
      worker("beta", { status: "blocked", needs_attention: true, summary: "Which port?" }),
    ] } }, platform: "android" });
    await app.waitFor("text:2 need you");
    await app.press("id:state-control");
    await app.waitFor("id:tray-needs");
    expect(app.count("id:tray-needs >> id:tray-open")).toBe(1);
    expect(app.count("id:tray-needs >> id:tray-answer")).toBe(1);
    expect(app.count("id:tray-needs >> text:Open")).toBe(1);
    expect(app.count("id:tray-needs >> text:Answer")).toBe(1);
    await app.press("id:tray-open");
    await app.waitFor("text:session alpha");
  }, 20_000);

  test("Back closes the tray on home; on a page pushed from it, Back returns to the open tray", async () => {
    const app = await open(HARNESS, { host: { params: { workers: [worker("alpha")] } }, platform: "android" });
    await app.waitFor("text:1 in progress");
    await app.press("id:state-control");
    await app.waitFor("id:tray");
    await app.press("id:tray-progress >> id:tray-row");
    await app.waitFor("id:session-page");
    await app.back();
    await app.waitUntil(() => !app.shows("id:session-page"));
    // The tray is still open under the Session, as it was left.
    expect(app.shows("id:tray")).toBe(true);
    await app.back();
    await app.waitUntil(() => !app.shows("id:tray"));
    expect(app.shows("id:state-control")).toBe(true);
  }, 20_000);

  test("offline through the relay, the notice dates the computer's own last word on it", async () => {
    const at = new Date(Date.now() - 3_600_000).toISOString();
    const app = await open(HARNESS, { host: { params: {
      server: { transportKind: "link" },
      computers: { computers: [], open_requests: 0, connection: { phase: "offline", cause: "relay unreachable", last_failure: "relay unreachable", last_failure_at: at } },
    } }, platform: "android" });
    await app.wait(300);
    await app.host.send("app.connection", "waiting");
    await app.waitFor("text:Offline");
    await app.press("id:state-control");
    await app.waitFor("id:tray-notice");
    expect(app.texts().some((t) => t.startsWith("Relay unreachable · "))).toBe(true);
  }, 20_000);

  test("Brain open but not ready: the notice quotes the agent's own screen and Open terminal opens Brain's Session there", async () => {
    const detail = "Brain's claude session is open but not ready; Brain continues once it is. It shows: Select login method: / › 1. Claude account with subscription";
    const brain = { host_worker: { id: "brain-host", name: "brain", status: "running" }, chat_thread_id: "t1", host_problem: { code: "not_ready", executor: "claude", detail, installed_executors: [] } };
    const app = await open(HARNESS, { host: { params: { brain } }, platform: "android" });
    await app.waitFor("text:Can't start");
    await app.press("id:state-control");
    await app.waitFor("id:tray-notice-open_terminal");
    expect(app.texts()).toContain(detail);
    expect(app.texts().some((text) => /signed in|sign-in not checked/i.test(text))).toBe(false);
    await app.press("id:tray-notice-open_terminal");
    await app.waitFor("text:session brain-host");
  }, 20_000);

  test("the scrim closes it; offline shows the notice and dims the lists", async () => {
    const app = await open(HARNESS, { host: { params: { workers: [worker("alpha")], connection: "waiting" } }, platform: "android" });
    await app.waitFor("text:Offline");
    await app.press("id:state-control");
    await app.waitFor("id:tray-notice");
    expect(app.texts()).toContain("atlas is offline");
    expect(app.shows("id:tray-notice-try_again")).toBe(true);
    // The scrim shows above the panel only (the panel covers the rest of it): the press lands there, as a finger's would.
    await app.press("id:tray-scrim", { position: { x: 24, y: 8 } });
    await app.waitUntil(() => !app.shows("id:tray"));
  }, 20_000);

  test("a computer away for hours says since when the phone last heard from it", async () => {
    const app = await open(HARNESS, { host: { params: { workers: [worker("alpha")], connection: "waiting", lastHeardAt: Date.now() - 2 * 3600_000 } }, platform: "android" });
    await app.waitUntil(() => app.texts().some((text) => /^Offline since \S.*$/.test(text)));
    await app.press("id:state-control");
    await app.waitFor("id:tray-notice");
    expect(app.texts().some((text) => /^atlas has been offline since \S.*$/.test(text))).toBe(true);
  }, 20_000);

  test("project chips filter the one list, and its sections count what they list", async () => {
    const brain = { host_worker: { id: "host", name: "brain", status: "running" }, chat_thread_id: "t1", current_work: [
      { work_id: "w1", revision: 1, title: "w1", status: "running", unread_result: false, attempt_session_id: "alpha", attempt_delegated: true, shown: { title: "Ship the docs", line: "Two pages left", project: "Docs", changed_at: new Date(NOW - 60_000).toISOString() } },
      { work_id: "w2", revision: 1, title: "w2", status: "running", unread_result: false, attempt_session_id: "beta", attempt_delegated: true, shown: { title: "Fix sync", line: "Retry lands", project: "Sync", changed_at: new Date(NOW - 120_000).toISOString() } },
      { work_id: "w3", revision: 1, title: "w3", status: "done", unread_result: true, shown: { title: "Sync on resume", line: "Merged", project: "Sync", changed_at: new Date(NOW - 180_000).toISOString() } },
    ] };
    const app = await open(HARNESS, { host: { params: { brain, workers: [worker("alpha"), worker("beta")] } }, platform: "android" });
    await app.press("id:state-control");
    await app.waitFor("id:tray");
    await app.waitFor("text:Ship the docs");
    expect(app.count("id:tray-project")).toBe(2);
    await app.press("label:Sync");
    await app.waitUntil(() => !app.texts().includes("Ship the docs"));
    expect(app.texts()).toContain("Fix sync");
    expect(app.texts()).toContain("Sync on resume");
    // The sections carry their counts, of what the project leaves: New 1 and In progress 1 under Sync.
    expect(app.texts()).toContain("New");
    expect(app.shows("id:tray-progress >> text:1")).toBe(true);
    await app.press("label:All");
    await app.waitFor("text:Ship the docs");
    expect(app.shows("id:tray-progress >> text:2")).toBe(true);
  }, 20_000);

  // Owner 12-03: the Mac's pane said "Nothing here" under "22 in progress" until the app was quit (a picked count stayed on
  // after its number went to 0). The counts are section labels now: a section goes with its Work, and nothing is picked.
  test("New and its count go when its one result is read; In progress stays whole", async () => {
    const work = (id: string, patch: Record<string, unknown>) => ({ work_id: id, revision: 1, title: id, status: "running", unread_result: false, ...patch });
    const brainWith = (unread: boolean) => ({ host_worker: { id: "host", name: "brain", status: "running" }, chat_thread_id: "t1", current_work: [
      work("w1", { attempt_session_id: "alpha", attempt_delegated: true, shown: { title: "Ship the docs", line: "Two pages left", project: "Docs", changed_at: new Date(NOW - 60_000).toISOString() } }),
      work("w2", { attempt_session_id: "beta", attempt_delegated: true, shown: { title: "Fix sync", line: "Retry lands", project: "Sync", changed_at: new Date(NOW - 120_000).toISOString() } }),
      work("w3", { status: "done", unread_result: unread, shown: { title: "Sync on resume", line: "Merged", project: "Sync", changed_at: new Date(NOW - 180_000).toISOString() } }),
    ] });
    const app = await open(HARNESS, { host: { params: { brain: brainWith(true), workers: [worker("alpha"), worker("beta")] } }, platform: "android" });
    await app.press("id:state-control");
    await app.waitUntil(() => app.texts().includes("New"));
    // The one new result is read (opened here, on another device, or by Brain): New and its count go.
    await app.host.send("app.brain", brainWith(false));
    await app.waitUntil(() => !app.texts().includes("New"));
    expect(app.shows("id:tray-progress >> text:2")).toBe(true);
    expect(app.texts()).toContain("Ship the docs");
    // A new result later shows as New again, among the rest.
    await app.host.send("app.brain", brainWith(true));
    await app.waitUntil(() => app.texts().includes("New"));
    expect(app.texts()).toContain("Fix sync");
  }, 20_000);
});
