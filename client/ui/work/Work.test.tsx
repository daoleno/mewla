import { describe, expect, open, test } from "nsh/test";
import { answering, expoTokenService, framesOf, item, paired, phoneHost } from "../testing/fixtures";
import { forgetProcessMemory } from "./WorkPage";

const APP = "../FakeDaemonApp.tsx";
const now = () => new Date().toISOString();

function brain() {
  return {
    workers: [{ id: "%7", name: "release", status: "running", phase: "verifying", summary: "Running the release checks", command: "claude", cwd: "/home/me/perpetuo" }],
    current_work: [
      { work_id: "w-q", revision: 1, title: "pick-a-name", status: "needs_input", progress_mode: "waiting", unread_result: false, question: "Which name do we ship?", choices: ["Mewla", "Zen"], recommended: "Zen", attention_since: now(), updated_at: now() },
      { work_id: "w-run", revision: 1, title: "ship-the-beta", status: "running", progress_mode: "owned", attempt_session_id: "%7", attempt_delegated: true, unread_result: false, updated_at: now() },
      { work_id: "w-back", revision: 1, title: "fix-sync", status: "waiting", progress_mode: "ready", attention_state: "queued", unread_result: true, summary: "Fixed the sync race and added a test.", attention_since: now(), updated_at: now() },
    ],
    open_work: [{ work_id: "w-queued", title: "write-the-docs", status: "open", progress_mode: "owned" }],
  };
}

async function workApp(daemon: Record<string, unknown> = { brain: brain() }) {
  forgetProcessMemory();
  const app = await open(APP, { host: phoneHost(daemon), storage: paired, platform: "android", network: expoTokenService });
  await app.waitFor("id:composer");
  // Brain's snapshot is in: the state control counts what waits on you.
  await app.waitUntil(() => app.texts().some((text) => /needs? you/.test(text)), { timeout: 10_000 });
  return app;
}

/** Work detail, as a Brain notification about it opens it (on home, so Back leads home). */
async function openWork(app: Awaited<ReturnType<typeof workApp>>, workId: string) {
  await app.host.send("links.open", { url: `mewla://brain/work/${workId}` });
  await app.waitFor("id:work-detail");
}

/** A Work's Full log: the whole thread as it was, from the page's ⋯ menu (Process on the page itself opens in place). */
async function openFullLog(app: Awaited<ReturnType<typeof workApp>>) {
  await fromMenu(app, "Full log");
  await app.waitFor("id:work-log-page");
}

/** The page has read the Work: its thread and deliverables are in. */
async function detailRead(app: Awaited<ReturnType<typeof workApp>>) {
  await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_detail").length >= 1);
  await app.wait(300);
}

async function openProcess(app: Awaited<ReturnType<typeof workApp>>, workId: string) {
  await openWork(app, workId);
  await app.waitFor("id:work-menu");
  await openFullLog(app);
}

/** One item of the page's ⋯ menu (an action sheet in tests). */
async function fromMenu(app: Awaited<ReturnType<typeof workApp>>, label: string) {
  app.onDialog((dialog) => (dialog.buttons.includes(label) ? label : null));
  await app.press("id:work-menu");
}

/** A Work's thread as the daemon builds it (brain/work_thread.go), oldest first. */
function threadOf(at: string) {
  return [
    { id: "asked:1", kind: "person", at, text: "测试版能今天发吗？结账那个偶发失败先修掉" },
    { id: "join:w-run:%7", kind: "dispatch", at, session_id: "%7", name: "release", text: "# Ship the beta\n\nFix the checkout flake and tag 0.4.0." },
    { id: "updates:1", kind: "updates", at, lines: [{ at, text: "找到结账偶发失败的原因" }, { at, text: "结账偶发失败已修好，正在跑发布检查" }] },
    { id: "e1", kind: "worker", at, session_id: "%7", name: "release", state: "done", text: "Checkout flake fixed in #12; release checks green." },
    { id: "e2", kind: "question", at, text: "Tag 0.4.0 now?", choices: ["Tag it", "Wait"], answer: "Tag it" },
    { id: "b1", kind: "brain", at, text: "Tagged **0.4.0**." },
    { id: "e3", kind: "system", at, state: "done" },
  ];
}

describe("Brain's Work", () => {
  test("the tray is the Work list: a Work that waits on you is under Needs you and counts, its row opens the question, and its name there opens Work detail", async () => {
    const app = await workApp();
    await app.press("id:state-control");
    await app.waitFor("id:tray-needs");
    await app.press("id:tray-needs >> text:Which name do we ship?");
    await app.press("id:tray-open-request >> text:pick a name");
    await app.waitFor("id:work-detail");
    expect(app.texts()).toContain("Which name do we ship?");
  }, 20_000);

  test("answers a question with one tap, and Brain has it", async () => {
    const app = await workApp();
    await openWork(app, "w-q");
    expect(app.texts()).toContain("Which name do we ship?");
    // Brain's pick is tagged once, on its own choice (WIRE §10).
    expect(app.texts().filter((t) => t === "Brain's pick")).toHaveLength(1);
    expect(app.shows("id:work-pick")).toBe(true);
    await app.press("id:work-action-answer-Mewla");
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_action").length === 1);
    expect(framesOf(app.host.posts(), "brain_work_action")[0]).toMatchObject({ id: "w-q", action: "reply", text: "Mewla" });
  }, 20_000);

  test("a long choice answers on a tap (its wrap inside the card: scripts/shots/work-choice-wrap.js)", async () => {
    const long = "我们自己的 Cloudflare 账号 + 一个测试子域名，等 0G 按清单配好后再在正式站发一封验证邮件";
    const daemon = brain();
    Object.assign(daemon.current_work[0] as Record<string, unknown>, { choices: ["先不测", long], recommended: long });
    const app = await workApp({ brain: daemon });
    await openWork(app, "w-q");
    await app.waitFor("id:work-ask");
    await app.press(`id:work-action-answer-${long}`);
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_action").length === 1);
    expect(framesOf(app.host.posts(), "brain_work_action")[0]).toMatchObject({ id: "w-q", action: "reply", text: long });
  }, 20_000);

  test("asked something, the page opens on the ask: the question and its answers under the head, the thread in Process", async () => {
    const at = now();
    const daemon = brain();
    (daemon.current_work[0] as Record<string, unknown>).worker_sessions = [
      { session_id: "%5", name: "namer", provider: "claude", state: "done", summary: "Two names checked", live: false, joined_at: at, ended_at: at, updated_at: at },
    ];
    const objective = "Pick the app's name and rename it everywhere.";
    const app = await workApp({ brain: daemon, replies: { brain_work_detail: { type: "brain_work_detail", work: {
      work_id: "w-q", revision: 1, title: "pick-a-name", objective, status: "needs_input", created_at: at, updated_at: at, worker_sessions: [],
      thread: [{ id: "work:w-q", kind: "dispatch", at, text: `# ${objective}\n\nCheck the store listings.` }],
    } } } });
    await openWork(app, "w-q");
    await app.waitFor("id:work-ask");
    const texts = app.texts();
    expect(texts.indexOf("Which name do we ship?")).toBeGreaterThan(texts.indexOf("pick a name"));
    expect(app.count("id:work-ask >> id:work-action-answer-Mewla")).toBe(1);
    expect(app.count("id:work-ask >> id:work-pick")).toBe(1);
    expect(app.shows("id:work-brief")).toBe(false);
    // The brief is in Process: one quiet line, its heading marks gone; a tap opens the whole brief.
    await openFullLog(app);
    await app.waitFor("id:work-brief");
    expect(app.texts().some((t) => t.includes(objective))).toBe(true);
    await app.press("id:work-brief-toggle");
    await app.waitUntil(() => app.texts().some((t) => t.includes("Check the store listings.")));
  }, 20_000);

  test("a Work Brain left waiting with nothing asked is a quiet wait: never Needs you, no count, its page asks nothing (MewlaScreenVideo, 11-19)", async () => {
    const parked = { work_id: "w-e", revision: 1, title: "MewlaScreenVideo", status: "waiting", progress_mode: "waiting", unread_result: false,
      wait_for: "brain-thread:b1", wake: { kind: "user_input", ref: "brain-thread:b1" }, summary: "worker_stalled: stopped", attention_since: now(), updated_at: now() };
    const app = await open(APP, { host: phoneHost({ brain: { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: now() }, current_work: [parked] } }), storage: paired, platform: "android", network: expoTokenService });
    await app.waitFor("id:composer");
    await app.waitFor("text:1 waiting", { timeout: 10_000 });
    expect(app.texts().some((text) => /needs? you/i.test(text))).toBe(false);
    expect(app.count("id:home-cat-dot")).toBe(0);
    await openWork(app, "w-e");
    expect(app.texts().some((text) => text.startsWith("Waiting"))).toBe(true);
    expect(app.texts().some((text) => text.startsWith("Needs you"))).toBe(false);
    expect(app.texts()).not.toContain("worker_stalled: stopped");
    expect(app.shows("id:work-ask")).toBe(false);
  }, 20_000);

  test("an answer keeps the page open and reads the Work again: it lands in the thread", async () => {
    const app = await workApp();
    await openWork(app, "w-q");
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_detail").length >= 1);
    const reads = framesOf(app.host.posts(), "brain_work_detail").length;
    await app.press("id:work-action-answer-Zen");
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_action").length === 1);
    expect(framesOf(app.host.posts(), "brain_work_action")[0]).toMatchObject({ id: "w-q", action: "reply", text: "Zen" });
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_detail").length > reads);
    expect(app.shows("id:work-detail")).toBe(true);
  }, 20_000);

  test("a parked Work's page never shows Brain's wait note, and asks nothing (owner 11-19)", async () => {
    const waiting = brain();
    const note = "11-20 03:17Z retention run; Trigger c57a7c00 pings the Worker after 04:40Z";
    waiting.current_work.push({ work_id: "w-wait", revision: 1, title: "XcodeLogsViewerHang", status: "waiting", progress_mode: "waiting", unread_result: false, wait_for: note, wake: { kind: "user_input", ref: note },
      shown: { title: "Xcode Logs 查看器卡死修复", line: "无需你操作：等明早 11:17 日志清理跑完，再核对修复效果", status: "waiting" }, updated_at: now() } as never);
    const app = await workApp({ brain: waiting });
    await openWork(app, "w-wait");
    await detailRead(app);
    expect(app.texts()).toContain("Xcode Logs 查看器卡死修复");
    expect(app.texts().some((t) => t.includes("Trigger c57a7c00"))).toBe(false);
    expect(app.shows("id:work-wait-for")).toBe(false);
    expect(app.shows("id:work-asks")).toBe(false);
    expect(app.shows("id:work-ask-brain")).toBe(true);
  }, 20_000);

  test("Not needed anymore asks first, and only then tells Brain", async () => {
    const app = await workApp();
    await openWork(app, "w-q");
    await app.waitFor("id:work-menu");
    let decline = true;
    app.onDialog((dialog) => (dialog.title === "Not needed anymore?" ? (decline ? "Cancel" : "Not needed anymore")
      : dialog.buttons.includes("Not needed anymore") ? "Not needed anymore" : null));
    await answering(app, () => app.press("id:work-menu"));
    await app.wait(300);
    expect(framesOf(app.host.posts(), "brain_work_action")).toHaveLength(0);
    decline = false;
    await answering(app, () => app.press("id:work-menu"));
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_action").length === 1);
    expect(framesOf(app.host.posts(), "brain_work_action")[0]).toMatchObject({ id: "w-q", action: "dismiss" });
  }, 20_000);

  test("Snooze 1 hour tells the computer the length, which ends it on its own clock", async () => {
    const app = await workApp();
    await openWork(app, "w-q");
    await app.waitFor("id:work-menu");
    await fromMenu(app, "Snooze 1 hour");
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_action").length === 1);
    expect(framesOf(app.host.posts(), "brain_work_action")[0]).toMatchObject({ id: "w-q", action: "snooze", snooze_seconds: 3600 });
    expect("snooze_until" in framesOf(app.host.posts(), "brain_work_action")[0]!).toBe(false);
  }, 20_000);

  test("Workers: every Session that joined, oldest first; a live one with its progress, and it opens its Session", async () => {
    const daemon = brain();
    const at = now();
    (daemon.current_work[1] as Record<string, unknown>).worker_sessions = [
      { session_id: "%5", name: "planner", provider: "codex", state: "done", summary: "Plan written", live: false, joined_at: at, ended_at: at, updated_at: at },
      { session_id: "%7", name: "release", provider: "claude", state: "running", summary: "Running the release checks", phase: "verifying", live: true, joined_at: at, updated_at: at },
      { session_id: "%8", name: "builder", provider: "claude", state: "failed", summary: "Build broke on Windows", live: false, joined_at: at, ended_at: at, updated_at: at },
      { session_id: "%9", name: "verifier", provider: "claude", state: "ended", summary: "", live: false, joined_at: at, ended_at: at, updated_at: at },
      { session_id: "%6", name: "reviewer", provider: "claude", state: "blocked", summary: "Wants to push a branch", live: true, joined_at: at, updated_at: at },
    ];
    const app = await workApp({ brain: daemon, worker_sessions: [
      { id: "%7", name: "release", status: "running", phase: "verifying", summary: "Running the release checks", command: "claude", provider: "claude", cwd: "/home/me/perpetuo", updated_at: Date.now() },
      { id: "%6", name: "reviewer", status: "blocked", delegated: true, summary: "Wants to push a branch", command: "claude", provider: "claude", cwd: "/home/me/perpetuo", updated_at: Date.now(),
        prompt: { id: "p6", kind: "permission", text: "Push the branch?", options: [{ number: 1, label: "Yes" }, { number: 2, label: "No" }] } },
    ] });
    // The page's head marks the Worker running now (one: its Session opens from the mark); the Full log's head
    // shows who is on it, and a tap lists them all.
    await openWork(app, "w-run");
    await app.waitFor("id:work-workers-row");
    expect(app.count("id:work-state >> id:work-workers-row")).toBe(1);
    await openFullLog(app);
    await app.waitFor("id:work-workers-row");
    expect(app.shows("id:work-workers")).toBe(false);
    await app.press("id:work-workers-row");
    await app.waitFor("id:work-workers");
    expect(app.count("id:work-worker")).toBe(5);
    // One that waits on you (a prompt only the person answers) ends in a red dot and "Needs you", never a clock time.
    expect(app.count("id:work-workers >> id:row-needs")).toBe(1);
    expect(app.texts()).toContain("Needs you");
    expect(app.texts()).toContain("Wants to push a branch");
    // SPEC §11 Work detail: the logo names the agent, so the title is the task name alone.
    expect(app.texts()).toContain("planner");
    expect(app.texts()).toContain("Failed · Build broke on Windows");
    expect(app.texts()).toContain("Ended");
    expect(app.texts()).toContain("release");
    expect(app.texts().some((text) => text.startsWith("Claude Code ·") || text.startsWith("OpenAI Codex ·"))).toBe(false);
    // A Worker's row has no progress of its own: the judged one is the Work's (SPEC §11 Progress).
    expect(app.count("id:work-workers >> id:progress-mark")).toBe(0);
    // The live one ends in its live dot and how long it has worked on the Work, as a tray row does.
    expect(app.count("id:work-workers >> id:row-live")).toBe(1);
    // One that ended opens too: its conversation (Adam 12-04, below).
    expect(app.enabled("id:work-worker >> nth=0")).toBe(true);
    await app.press("id:work-worker >> nth=1");
    await app.waitFor("id:session-status");
    // Back from the Session returns to the Work.
    await app.back();
    await app.waitFor("id:work-log-page");
    expect(app.shows("id:session-status")).toBe(false);
  }, 20_000);

  test("the Workers list stays open while snapshots move the Work on", async () => {
    const daemon = brain();
    const at = now();
    (daemon.current_work[1] as Record<string, unknown>).worker_sessions = [
      { session_id: "%5", name: "planner", provider: "codex", state: "done", summary: "Plan written", live: false, joined_at: at, ended_at: at, updated_at: at },
      { session_id: "%4", name: "checker", provider: "claude", state: "done", summary: "Checked", live: false, joined_at: at, ended_at: at, updated_at: at },
    ];
    const app = await workApp({ brain: daemon });
    await openProcess(app, "w-run");
    await app.press("id:work-workers-row");
    await app.waitFor("id:work-workers");
    const moved = daemon.current_work.map((work) => (work.work_id === "w-run" ? { ...work, revision: 2, title: "ship-the-beta-now", updated_at: new Date().toISOString() } : work));
    await app.host.send("app.daemonPush", { type: "brain_snapshot", brain: { ...daemon, current_work: moved } });
    await app.waitFor("text:ship the beta now");
    expect(app.shows("id:work-workers")).toBe(true);
  }, 20_000);

  test("the state is said once, on the meta line: no progress ring, no \"N running\", no Worker row at the thread's foot (owner 12-08)", async () => {
    const daemon = brain();
    const at = now();
    const current_work = daemon.current_work.map((work) => (work.work_id === "w-run" ? { ...work, progress: { stage: "back", percent: 60, back: "More was asked", outcomes: [] },
      worker_sessions: [{ session_id: "%7", name: "release", provider: "claude", state: "running", summary: "Running the release checks", live: true, joined_at: at, updated_at: at }] } : work));
    const app = await workApp({ brain: { ...daemon, current_work } });
    await openWork(app, "w-run");
    await app.waitFor("id:work-state");
    expect(app.count("id:work-progress-ring")).toBe(0);
    expect(app.count("id:work-progress-back")).toBe(0);
    expect(app.count("id:work-thread-live")).toBe(0);
    expect(app.texts().some((t) => /\d+ running/.test(t))).toBe(false);
    // The page's head marks the Worker running now on the meta line, and with one Worker it opens that Worker's Session.
    await app.waitFor("id:work-workers-row");
    expect(app.count("id:work-state >> id:work-workers-row")).toBe(1);
    await app.press("id:work-workers-row");
    await app.waitFor("id:session-status");
  }, 20_000);

  test("the live daemon's Claude Worker: \"Hello writer\", never its (mh-…) id nor its terminal footer", async () => {
    const daemon = brain();
    const at = now();
    const id = "mh-17b3337d43f38037916f0e5b";
    const footer = "⏵⏵ bypass permissions on (shift+tab to cycle)";
    (daemon.current_work[1] as Record<string, unknown>).worker_sessions = [
      { session_id: id, name: `Hello writer (${id})`, provider: "claude", state: "running", summary: footer, live: true, joined_at: at, updated_at: at },
    ];
    const app = await workApp({ brain: daemon, worker_sessions: [{ id, name: `Hello writer (${id})`, status: "unknown", summary: footer, command: "claude", provider: "claude", cwd: "/home/me/perpetuo", updated_at: Date.now() }] });
    await openProcess(app, "w-run");
    await app.waitFor("id:work-workers-row");
    expect(app.shows("label:Open Hello writer's Session")).toBe(true);
    expect(app.texts().some((text) => text.includes("(mh-") || text.includes("shift+tab") || text.includes("⏵"))).toBe(false);
  }, 20_000);

  test("a closed Work's Worker that ended and left the list opens its conversation, read only (Adam 12-04)", async () => {
    const at = now();
    const app = await workApp({ brain: brain(), conversations: { "%3": [
      { id: "u1", seq: 1, kind: "user_message", timestamp: "2026-12-04T03:00:00.000Z", body: "Background: rename it in the docs too." },
      { id: "a1", seq: 2, kind: "assistant_message", timestamp: "2026-12-04T03:00:05.000Z", body: "Renamed it in the docs as well." },
    ] }, replies: { brain_work_detail: { type: "brain_work_detail", work: {
      work_id: "w-old", revision: 9, title: "rename-the-app", status: "done", created_at: at, updated_at: at,
      worker_sessions: [{ session_id: "%3", name: "renamer", provider: "claude", state: "done", summary: "Renamed everywhere", live: false, joined_at: at, ended_at: at, updated_at: at }],
    } } } });
    await openProcess(app, "w-old");
    await app.waitFor("id:work-workers-row");
    // One Worker: its mark opens its conversation at once.
    await app.press("id:work-workers-row");
    await app.waitFor("text:Renamed it in the docs as well.", { timeout: 10_000 });
    expect(app.texts()).toContain("Background: rename it in the docs too.");
    expect(app.texts()).toContain("renamer");
    // The computer reads it by the Session's last run: nothing is sent to it.
    expect(app.count("id:composer")).toBe(0);
    expect(framesOf(app.host.posts(), "codex_conversation_subscribe").some((f) => f.worker_id === "%3")).toBe(true);
  }, 20_000);

  test("a closed Work's page comes from the computer: its title, how it ended, who worked on it", async () => {
    const at = now();
    const app = await workApp({ brain: brain(), replies: { brain_work_detail: { type: "brain_work_detail", work: {
      work_id: "w-old", revision: 9, title: "rename-the-app", status: "done", created_at: at, updated_at: at,
      worker_sessions: [{ session_id: "%3", name: "renamer", provider: "claude", state: "done", summary: "Renamed everywhere", live: false, joined_at: at, ended_at: at, updated_at: at }],
    } } } });
    await openProcess(app, "w-old");
    await app.waitFor("id:work-workers-row");
    expect(framesOf(app.host.posts(), "brain_work_detail")[0]).toMatchObject({ id: "w-old" });
    expect(app.texts()).toContain("rename-the-app");
    // The meta line: how it ended, who worked on it, and when.
    expect(app.texts()).toContain("Done");
    expect(app.texts().some((text) => /^· \d/.test(text))).toBe(true);
    expect(app.shows("label:Open renamer's Session")).toBe(true);
    expect(app.texts()).not.toContain("This Work is no longer open");
  }, 20_000);

  test("a link to a Work the computer does not have says so, and never borrows another Work's page (craft V10)", async () => {
    const at = now();
    // A computer that answers with some other Work: the page is still "not found".
    const app = await workApp({ brain: brain(), replies: { brain_work_detail: { type: "brain_work_detail", work: {
      work_id: "w-other", revision: 1, title: "someone-else", status: "running", created_at: at, updated_at: at, worker_sessions: [],
    } } } });
    await openWork(app, "nope-404");
    await app.waitFor("id:work-missing");
    expect(app.texts()).toContain("This Work no longer exists");
    expect(app.texts()).not.toContain("someone-else");
    expect(app.count("id:work-workers")).toBe(0);
  }, 20_000);

  test("a read that fails says so in words, never the computer's raw error, and Try again reads again", async () => {
    const app = await workApp({ brain: brain(), replies: { brain_work_detail: { type: "error", message: "database is locked (SQLITE_BUSY)" } } });
    await openWork(app, "w-old");
    await app.waitFor("id:work-failed");
    expect(app.texts()).toContain("Couldn't read this Work");
    expect(app.texts().join("\n")).not.toContain("SQLITE_BUSY");
    await app.press("id:work-failed-action");
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_detail").length === 2, { timeout: 5_000 });
  }, 20_000);

  test("Work detail's thread opens on Brain's brief: an open Work asks the computer for it once", async () => {
    const at = now();
    const objective = "Ship the beta: fix the checkout flake, refresh the docs screenshots, and tag 0.4.0 once CI is green.";
    const app = await workApp({ brain: brain(), replies: { brain_work_detail: { type: "brain_work_detail", work: {
      work_id: "w-run", revision: 3, title: "ship the beta", objective, status: "running", created_at: at, updated_at: at, worker_sessions: [],
      thread: [{ id: "work:w-run", kind: "dispatch", at, text: objective }],
    } } } });
    await openProcess(app, "w-run");
    await app.waitFor("id:work-brief");
    expect(app.texts()).toContain(`Brief: ${objective}`);
    // The page and its Process each read it once.
    expect(framesOf(app.host.posts(), "brain_work_detail")).toHaveLength(2);
  }, 20_000);

  test("Process is one thread under its head: what was asked, the brief, folded updates, a Worker's result, the answered question, Brain's reply, how it ended", async () => {
    const at = now();
    const daemon = brain();
    const shown = { title: "发布测试版", line: "结账偶发失败已修好，正在跑发布检查", next: "检查通过后打 0.4.0 标签", status: "active" };
    daemon.current_work = daemon.current_work.map((work) => (work.work_id === "w-run" ? { ...work, shown } : work)) as never;
    const app = await workApp({ brain: daemon, replies: { brain_work_detail: { type: "brain_work_detail", work: {
      work_id: "w-run", revision: 3, title: "ship-the-beta", objective: "Ship the beta.", status: "running", created_at: at, updated_at: at, worker_sessions: [],
      shown, thread: threadOf(at),
    } } } });
    await openWork(app, "w-run");
    await app.waitFor("id:work-process");
    // The page leaves out the judge's Now and Next (owner 12-09, V3): they are process. With no outcomes judged,
    // what it is for and the Worker's report come first, the report in its own words, said as reported (not done).
    expect(app.texts().some((t) => t.includes("结账偶发失败已修好") || t.includes("检查通过后"))).toBe(false);
    await app.waitFor("id:work-result >> id:work-report");
    expect(app.texts()).toContain("Ship the beta.");
    expect(app.texts()).toContain("Checkout flake fixed in #12; release checks green.");
    expect(app.texts().some((t) => t.startsWith("Reported "))).toBe(true);
    // The brief Mewla sent the Worker is process, not the page.
    expect(app.texts().some((t) => t.includes("Fix the checkout flake and tag 0.4.0."))).toBe(false);
    await openFullLog(app);
    await app.waitFor("id:work-thread-worker");
    // The page under the log may still be drawn: the log's texts start at what was asked, its first item.
    const all = app.texts();
    const texts = all.slice(all.findIndex((t) => t.includes("测试版能今天发吗")));
    const place = (text: string) => texts.findIndex((t) => t.includes(text));
    // The thread in its order; the brief and the pings in a row are one quiet line.
    expect(place("测试版能今天发吗")).toBeLessThan(place("3 updates"));
    expect(place("3 updates")).toBeLessThan(place("Checkout flake fixed"));
    expect(place("Checkout flake fixed")).toBeLessThan(place("Tag 0.4.0 now?"));
    expect(place("Tag 0.4.0 now?")).toBeLessThan(place("Tag it"));
    expect(app.shows("id:work-thread-answer")).toBe(true);
    expect(app.count("id:work-thread-brain")).toBe(1);
    expect(texts.some((t) => /^Done · /.test(t))).toBe(true);
    // One day: no day marker. Routine progress and the brief wait behind their count.
    expect(app.count("id:work-thread-day")).toBe(0);
    expect(texts).not.toContain("找到结账偶发失败的原因");
    await app.press("id:work-thread-updates");
    await app.waitFor("text:找到结账偶发失败的原因");
    expect(app.texts()).toContain("Sent release: Ship the beta");
    // A Worker's result opens its Session.
    await app.press("id:work-thread-session");
    await app.waitFor("id:session-status");
  }, 20_000);

  test("what the Work produced is one slim row under Process's head; a pull request opens in the browser, a file in Brain's preview", async () => {
    const at = now();
    const host_worker = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: 1_762_840_800_000, process_id: 4242 };
    const app = await workApp({ brain: { ...brain(), chat_thread_id: "t-now", host_worker }, replies: { brain_work_detail: { type: "brain_work_detail", work: {
      work_id: "w-run", revision: 3, title: "ship-the-beta", status: "running", created_at: at, updated_at: at, worker_sessions: [], thread: [],
      deliverables: [
        { key: "pr:o/perpetuo#12", kind: "pull_request", url: "https://github.com/o/perpetuo/pull/12", name: "#12", repo: "o/perpetuo", number: 12, state: "merged", at },
        { key: "/home/me/worklog/RESULT.md", kind: "document", path: "/home/me/worklog/RESULT.md", name: "RESULT.md", title: "Beta shipped", at },
        { key: "bad", kind: "page", url: "javascript:alert(1)", name: "x", at },
      ],
    } } } });
    await openWork(app, "w-run");
    await detailRead(app);
    // No outcome claims them: with no outcomes they are on the page, under what came back, one tap each.
    expect(app.shows("id:work-result >> id:work-deliverables")).toBe(true);
    expect(app.count("id:work-proofs")).toBe(0);
    await openFullLog(app);
    await app.waitFor("id:work-deliverables");
    expect(app.count("id:work-deliverable-pull_request")).toBe(1);
    expect(app.count("id:work-deliverable-page")).toBe(0);
    expect(app.texts()).toContain("PR #12 · merged");
    expect(app.texts()).toContain("Beta shipped");
    // No caption per item: no "Pull request", no time.
    expect(app.texts()).not.toContain("Pull request");
    await app.press("id:work-deliverable-pull_request");
    await app.waitUntil(() => app.openedUrls().includes("https://github.com/o/perpetuo/pull/12"));
    await app.press("id:work-deliverable-document");
    await app.waitFor("id:file-preview", { timeout: 10_000 });
  }, 20_000);

  test("several pull requests are one chip that opens their list in place; the repository shows only when it is not the Work's project", async () => {
    const at = now();
    const pr = (number: number, repo: string, title: string) => ({ key: `pr:${repo}#${number}`, kind: "pull_request", url: `https://github.com/${repo}/pull/${number}`, name: `#${number}`, repo, number, title, state: "merged", at });
    const app = await workApp({ brain: brain(), replies: { brain_work_detail: { type: "brain_work_detail", work: {
      work_id: "w-run", revision: 3, title: "ship-the-beta", status: "running", created_at: at, updated_at: at, worker_sessions: [], thread: [],
      deliverables: [pr(12, "o/perpetuo", "Fix the checkout flake"), pr(13, "o/perpetuo", "Tag 0.4.0"), pr(7, "o/site", "Docs screenshots")],
    } } } });
    await openProcess(app, "w-run");
    await app.waitFor("id:work-deliverable-prs");
    expect(app.texts()).toContain("3 PRs · merged");
    expect(app.shows("id:work-prs")).toBe(false);
    await app.press("id:work-deliverable-prs");
    await app.waitFor("id:work-prs");
    expect(app.count("id:work-pr")).toBe(3);
    expect(app.texts()).toContain("Fix the checkout flake");
    expect(app.texts().filter((t) => t === "perpetuo")).toHaveLength(1);
    expect(app.texts()).toContain("site");
    await app.press("id:work-pr >> nth=2");
    await app.waitUntil(() => app.openedUrls().includes("https://github.com/o/site/pull/7"));
  }, 20_000);

  test("a finished Work with no outcomes shows its last report first, whole on More; Process keeps the thread", async () => {
    const at = now();
    const result = "Renamed everywhere.\nDocs updated.\nStore listing updated.\nScreenshots retaken.\nRelease notes written.\nTagged 0.4.0.";
    const app = await workApp({ brain: brain(), replies: { brain_work_detail: { type: "brain_work_detail", work: {
      work_id: "w-old", revision: 9, title: "rename-the-app", status: "done", created_at: at, updated_at: at,
      worker_sessions: [{ session_id: "%3", name: "renamer", provider: "claude", state: "done", summary: "Renamed", live: false, joined_at: at, ended_at: at, updated_at: at }],
      thread: [
        { id: "asked", kind: "person", at, text: "Rename it everywhere" },
        { id: "w1", kind: "worker", at, session_id: "%3", name: "renamer", state: "done", text: result },
        { id: "c1", kind: "system", at, state: "done" },
      ],
    } } } });
    await openWork(app, "w-old");
    await app.waitFor("id:work-process");
    // The report, folded to its first lines (the whole text is there; More opens it), and the Process folded under it.
    await app.waitFor("id:work-report");
    expect(app.texts().some((t) => t.includes("Renamed everywhere."))).toBe(true);
    expect(app.shows("id:work-no-report")).toBe(false);
    await openFullLog(app);
    await app.waitFor("id:work-thread-worker");
    expect(app.count("id:work-thread >> id:work-thread-worker")).toBe(1);
    expect(app.texts().some((t) => t.includes("Rename it everywhere"))).toBe(true);
  }, 20_000);

  test("⋯ › Rename sends the person's own title; Move to… puts the Work with another row's, Show on its own takes it out", async () => {
    const list = { needs: [], fresh: [], stuck: [], progress: [{ id: "w-run", title: "ship the beta" }, { id: "w-event", title: "A build went red", trigger: true }], waiting: [{ id: "w-docs", thing: "t-docs", title: "The docs" }] };
    const app = await workApp({ brain: { ...brain(), work_list: list }, replies: { brain_work_shown_set: { type: "brain_work_shown_set", work_id: "w-run" } } });
    await openWork(app, "w-run");
    app.onDialog((dialog) => (dialog.buttons.includes("Rename") ? "Rename" : null));
    await app.press("id:work-menu");
    await app.waitFor("id:work-edit-input");
    await app.type("id:work-edit-input", "发布测试版");
    await app.press("id:work-edit-save");
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_shown_set").length === 1);
    // The field starts with the title as it reads, to edit in place.
    expect(framesOf(app.host.posts(), "brain_work_shown_set")[0]).toMatchObject({ id: "w-run", name: "title", text: "ship the beta发布测试版" });
    await app.waitFor("text:Renamed");
    // The other rows are what it can move to, but not one Mewla made (a Trigger's event).
    let offered: string[] = [];
    let menu: string[] = [];
    app.onDialog((dialog) => {
      if (dialog.buttons.includes("Move to…")) return (menu = dialog.buttons, "Move to…");
      offered = dialog.buttons;
      return "The docs";
    });
    await app.press("id:work-menu");
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_shown_set").length === 2);
    expect(framesOf(app.host.posts(), "brain_work_shown_set")[1]).toMatchObject({ id: "w-run", name: "with", text: "w-docs" });
    expect(offered).not.toContain("A build went red");
    expect(menu).not.toContain("Show on its own");
    // The computer sends them as one row: the Work can leave it.
    const together = { ...list, waiting: [], progress: [{ id: "w-run", thing: "t-docs", title: "The docs", works: ["w-run", "w-docs"], parts: [{ id: "w-run", title: "ship the beta", section: "progress" }, { id: "w-docs", title: "The docs", section: "waiting" }] }] };
    await app.host.send("app.daemonPush", { type: "brain_snapshot", brain: { ...brain(), work_list: together } });
    app.onDialog((dialog) => (dialog.buttons.includes("Show on its own") ? "Show on its own" : null));
    await app.press("id:work-menu");
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_shown_set").length === 3);
    expect(framesOf(app.host.posts(), "brain_work_shown_set")[2]).toMatchObject({ id: "w-run", name: "with", text: "" });
  }, 20_000);

  test("a computer from before things is not offered what it cannot do: no Move to…, no Show on its own", async () => {
    const list = { needs: [], fresh: [], stuck: [], waiting: [{ id: "w-docs", title: "The docs" }], progress: [{ id: "w-run", title: "ship the beta", works: ["w-run", "w-other"] }] };
    const app = await workApp({ brain: { ...brain(), work_list: list } });
    await openWork(app, "w-run");
    let menu: string[] = [];
    app.onDialog((dialog) => ((menu = dialog.buttons), null));
    await answering(app, () => app.press("id:work-menu"));
    await app.waitUntil(() => menu.length > 0);
    expect(menu).toContain("Rename");
    expect(menu).not.toContain("Move to…");
    expect(menu).not.toContain("Show on its own");
    expect(app.shows("id:work-thing-link")).toBe(false);
  }, 20_000);

  test("⋯ › Kind sends the kind the person counts the Work under", async () => {
    const app = await workApp({ brain: brain(), replies: { brain_work_shown_set: { type: "brain_work_shown_set", work_id: "w-run" } } });
    await openWork(app, "w-run");
    app.onDialog((dialog) => dialog.buttons.find((button) => button.startsWith("Kind")) ?? (dialog.buttons.includes("Fix") ? "Fix" : null));
    await app.press("id:work-menu");
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_shown_set").length === 1);
    expect(framesOf(app.host.posts(), "brain_work_shown_set")[0]).toMatchObject({ id: "w-run", name: "kind", text: "fix" });
    await app.waitFor("text:Counted as Fix");
  }, 20_000);

  test("a closed Work's page is its thread too, with no composer: Ask Brain is at its foot", async () => {
    const at = now();
    const work = { work_id: "w-old", revision: 9, title: "rename-the-app", status: "done", created_at: at, updated_at: at, worker_sessions: [],
      thread: [{ id: "work:w-old", kind: "dispatch", at, text: "Rename the app to Mewla everywhere." }, { id: "c1", kind: "system", at, state: "done" }] };
    const app = await workApp({ brain: brain(), replies: { brain_work_detail: { type: "brain_work_detail", work } } });
    await openWork(app, "w-old");
    await app.waitFor("id:work-process");
    expect(app.count("id:work-detail >> id:composer")).toBe(0);
    expect(app.shows("id:work-ask-brain")).toBe(true);
    await openFullLog(app);
    await app.waitFor("id:work-thread-updates");
    await app.press("id:work-thread-updates");
    await app.waitUntil(() => app.texts().some((t) => t.includes("Rename the app to Mewla everywhere.")));
    expect(app.count("id:work-process-page >> id:composer")).toBe(0);
  }, 30_000);

  test("Work detail's head: the title and the meta line; the project small above it only in Process", async () => {
    const app = await workApp();
    await openWork(app, "w-run");
    await app.waitFor("id:work-state");
    expect(app.texts()).toContain("ship the beta");
    expect(app.shows("id:work-eyebrow")).toBe(false);
    // The ways to move it on are in ⋯; Ask Brain is at the page's foot, not there too.
    let items: string[] = [];
    app.onDialog((dialog) => ((items = dialog.buttons), null));
    await answering(app, () => app.press("id:work-menu"));
    await app.waitUntil(() => items.length > 0);
    for (const label of ["Snooze 1 hour", "Stop"]) expect(items).toContain(label);
    expect(items).not.toContain("Ask Brain about this");
    await openFullLog(app);
    await app.waitFor("id:work-eyebrow");
    expect(app.texts()).toContain("perpetuo");
  }, 20_000);

  test("the Work file its Worker writes into is a row with the file's name, and opens the file", async () => {
    const file = { id: "wf-run", project: "perpetuo", path: "perpetuo/ship-the-beta.md", title: "Ship the beta", mtime: now(), body: "# Ship the beta\n\nRelease checks.\n",
      frontmatter: { id: "wf-run", created: now(), worker_session: "%7" } };
    const app = await workApp({ brain: brain(), work_items: [file] });
    await openProcess(app, "w-run");
    await app.waitFor("id:work-file", { timeout: 10_000 });
    expect(app.texts()).toContain("ship-the-beta.md");
    await app.press("id:work-file");
    await app.waitFor("id:work-file-page");
  }, 20_000);

  test("Stop asks with the Work's title, and only then tells Brain", async () => {
    const app = await workApp();
    await openWork(app, "w-run");
    await app.waitFor("id:work-menu");
    app.onDialog((dialog) => (dialog.title === "Stop “ship the beta”?" || dialog.buttons.includes("Stop") ? "Stop" : null));
    await answering(app, () => app.press("id:work-menu"));
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_action").length === 1);
    expect(framesOf(app.host.posts(), "brain_work_action")[0]).toMatchObject({ id: "w-run", action: "stop" });
  }, 20_000);

  test("an open Work's page has no composer either: Ask Brain is where it was, and the answers stay on the page", async () => {
    const app = await workApp();
    await openWork(app, "w-q");
    await app.waitFor("id:work-ask");
    expect(app.count("id:work-detail >> id:composer")).toBe(0);
    expect(app.shows("id:work-ask-brain")).toBe(true);
    expect(app.texts()).not.toContain("Ask Brain about this");
  }, 20_000);

  test("a result that came back is accepted with one tap and its unread mark is cleared on opening", async () => {
    const app = await workApp();
    await openWork(app, "w-back");
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_read").length > 0);
    expect(framesOf(app.host.posts(), "brain_work_read")[0]).toMatchObject({ id: "w-back" });
    await app.press("id:work-action-close");
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_action").length === 1);
    expect(framesOf(app.host.posts(), "brain_work_action")[0]).toMatchObject({ id: "w-back", action: "close" });
  }, 20_000);

  test("a closed Work reads from its outcomes: Closed when one is unmet, in checklist order, each proof at its right (owner 12-09, V3)", async () => {
    const at = now();
    const pr = { key: "https://github.com/o/pay/pull/101", kind: "pull_request", url: "https://github.com/o/pay/pull/101", name: "#101", repo: "o/pay", number: 101, state: "merged", at };
    const doc = { key: "/home/me/worklog/RESULT.md", kind: "document", path: "/home/me/worklog/RESULT.md", name: "RESULT.md", at };
    const other = { key: "https://example.com/other", kind: "page", url: "https://example.com/other", name: "example.com/other", at };
    const outcomes = [
      { id: "a", text: "每条付款链的全链路证明通过", weight: 2, state: "done", proof: [pr.key] },
      { id: "b", text: "S8 相关用例在 main 上转为通过", weight: 1, state: "todo" },
      { id: "c", text: "在 RESULT.md 写入结果段", weight: 1, state: "done", proof: [doc.key, "gone"] },
    ];
    const app = await workApp({ brain: brain(), replies: { brain_work_detail: { type: "brain_work_detail", work: {
      work_id: "w-old", revision: 9, title: "pay-all-chains", status: "done", created_at: at, updated_at: at, worker_sessions: [],
      progress: { stage: "moving", percent: 80, outcomes }, deliverables: [pr, doc, other],
      thread: [{ id: "w1", kind: "worker", at, session_id: "%3", name: "payer", state: "done", text: "Merged #101; RESULT.md written." }],
    } } } });
    await openWork(app, "w-old");
    await app.waitFor("id:work-outcomes");
    expect(app.texts()).toContain("Closed");
    expect(app.count("id:work-sentence")).toBe(0);
    expect(app.texts("id:work-steps")).toContain("2/3");
    const texts = app.texts();
    expect(texts.indexOf("S8 相关用例在 main 上转为通过")).toBeGreaterThan(texts.indexOf("每条付款链的全链路证明通过"));
    expect(app.count("id:work-outcome")).toBe(1);
    expect(app.count("id:work-outcome-done")).toBe(2);
    // Each outcome's proof at its right; under the checklist (round 3): the latest report, and the one file no
    // outcome claims, each one tap away; the files an outcome names are not listed twice.
    expect(app.count("id:work-proof-pull_request")).toBe(1);
    expect(app.count("id:work-proof-document")).toBe(1);
    expect(app.count("id:work-proof-page")).toBe(0);
    expect(app.texts()).toContain("#101");
    const after = app.texts();
    expect(after.indexOf("Latest report")).toBeGreaterThan(after.indexOf("在 RESULT.md 写入结果段"));
    expect(after.indexOf("Merged #101; RESULT.md written.")).toBeGreaterThan(after.indexOf("Latest report"));
    expect(app.count("id:work-report")).toBe(1);
    expect(app.count("id:work-deliverable-page")).toBe(1);
    expect(app.count("id:work-deliverable-pull_request")).toBe(0);
    expect(app.count("id:work-deliverable-document")).toBe(0);
    await app.press("id:work-proof-pull_request");
    await app.waitUntil(() => app.openedUrls().includes(pr.url));
    await openFullLog(app);
    await app.waitFor("id:work-deliverables");
    expect(app.count("id:work-deliverable-page")).toBe(1);
  }, 20_000);

  test("needs you: the ask, then what is not done, and what is done folded; opened, it stays open while snapshots come", async () => {
    const daemon = brain();
    const outcomes = [...Array(6)].map((_, i) => ({ id: `d${i}`, text: `第 ${i + 1} 项已经上线`, weight: 1, state: "done" }))
      .concat([{ id: "o", text: "登录后平台自动保存该登录", weight: 1, state: "doing" }]);
    (daemon.current_work[0] as Record<string, unknown>).progress = { stage: "moving", percent: 90, outcomes };
    const app = await workApp({ brain: daemon });
    await openWork(app, "w-q");
    await app.waitFor("id:work-ask");
    const texts = app.texts();
    expect(app.count("id:work-sentence")).toBe(0);
    expect(texts.indexOf("Which name do we ship?")).toBeLessThan(texts.indexOf("登录后平台自动保存该登录"));
    expect(app.count("id:work-outcome-done")).toBe(0);
    await app.press("id:work-done-fold");
    await app.waitUntil(() => app.count("id:work-outcome-done") === 6);
    await app.host.send("app.daemonPush", { type: "brain_snapshot", brain: { ...daemon, current_work: daemon.current_work.map((w) => ({ ...w, updated_at: new Date().toISOString() })) } });
    await app.wait(400);
    expect(app.count("id:work-outcome-done")).toBe(6);
  }, 20_000);
});

describe("Process in place (owner 12-09)", () => {
  const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
  const pr = (number: number, at: string) => ({ key: `pr:o/perpetuo#${number}`, kind: "pull_request", url: `https://github.com/o/perpetuo/pull/${number}`, name: `#${number}`, repo: "o/perpetuo", number, state: "merged", at });
  const live = (id = "%7") => ({ session_id: id, name: "release", provider: "claude", state: "running", summary: "Running the release checks", phase: "verifying", live: true, joined_at: ago(400), updated_at: ago(1) });
  const sessions = [{ id: "%7", name: "release", status: "running", phase: "verifying", summary: "Running the release checks", command: "claude", provider: "claude", cwd: "/home/me/perpetuo", updated_at: Date.now() }];
  const steps = [
    { at: ago(300), kind: "delivered", text: "补好失败路径", session_id: "%7" },
    { at: ago(240), kind: "sent_back", text: "路由 4 付款准备失败", note: "需重新证明", session_id: "%7" },
    { at: ago(120), kind: "delivered", text: "四个 PR 合并，fork 套件全过", session_id: "%7" },
    { at: ago(60), kind: "asked", text: "主网 fork 套件通过", note: "Sepolia 用哪把 key", session_id: "%7" },
    { at: ago(30), kind: "delivered", text: "补仓实测通过", session_id: "%7" },
  ];
  const work = (extra: Record<string, unknown> = {}) => ({ work_id: "w-run", revision: 3, title: "ship-the-beta", status: "running", created_at: ago(400), updated_at: ago(1), worker_sessions: [live()],
    shown: { title: "发布测试版", line: "运维层与 SDK 验证进行中", status: "active", steps }, thread: [
      { id: "e1", kind: "worker", at: ago(31), session_id: "%7", name: "release", state: "done", text: "Fork suite green on main; Sepolia refill verified." }],
    deliverables: [pr(12, ago(150))], ...extra });
  async function processApp(detail = work()) {
    const daemon = brain();
    (daemon.current_work[1] as Record<string, unknown>).worker_sessions = [live()];
    return workApp({ brain: daemon, worker_sessions: sessions, replies: { brain_work_detail: { type: "brain_work_detail", work: detail } } });
  }

  test("Process opens under the outcomes, never a deeper page: the newest rounds with Earlier folded above them, the running Worker last with the one Session button; it folds again", async () => {
    const app = await processApp();
    await openWork(app, "w-run");
    await app.waitFor("id:work-process");
    expect(app.count("id:work-round")).toBe(0);
    const head = app.layout("id:work-process")!;
    await app.press("id:work-process");
    await app.waitFor("id:work-round-live");
    // Still the Work's page: the head, Ask Brain and the page above are all there.
    expect(app.shows("id:work-detail")).toBe(true);
    expect(app.shows("id:work-ask-brain")).toBe(true);
    expect(app.layout("id:work-process")!.y).toBe(head.y);
    // Five rounds and the running Worker's row: the newest two rows, the rest folded.
    expect(app.count("id:work-round")).toBe(1);
    expect(app.texts()).toContain("Earlier (4)");
    expect(app.texts()).toContain("补仓实测通过");
    expect(app.texts()).toContain("运维层与 SDK 验证进行中");
    expect(app.texts()).not.toContain("路由 4 付款准备失败");
    expect(app.count("id:work-round-session-live")).toBe(1);
    expect(app.layout("id:work-process-body")!.y).toBeGreaterThan(head.y);
    await app.press("id:work-process-earlier");
    await app.waitUntil(() => app.count("id:work-round") === 5);
    // The sent-back round keeps its one line; the running Worker's is the list's one Session button (owner 12-17).
    expect(app.texts()).toContain("需重新证明");
    expect(app.count("id:work-round-note")).toBe(2);
    expect(app.count("id:work-round-session")).toBe(0);
    expect(app.count("id:work-round-session-live")).toBe(1);
    // One list: every round's text starts at the running row's text column, every time ends at the Session button's edge.
    const column = app.layout("text:运维层与 SDK 验证进行中")!.x;
    const edge = (() => { const b = app.layout("id:work-round-session-live")!; return b.x + b.width; })();
    for (const text of ["补好失败路径", "路由 4 付款准备失败", "补仓实测通过"]) expect(Math.abs(app.layout(`text:${text}`)!.x - column)).toBeLessThan(1);
    const times = app.texts().filter((t) => /^\d{1,2}:\d{2}/.test(t));
    expect(times.length).toBeGreaterThanOrEqual(5);
    for (const t of times) { const box = app.layout(`text:${t}`)!; expect(Math.abs(box.x + box.width - edge)).toBeLessThan(1); }
    await app.press("id:work-process-earlier");
    await app.waitUntil(() => app.count("id:work-round") === 1);
    await app.press("id:work-process");
    await app.waitUntil(() => !app.shows("id:work-process-body"));
    expect(app.layout("id:work-process")!.y).toBe(head.y);
  }, 20_000);

  test("a pull request chip opens it and Back finds Process still open; the running Worker's Session opens and Back is the same; leaving the Work and coming back keeps it open this session", async () => {
    const app = await processApp();
    await openWork(app, "w-run");
    await app.waitFor("id:work-process");
    await app.press("id:work-process");
    await app.press("id:work-process-earlier");
    await app.waitUntil(() => app.count("id:work-round") === 5);
    // The round the pull request came with: it is its chip.
    expect(app.count("id:work-round-chip-pull_request")).toBe(1);
    await app.press("id:work-round-chip-pull_request");
    await app.waitUntil(() => app.openedUrls().includes("https://github.com/o/perpetuo/pull/12"));
    expect(app.count("id:work-round")).toBe(5);
    await app.press("id:work-round-session-live");
    await app.waitFor("id:session-status");
    // The way back: the Session names its Work in a bar under the header, and it opens that Work.
    await app.waitFor("id:session-work-bar");
    expect(app.texts()).toContain("ship the beta");
    await app.back();
    await app.waitFor("id:work-process-body");
    expect(app.count("id:work-round")).toBe(5);
    // Away and back: as it was left.
    await app.back();
    await app.waitFor("id:home-header");
    await openWork(app, "w-run");
    await app.waitFor("id:work-process-body");
    expect(app.count("id:work-round")).toBe(5);
  }, 25_000);

  test("a row opens its full text and the Worker's report in a sheet, with its Session one tap away", async () => {
    const app = await processApp();
    await openWork(app, "w-run");
    await app.waitFor("id:work-process");
    await app.press("id:work-process");
    await app.waitFor("id:work-round");
    await app.press("id:work-round-open >> nth=0");
    await app.waitFor("id:work-step-sheet");
    expect(app.texts()).toContain("补仓实测通过");
    expect(app.texts()).toContain("Fork suite green on main; Sepolia refill verified.");
    await app.press("id:work-step-session");
    await app.waitFor("id:session-status");
    await app.press("id:session-work-bar");
    await app.waitFor("id:work-detail");
  }, 20_000);

  test("a Work judged before steps shows lines counted from its thread: what you said, each delivery, how it ended; Brain's words stay out", async () => {
    const at = ago(50);
    const app = await processApp(work({
      shown: { title: "发布测试版", line: "x y z w", status: "active" }, worker_sessions: [],
      thread: [
        { id: "p1", kind: "person", at: ago(90), text: "测试版能今天发吗？" },
        { id: "j1", kind: "dispatch", at: ago(89), session_id: "%7", name: "release", text: "# Ship" },
        { id: "e1", kind: "worker", at, session_id: "%7", name: "release", state: "done", text: "Checkout flake fixed in #12.", files: ["pr:o/perpetuo#12"] },
        { id: "u1", kind: "updates", at: ago(40), lines: [{ at: ago(45), text: "结账偶发失败已修好" }, { at: ago(40), text: "结账偶发失败已修好，正在发布" }] },
        { id: "b1", kind: "brain", at: ago(30), text: "Brain's private shorthand." },
      ],
    }));
    await openWork(app, "w-run");
    await app.waitFor("id:work-process");
    await app.press("id:work-process");
    await app.waitFor("id:work-line");
    expect(app.count("id:work-line")).toBe(4);
    expect(app.texts()).toContain("测试版能今天发吗？");
    expect(app.texts()).toContain("Started");
    expect(app.texts()).toContain("Delivered");
    expect(app.texts().filter((t) => t.startsWith("结账偶发失败已修好"))).toHaveLength(1);
    expect(app.texts()).not.toContain("Brain's private shorthand.");
    expect(app.count("id:work-round-chip-pull_request")).toBe(1);
  }, 20_000);

  test("a Work judged before steps with its Worker running (owner 12-17): Started, then the running row with the judge's line once, both in one text column, the time and the Session button on one right edge", async () => {
    const now = "网页端已完成；手机端标题代码已写，正在跑检查和测试。";
    const app = await processApp(work({
      shown: { title: "发布测试版", line: now, status: "active" },
      thread: [
        { id: "j1", kind: "dispatch", at: ago(12), session_id: "%7", name: "release", text: "# Ship" },
        { id: "u1", kind: "updates", at: ago(1), lines: [{ at: ago(1), text: now }] },
      ],
      deliverables: [],
    }));
    await openWork(app, "w-run");
    await app.waitFor("id:work-process");
    await app.press("id:work-process");
    await app.waitFor("id:work-round-live");
    expect(app.count("id:work-line")).toBe(1);
    expect(app.texts().filter((t) => t === now)).toHaveLength(1);
    expect(app.texts().some((t) => t.startsWith("Since"))).toBe(false);
    expect(app.count("id:work-round-session")).toBe(0);
    expect(app.count("id:work-round-session-live")).toBe(1);
    const started = app.layout("text:Started")!;
    const line = app.layout(`text:${now}`)!;
    expect(Math.abs(started.x - line.x)).toBeLessThan(1);
    const time = app.texts().find((t) => /^\d{1,2}:\d{2}/.test(t))!;
    const at = app.layout(`text:${time}`)!;
    const button = app.layout("id:work-round-session-live")!;
    expect(Math.abs(at.x + at.width - (button.x + button.width))).toBeLessThan(1);
    // The button sits on the row's first line, not under it.
    expect(button.y).toBeLessThan(line.y + 10);
    await app.press("id:work-round-session-live");
    await app.waitFor("id:session-status");
  }, 20_000);

  test("a Worker that started and stopped with nothing delivered still has its Session one tap away: Started opens the sheet (owner 12-17)", async () => {
    const stopped = [{ ...live(), state: "stopped", live: false }];
    const daemon = brain();
    (daemon.current_work[1] as Record<string, unknown>).worker_sessions = stopped;
    const app = await workApp({ brain: daemon, worker_sessions: [{ ...sessions[0]!, status: "stopped" }], replies: { brain_work_detail: { type: "brain_work_detail", work: work({
      shown: { title: "发布测试版", line: "", status: "active" }, worker_sessions: stopped,
      thread: [
        { id: "j1", kind: "dispatch", at: ago(30), session_id: "%7", name: "release", text: "# Ship" },
        { id: "s1", kind: "system", at: ago(20), session_id: "%7", state: "stopped" },
      ],
      deliverables: [],
    }) } } });
    await openWork(app, "w-run");
    await app.waitFor("id:work-process");
    await app.press("id:work-process");
    await app.waitFor("id:work-line");
    expect(app.count("id:work-round-live")).toBe(0);
    expect(app.count("id:work-round-open")).toBe(2);
    await app.press("text:Started");
    await app.waitFor("id:work-step-sheet");
    expect(app.texts().filter((t) => t === "Started")).toHaveLength(2);
    await app.press("id:work-step-session");
    await app.waitFor("id:session-status");
  }, 20_000);

  test("a closed Work has Process and its Full log too", async () => {
    const at = ago(10);
    const daemon = { brain: brain(), replies: { brain_work_detail: { type: "brain_work_detail", work: {
      work_id: "w-old", revision: 4, title: "rename-the-app", status: "done", created_at: ago(500), updated_at: at, worker_sessions: [],
      shown: { title: "改名", status: "done", steps: [{ at: ago(20), kind: "accepted", text: "全部改完", note: "Brain 收下", session_id: "%5" }] }, thread: [{ id: "e1", kind: "worker", at: ago(21), state: "done", text: "Renamed." }], deliverables: [] } } } };
    const app = await workApp(daemon);
    await openWork(app, "w-old");
    await app.waitFor("id:work-process");
    await app.press("id:work-process");
    await app.waitFor("id:work-round");
    expect(app.texts()).toContain("全部改完");
    await openFullLog(app);
    expect(app.shows("id:work-log-page")).toBe(true);
  }, 20_000);
});

describe("Ask Brain (owner 12-09: the Work page has no composer)", () => {
  // Brain's thread is known: its composer holds that thread's draft. Brain answers what it is sent.
  const daemon = () => ({ brain: { ...brain(), chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude" } }, admitsInput: { reply: "On it." } });
  const sends = (app: Awaited<ReturnType<typeof workApp>>) => framesOf(app.host.posts(), "send_input");
  /** Work detail from the tray's row, pushed over home, which stays as it was under it. */
  async function askFromTray(app: Awaited<ReturnType<typeof workApp>>) {
    await app.press("id:state-control");
    await app.press("id:tray-waiting-toggle");
    await app.waitFor("text:fix sync");
    await app.press("text:fix sync");
    await app.waitFor("id:work-detail");
    await app.press("id:work-ask-brain");
    await app.waitFor("id:home-header");
  }

  test("Ask Brain opens Brain's chat with the Work attached; what was typed stays, and nothing is sent by the press", async () => {
    const app = await workApp(daemon());
    await app.type("id:composer", "also check the logs");
    await app.waitUntil(() => app.value("id:composer") === "also check the logs");
    await askFromTray(app);
    await app.waitFor("id:about-work-chip");
    expect(app.texts()).toContain("fix sync");
    expect(app.value("id:composer")).toBe("also check the logs");
    await app.wait(300);
    expect(sends(app)).toHaveLength(0);
  }, 20_000);

  test("the message goes with the Work: Brain reads it about that Work, the bubble shows the words under the Work's title, the chip leaves", async () => {
    const app = await workApp(daemon());
    await openWork(app, "w-back");
    await app.press("id:work-ask-brain");
    await app.waitFor("id:about-work-chip");
    await app.type("id:composer", "redo it with the new prompt");
    await app.waitUntil(() => app.value("id:composer") === "redo it with the new prompt");
    await app.press("id:send");
    await app.waitUntil(() => sends(app).length === 1);
    expect(sends(app)[0]).toMatchObject({ text: "redo it with the new prompt", work_id: "w-back" });
    await app.waitFor("text:On it.");
    expect(app.shows("id:about-work-chip")).toBe(false);
    expect(app.count("id:user-message-work")).toBe(1);
    expect(app.texts().filter((t) => /^Re: |\(work /.test(t))).toEqual([]);
    // The Work's title above the words opens the Work.
    await app.press("id:user-message-work");
    await app.waitFor("id:work-detail");
  }, 20_000);

  test("the chip and the message's pill wear the Work's own state dot, never the layers picture: red when it asks of you, ink while it runs, the quiet ring otherwise", async () => {
    const app = await workApp(daemon());
    for (const [id, dot] of [["w-q", "seal"], ["w-run", "ink"], ["w-back", "ring"]] as const) {
      await openWork(app, id);
      await app.press("id:work-ask-brain");
      await app.waitFor("id:about-work-chip");
      expect(app.count(`id:about-work-chip >> id:state-dot-${dot}`)).toBe(1);
      expect(app.count("id:about-work-chip >> id:state-dot-ok")).toBe(0);
      await app.press("id:about-work-remove");
    }
    await openWork(app, "w-q");
    await app.press("id:work-ask-brain");
    await app.waitFor("id:about-work-chip");
    await app.type("id:composer", "which one?");
    await app.waitUntil(() => app.value("id:composer") === "which one?");
    await app.press("id:send");
    await app.waitFor("id:user-message-work");
    expect(app.count("id:user-message-work >> id:state-dot-seal")).toBe(1);
  }, 30_000);

  test("× takes the Work off: the message goes plain", async () => {
    const app = await workApp(daemon());
    await openWork(app, "w-back");
    await app.press("id:work-ask-brain");
    await app.waitFor("id:about-work-chip");
    await app.press("id:about-work-remove");
    await app.type("id:composer", "never mind");
    await app.waitUntil(() => app.value("id:composer") === "never mind");
    await app.press("id:send");
    await app.waitUntil(() => sends(app).length === 1);
    expect(sends(app)[0].work_id).toBeUndefined();
  }, 20_000);
});

describe("a Calendar run's Work file", () => {
  const work = {
    id: "wf-1", project: "calendar", path: "calendar/wf-1.md", title: "Daily digest", mtime: "2026-07-17T03:01:00Z",
    body: "# Daily digest\n\nRead the three papers.\n\n## Calendar metadata\n- item: c1\n",
    frontmatter: { id: "wf-1", kind: "calendar_action", created: "2026-07-17T03:00:00Z", extra: { calendar_item_id: "c1", calendar_run_id: "r1" } },
  };
  const calendarItem = item("Paper digest", 20, { id: "c1", kind: "scheduled_action", due_at: new Date(Date.now() + 20 * 3_600_000).toISOString(), action_instruction: "Read papers.", source_thread_id: "t1",
    runs: [{ id: "r1", status: "completed", scheduled_for: "2026-07-17T03:00:00Z", started_at: "2026-07-17T03:00:00Z", work_id: "wf-1", result_preview: "Three papers read." }] });

  test("opens from its run, reads without the metadata, saves an edit and marks it done", async () => {
    const app = await open(APP, { host: phoneHost({ calendar_items: [calendarItem], work_items: [work] }), storage: paired, platform: "android", network: expoTokenService });
    await app.host.send("links.open", { url: "mewla://calendar?id=c1" });
    // The run's time in the phone's zone: the page has redrawn with it (a slow runner gets the zone late).
    await app.waitFor("text:Fri, Jul 17, 11:00 AM · Done", { timeout: 10_000 });
    await app.press("id:run-r1");
    await app.waitFor("id:open-work-file", { timeout: 10_000 });
    await app.press("id:open-work-file");
    await app.waitFor("id:work-file-page");
    expect(app.texts()).toContain("Read the three papers.");
    expect(app.texts().join(" ")).not.toContain("Calendar metadata");
    await app.press("id:work-file-edit");
    await app.waitFor("id:work-file-body");
    await app.type("id:work-file-body", " Also the fourth.");
    await app.waitUntil(() => framesOf(app.host.posts(), "write_work_item").length === 1);
    expect(String(framesOf(app.host.posts(), "write_work_item")[0].body)).toContain("Also the fourth.");
    expect(framesOf(app.host.posts(), "write_work_item")[0]).toMatchObject({ id: "wf-1", base_mtime: "2026-07-17T03:01:00.000Z" });
    await app.waitFor("text:Saved");
    await app.press("id:work-file-done");
    await app.waitUntil(() => framesOf(app.host.posts(), "write_work_item").length === 2);
    expect((framesOf(app.host.posts(), "write_work_item")[1].frontmatter as Record<string, unknown>).done).toBeTruthy();
  }, 25_000);

  async function openWorkFile(daemon: Record<string, unknown>) {
    const app = await open(APP, { host: phoneHost({ calendar_items: [calendarItem], work_items: [work], ...daemon }), storage: paired, platform: "android", network: expoTokenService });
    await app.host.send("links.open", { url: "mewla://calendar?id=c1&run=r1" });
    await app.waitFor("id:calendar-run-page", { timeout: 10_000 });
    // The run's time in the phone's zone: the page has redrawn with it, so the press is not lost to that redraw (a slow runner gets the zone late).
    await app.waitFor("text:Fri, Jul 17, 11:00 AM · Done", { timeout: 10_000 });
    await app.waitFor("id:open-work-file", { timeout: 10_000 });
    await app.press("id:open-work-file");
    await app.waitFor("id:work-file-page", { timeout: 10_000 });
    return app;
  }

  test("a link with its run opens the run; the Work file's From Calendar goes back to that run", async () => {
    const app = await openWorkFile({});
    await app.waitFor("id:work-file-calendar-link", { timeout: 10_000 });
    await app.press("id:work-file-calendar-link");
    await app.waitFor("id:calendar-run-page");
    await app.wait(300);
    expect(app.shows("id:work-file-page")).toBe(false);
  }, 25_000);

  // FINAL-VERIFY 6387f88f m3 143/141: the computer's echo of the page's own save came before the
  // save's answer and was taken for someone else's newer version; autosave then stopped.
  test("its own autosave is never a newer version on the server, and the next edit saves too", async () => {
    const app = await openWorkFile({});
    await app.press("id:work-file-edit");
    await app.waitFor("id:work-file-body");
    await app.type("id:work-file-body", " XYZ");
    await app.waitUntil(() => framesOf(app.host.posts(), "write_work_item").length === 1, { timeout: 10_000 });
    await app.waitFor("text:Saved", { timeout: 10_000 });
    await app.wait(300);
    expect(app.shows("id:work-file-newer")).toBe(false);
    await app.type("id:work-file-body", "Q");
    await app.waitUntil(() => framesOf(app.host.posts(), "write_work_item").length === 2, { timeout: 10_000 });
    await app.waitFor("text:Saved", { timeout: 10_000 });
    await app.wait(300);
    expect(app.shows("id:work-file-newer")).toBe(false);
    expect(String(framesOf(app.host.posts(), "write_work_item")[1].body)).toContain("XYZQ");
  }, 25_000);

  // An edit while the autosave is out leaves the page "unsaved" before the save's echo is decided: that echo is still
  // the page's own, never a newer version (which would also hold every later save).
  test("an edit while its autosave is out: the save's echo is still its own, and the edit saves next", async () => {
    const app = await openWorkFile({ work_write_reply_ms: 400 });
    await app.press("id:work-file-edit");
    await app.waitFor("id:work-file-body");
    await app.type("id:work-file-body", " XYZ");
    await app.waitUntil(() => framesOf(app.host.posts(), "write_work_item").length === 1, { timeout: 10_000 });
    await app.type("id:work-file-body", "Q");
    await app.waitUntil(() => framesOf(app.host.posts(), "write_work_item").length === 2, { timeout: 10_000 });
    await app.waitFor("text:Saved", { timeout: 10_000 });
    expect(app.shows("id:work-file-newer")).toBe(false);
    expect(String(framesOf(app.host.posts(), "write_work_item")[1].body)).toContain("XYZQ");
  }, 25_000);

  test("a change made on the computer while an edit is unsaved asks before loading it", async () => {
    const app = await openWorkFile({});
    await app.press("id:work-file-edit");
    await app.waitFor("id:work-file-body");
    await app.type("id:work-file-body", " mine");
    await app.host.send("app.daemonPush", { type: "work_item_changed", id: "wf-1", work_item: { ...work, body: work.body + "theirs\n", mtime: new Date(Date.now() + 60_000).toISOString() } });
    await app.waitFor("id:work-file-newer", { timeout: 10_000 });
    await app.wait(1_000);
    expect(framesOf(app.host.posts(), "write_work_item")).toHaveLength(0);
  }, 25_000);

  // FINAL-VERIFY 6387f88f m3 142: Delete removed the file, then said "Delete failed. cannot read
  // property 'frontmatter' of undefined" and stayed.
  test("Delete removes the file and leaves the page", async () => {
    const app = await openWorkFile({});
    app.onDialog(() => "Delete");
    await app.press("id:work-file-delete");
    await app.waitUntil(() => framesOf(app.host.posts(), "delete_work_item").length === 1, { timeout: 10_000 });
    await app.waitUntil(() => !app.shows("id:work-file-page"), { timeout: 10_000 });
    expect(app.texts().join(" ")).not.toContain("Delete failed");
  }, 25_000);

  // FINAL-VERIFY 6387f88f m3 136/132: removed on the computer while open, the page kept the old body.
  test("a file removed on the computer while its page is open says Work item not found", async () => {
    const app = await openWorkFile({});
    await app.waitFor("text:Read the three papers.");
    await app.host.send("app.daemonPush", { type: "work_item_deleted", id: "wf-1", path: "calendar/wf-1.md" });
    await app.waitFor("text:Work item not found", { timeout: 10_000 });
    expect(app.shows("id:work-file-delete")).toBe(false);
    expect(app.texts()).not.toContain("Read the three papers.");
  }, 25_000);

  test("a save the computer refuses says so, in its words", async () => {
    const app = await openWorkFile({ replies: { write_work_item: { type: "error", message: "disk is full" } } });
    await app.press("id:work-file-edit");
    await app.waitFor("id:work-file-body");
    await app.type("id:work-file-body", " Also the fourth.");
    await app.waitFor("text:Save failed. disk is full", { timeout: 10_000 });
  }, 25_000);

  test("a link in the file opens: a web page in the browser, a path in Brain's file preview, and Back returns to the file", async () => {
    const linked = { ...work, body: "# Daily digest\n\nSee [the paper](https://example.com/paper) and [my notes](/home/me/worklog/notes.md).\n" };
    const host_worker = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: 1_762_840_800_000, process_id: 4242 };
    const app = await openWorkFile({ work_items: [linked], brain: { chat_thread_id: "t-now", host_worker } });
    await app.waitFor("text:the paper", { timeout: 10_000 });
    await app.press("text:the paper");
    await app.waitUntil(() => app.openedUrls().includes("https://example.com/paper"));
    await app.press("text:my notes");
    await app.waitFor("id:file-preview", { timeout: 10_000 });
    await app.back();
    await app.waitFor("id:work-file-page");
  }, 25_000);
});
