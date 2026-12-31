import { describe, expect, open, test } from "nsh/test";
import { framesOf, paired, phoneHost, pressUntil } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";
const brain = { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: "2026-11-11T07:00:00.000Z" } };
const SIGN_IN = { id: "p-1", kind: "permission", provider: "claude", title: "Sign in to GitHub?", request: "gh auth login", options: [{ number: 1, label: "Yes", selected: true }, { number: 2, label: "No" }] };
const session = (id: string, patch: Record<string, unknown> = {}) => ({ id, name: id, status: "blocked", cwd: "/home/me/mewla", command: "claude", provider: "claude", updated_at: Date.now(), ...patch });
const approval = (id: string, summary: string) => ({ id, tool: "Bash", summary, options: [{ id: "allow", label: "Allow", scope: "once" }, { id: "deny", label: "Deny", scope: "deny" }] });

// A permission's command is folded on its card: one tap shows it.
const unfolded = async (app: Awaited<ReturnType<typeof open>>, command: string) => {
  if (!app.texts().includes(command)) await app.press("id:request-show-command");
  await app.waitFor(`text:${command}`);
};

describe("requests in Brain's thread", () => {
  test("a delegated Session's approval is a card in Brain's thread; answering it seals it and the count drops", async () => {
    const app = await open(APP, {
      platform: "android", storage: paired,
      host: phoneHost({ brain, worker_sessions: [session("docs", { delegated: true, approvals: [approval("a1", "git push origin main")] })], replies: { approval_decision: { type: "approval_decided" } } }),
    });
    await app.waitFor("id:request-card", { timeout: 10_000 });
    expect(app.texts()).toContain("Approve");
    expect(app.texts()).toContain("1 needs you");
    await unfolded(app, "git push origin main");
    // A tap while the list still settles at its end only stops that scroll, as on a phone.
    await app.wait(500);
    await app.press("id:prompt-option-allow");
    await app.waitFor("id:request-sealed");
    expect(framesOf(app.host.posts(), "approval_decision").at(-1)).toMatchObject({ worker_id: "docs", id: "a1", option_id: "allow" });
    expect(app.shows("id:request-card")).toBe(false);
    expect(app.texts()).toContain("Approved");
    expect(app.texts()).not.toContain("1 needs you");
  }, 20_000);

  test("a delegated permission's card says the daemon's sentence with the command folded behind Show command; its row has no command and no one-tap", async () => {
    const asking = "Asks permission to run a command: Push the release branch.";
    const app = await open(APP, {
      platform: "android", storage: paired,
      host: phoneHost({ brain, worker_sessions: [session("docs", { delegated: true, asking, approvals: [approval("a1", "git push origin main")] })] }),
    });
    await app.waitFor("id:request-card", { timeout: 10_000 });
    expect(app.texts()).toContain(asking);
    expect(app.texts()).not.toContain("git push origin main");
    await app.press("id:request-show-command");
    await app.waitFor("id:request-command");
    expect(app.texts()).toContain("git push origin main");
    await app.press("id:state-control");
    await app.waitFor("id:tray-needs");
    expect(app.shows("id:tray-needs >> text:Run git push origin main")).toBe(false);
    expect(app.shows("id:tray-needs >> text:Approve")).toBe(false);
  }, 20_000);

  test("answering waits in place, never optimistic: the ring in the pressed button, \"Didn't reach Desk\" at the 8 s bound, the buttons back", async () => {
    const app = await open(APP, { platform: "android", storage: paired, clock: {}, host: phoneHost({ brain, worker_sessions: [session("docs", { delegated: true, approvals: [approval("a1", "git push origin main")] })] }) });
    await app.waitFor("id:request-card", { timeout: 10_000 });
    await app.wait(500);
    await app.press("id:prompt-option-allow");
    await app.wait(300);
    expect(app.shows("id:request-ring")).toBe(true);
    expect(app.texts()).not.toContain("Approved");
    expect(app.texts().some((text) => /Sending/.test(text))).toBe(false);
    await app.waitFor("id:request-failed", { timeout: 10_000 });
    expect(app.texts()).toContain("Didn't reach Desk");
    expect(app.shows("id:request-ring")).toBe(false);
    expect(app.enabled("id:prompt-option-allow")).toBe(true);
  }, 25_000);

  test("several open requests stack: the oldest open, the rest as rows; a row opens instead; one answered in Needs you leaves the thread too", async () => {
    const app = await open(APP, {
      platform: "android", storage: paired,
      host: phoneHost({ brain, worker_sessions: [
        session("docs", { delegated: true, approvals: [approval("a1", "git push origin main")] }),
        session("site", { delegated: true, approvals: [approval("a2", "npm publish")] }),
      ], replies: { approval_decision: { type: "approval_decided" } } }),
    });
    await app.waitFor("id:request-card", { timeout: 10_000 });
    expect(app.count("id:request-card")).toBe(1);
    expect(app.count("id:request-stacked")).toBe(1);
    await unfolded(app, "git push origin main");
    // The stacked row reads the ask as its tool row does; opening it swaps it with the open card.
    expect(app.texts()).toContain("Run npm publish");
    await pressUntil(app, "id:request-stacked", "text:Run git push origin main");
    await unfolded(app, "npm publish");
    expect(app.count("id:request-stacked")).toBe(1);
    // The tray's row of the other is answered there; the thread then holds the one left.
    await app.press("id:state-control");
    await app.waitFor("id:tray-needs");
    await app.press("id:tray-needs >> label:Run git push origin main, mewla");
    await app.press("id:tray-open-request >> id:prompt-option-allow");
    await app.waitUntil(() => app.texts("id:tray-answered").join().includes("Approved"));
    expect(app.shows("id:tray")).toBe(true);
    expect(framesOf(app.host.posts(), "approval_decision").at(-1)).toMatchObject({ worker_id: "docs", id: "a1" });
    await app.back();
    await app.waitUntil(() => !app.shows("id:tray"));
    await app.waitFor("id:request-card");
    await unfolded(app, "npm publish");
    expect(app.count("id:request-card")).toBe(1);
    expect(app.count("id:request-stacked")).toBe(0);
  }, 20_000);

  test("a stacked row is kept while the requests are made again (lead 11-13, RESULT-web-flicker): a tap spanning an update still opens it", async () => {
    const docs = session("docs", { delegated: true, approvals: [approval("a1", "git push origin main")] });
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain, worker_sessions: [docs, session("site", { delegated: true, approvals: [approval("a2", "npm publish")] })] }) });
    await app.waitFor("id:request-stacked", { timeout: 10_000 });
    await app.dragAndHold("id:request-stacked", { x: 0, y: 0 });
    // A new list (a new object for the other Session, the same requests): the row under the finger stays.
    await app.host.send("app.daemonPush", { type: "worker_session_updated", worker_session: { ...docs, updated_at: Date.now() + 1000, summary: "still waiting" } });
    await app.wait(400);
    await app.drop();
    await app.waitFor("id:request-card");
    await unfolded(app, "npm publish");
    expect(app.count("id:request-card")).toBe(1);
    expect(app.texts().filter((t) => t === "npm publish")).toHaveLength(1);
  }, 20_000);

  test("a cold start with requests open opens on the oldest, centred: the newest stacked rows wait below", async () => {
    const sessions = Array.from({ length: 20 }, (_, i) => session(`s${i}`, { delegated: true, approvals: [approval(`a${i}`, `step ${i} of the release`)] }));
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain, worker_sessions: sessions }) });
    await app.waitFor("id:request-card", { timeout: 10_000 });
    await app.wait(800);
    expect(app.count("id:request-stacked")).toBe(19);
    expect(app.shows("id:request-card")).toBe(true);
    // Centred, the thread's end (the newest stacked rows) is below: the jump control shows, with their count.
    await app.waitFor("id:jump-requests");
    expect(app.texts()).toContain("20");
  }, 20_000);

  test("answered on another device: the computer's record seals the card here at once, with who answered", async () => {
    const app = await open(APP, {
      platform: "android", storage: paired,
      host: phoneHost({ brain, worker_sessions: [session("docs", { delegated: true, approvals: [approval("a1", "git push origin main")] })] }),
    });
    await app.waitFor("id:request-card", { timeout: 10_000 });
    // With no sentence from the computer, the card still does not show the command in its place.
    expect(app.texts()).toContain("Asks for your OK.");
    expect(app.shows("id:request-command")).toBe(false);
    expect(app.shows("id:request-show-command")).toBe(true);
    await app.host.send("app.daemonPush", { type: "request_answered", request: {
      id: "approval:docs:a1", kind: "approval", session_id: "docs", work_id: "w1", asked: "git push origin main", answer: "Allow", outcome: "approved",
      by: { kind: "device", device_name: "Pixel 8" }, answered_at: new Date().toISOString(), anchor: { approval_id: "a1" },
    } });
    await app.waitFor("id:request-sealed");
    expect(app.shows("id:request-card")).toBe(false);
    expect(app.texts()).toContain("Approved");
    expect(app.texts()).toContain("git push origin main");
    await app.waitUntil(() => !app.texts().includes("1 needs you"));
  }, 20_000);

  // 0.4.28 gate (lane A f25/f26): Claude asked again, word for word, a question answered on another device. Same screen,
  // same prompt id; the card never came (Session "Blocked", tray "All quiet") until a reload. Each showing has its time.
  test("the same question asked again, after it was answered elsewhere, is a card again", async () => {
    const first = "2026-11-25T02:10:00.123Z", again = "2026-11-25T02:10:09.456Z";
    const asking = (askedAt: string) => session("docs", { delegated: true, prompt: { ...SIGN_IN, asked_at: askedAt } });
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain, worker_sessions: [asking(first)] }) });
    await app.waitFor("id:request-card", { timeout: 10_000 });
    await app.host.send("app.daemonPush", { type: "request_answered", request: {
      id: `prompt:docs:p-1:${Date.parse(first)}`, kind: "permission", session_id: "docs", work_id: "w1", title: "Sign in to GitHub?", asked: "gh auth login", answer: "Yes", outcome: "approved",
      by: { kind: "device", device_name: "Mewla Web" }, asked_at: first, answered_at: "2026-11-25T02:10:04.000Z", anchor: { prompt_id: "p-1" },
    } });
    await app.waitUntil(() => !app.shows("id:request-card"));
    await app.waitUntil(() => !app.texts().includes("1 needs you"));
    await app.host.send("app.daemonPush", { type: "worker_session_updated", worker_session: session("docs", { delegated: true, status: "running", updated_at: Date.now() + 1000 }) });
    await app.wait(300);
    await app.host.send("app.daemonPush", { type: "worker_session_updated", worker_session: { ...asking(again), updated_at: Date.now() + 2000 } });
    await app.waitFor("id:request-card", { timeout: 5_000 });
    await unfolded(app, "gh auth login");
    await app.waitFor("text:1 needs you");
  }, 20_000);

  test("a delegated Worker's request Brain answered leaves no line; the person's own answer leaves the foot once the thread moves on (owner 11-17)", async () => {
    const app = await open(APP, {
      platform: "android", storage: paired,
      host: phoneHost({ brain, worker_sessions: [session("docs", { delegated: true, approvals: [approval("a1", "go test ./relay"), approval("a2", "git push origin main")] })],
        conversations: { "brain-host": [{ id: "m-before", seq: 1, timestamp: new Date(Date.now() - 3_600_000).toISOString(), kind: "assistant_message", role: "assistant", body: "Docs is on the relay test." }] } }),
    });
    await app.waitFor("id:request-card", { timeout: 10_000 });
    const record = (id: string, summary: string, by: Record<string, unknown>, answeredAt: string) => ({ type: "request_answered", request: {
      id: `approval:docs:${id}`, kind: "approval", session_id: "docs", work_id: "w1", tool: "Bash", summary, asked: summary, answer: "Allow", outcome: "approved",
      by, answered_at: answeredAt, anchor: { approval_id: id },
    } });
    // Brain answered it: its own step in its thread says so, and nothing is left at the foot to clear.
    await app.host.send("app.daemonPush", record("a1", "go test ./relay", { kind: "brain", basis: "the brief" }, new Date().toISOString()));
    await app.waitUntil(() => !app.texts().includes("go test ./relay"));
    expect(app.count("id:request-sealed")).toBe(0);
    // The person's answer on another device seals the card here as one line.
    const answeredAt = new Date().toISOString();
    await app.host.send("app.daemonPush", record("a2", "git push origin main", { kind: "device", device_name: "Mewla Web" }, answeredAt));
    await app.waitFor("id:request-sealed");
    expect(app.count("id:request-sealed")).toBe(1);
    expect(app.texts()).toContain("Approved");
    // Brain's thread moves on: the answer is history, and the line above the composer goes.
    await app.waitUntil(() => framesOf(app.host.posts(), "codex_conversation_subscribe").some((frame) => frame.worker_id === "brain-host"));
    const subscription = framesOf(app.host.posts(), "codex_conversation_subscribe").filter((frame) => frame.worker_id === "brain-host").at(-1)!;
    const later = new Date(Date.parse(answeredAt) + 5_000).toISOString();
    await app.host.send("app.daemonPush", { type: "codex_conversation_delta", request_id: subscription.request_id, worker_id: "brain-host", revision: 2, base_revision: 1, deletes: [], upserts: [
      { id: "m-later", seq: 2, timestamp: later, kind: "assistant_message", role: "assistant", body: "The push went through." },
    ] });
    await app.waitFor("text:The push went through.", { timeout: 5_000 });
    await app.waitUntil(() => app.count("id:request-sealed") === 0);
  }, 20_000);

  test("answered here, the computer's record can come before the answer's reply: the line keeps its time and still leaves once the thread moves on", async () => {
    const app = await open(APP, {
      platform: "android", storage: paired,
      host: phoneHost({ brain, worker_sessions: [session("docs", { delegated: true, approvals: [approval("a1", "git push origin main")] })],
        conversations: { "brain-host": [{ id: "m-before", seq: 1, timestamp: new Date(Date.now() - 3_600_000).toISOString(), kind: "assistant_message", role: "assistant", body: "Docs is pushing." }] } }),
    });
    await app.waitFor("id:request-card", { timeout: 10_000 });
    await app.wait(500);
    await app.press("id:prompt-option-allow");
    await app.waitUntil(() => framesOf(app.host.posts(), "approval_decision").length > 0);
    // The daemon broadcasts the record before it replies to the answer (handleApprovalDecision, handleAnswerPrompt).
    const answeredAt = new Date().toISOString();
    await app.host.send("app.daemonPush", { type: "request_answered", request: {
      id: "approval:docs:a1", kind: "approval", session_id: "docs", work_id: "w1", tool: "Bash", summary: "git push origin main", asked: "git push origin main", answer: "Allow",
      outcome: "approved", by: { kind: "device", device_name: "Phone" }, answered_at: answeredAt, anchor: { approval_id: "a1" },
    } });
    const decision = framesOf(app.host.posts(), "approval_decision").at(-1)!;
    await app.host.send("app.daemonPush", { type: "approval_decided", request_id: decision.request_id, worker_id: "docs", approval_id: "a1" });
    await app.waitFor("id:request-sealed");
    expect(app.count("id:request-sealed")).toBe(1);
    const subscription = framesOf(app.host.posts(), "codex_conversation_subscribe").filter((frame) => frame.worker_id === "brain-host").at(-1)!;
    await app.host.send("app.daemonPush", { type: "codex_conversation_delta", request_id: subscription.request_id, worker_id: "brain-host", revision: 2, base_revision: 1, deletes: [], upserts: [
      { id: "m-later", seq: 2, timestamp: new Date(Date.parse(answeredAt) + 5_000).toISOString(), kind: "assistant_message", role: "assistant", body: "Pushed." },
    ] });
    await app.waitFor("text:Pushed.", { timeout: 5_000 });
    await app.waitUntil(() => app.count("id:request-sealed") === 0);
  }, 20_000);

  test("after a restart the thread still says what was answered, by whom, where it was asked", async () => {
    const at = "2026-11-12T07:24:49.000Z";
    const row = { id: "answered:prompt:brain-host:p1", seq: 2, timestamp: "2026-11-12T07:24:26.000Z", kind: "request_answered", source: "request_answered", role: "system",
      title: "Waiting for Claude permission", body: "Yes", status: "approved",
      request: { id: "prompt:brain-host:p1", kind: "permission", session_id: "brain-host", thread_id: "t-now", asked: "Bash command rm -rf build", answer: "Yes", outcome: "approved",
        by: { kind: "device", device_name: "Proof phone" }, answered_at: at, anchor: { prompt_id: "p1" } } };
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain, conversations: { "brain-host": [row] } }) });
    await app.waitFor("id:request-answered", { timeout: 10_000 });
    expect(app.texts()).toContain("You chose");
    expect(app.texts()).toContain("Yes");
    expect(app.count("id:request-sealed")).toBe(1);
    await app.wait(500);
    await app.press("id:request-sealed");
    await app.waitUntil(() => app.texts().some((t) => t.startsWith("Bash command rm -rf build · Proof phone")));
  }, 20_000);

  test("answered in a Session: the computer's row arrives live, between the rows already there, and says it once", async () => {
    const asked = "2026-11-12T09:23:10.000Z";
    const events = [
      { id: "u1", seq: 1, timestamp: "2026-11-12T09:23:00.000Z", kind: "message", role: "user", body: "Run the bash command touch /tmp/x then say done" },
      { id: "t1", seq: 2, timestamp: "2026-11-12T09:23:20.000Z", kind: "tool_call", role: "assistant", call_id: "c1", tool_name: "Bash", title: "Run touch x", status: "running" },
    ];
    const app = await open(APP, {
      platform: "android", storage: paired,
      host: phoneHost({ brain, worker_sessions: [session("mine", { approvals: [approval("a3", "touch /tmp/x")] })], conversations: { mine: events }, replies: { approval_decision: { type: "approval_decided" } } }),
    });
    await app.waitFor("text:1 needs you", { timeout: 10_000 });
    await app.press("id:state-control");
    await app.press("id:tray-all-sessions");
    await pressUntil(app, "id:session-row", "id:request-card");
    await app.wait(500);
    await app.press("id:prompt-option-allow");
    await app.waitFor("id:request-sealed");
    await app.host.send("app.daemonPush", { type: "request_answered", request: {
      id: "approval:mine:a3", kind: "approval", session_id: "mine", asked: "touch /tmp/x", answer: "Allow", outcome: "approved",
      by: { kind: "device", device_name: "Proof phone" }, answered_at: "2026-11-12T09:24:23.000Z", anchor: { approval_id: "a3" },
    } });
    const subscription = framesOf(app.host.posts(), "codex_conversation_subscribe").filter((frame) => frame.worker_id === "mine").at(-1)!;
    await app.host.send("app.daemonPush", { type: "codex_conversation_delta", request_id: subscription.request_id, worker_id: "mine", revision: 2, base_revision: 1, deletes: [], upserts: [
      { id: "answered:approval:mine:a3", seq: 3, timestamp: asked, kind: "request_answered", source: "request_answered", role: "system", title: "Bash", body: "Allow", status: "approved",
        request: { id: "approval:mine:a3", kind: "approval", session_id: "mine", asked: "touch /tmp/x", answer: "Allow", outcome: "approved",
          by: { kind: "device", device_name: "Proof phone" }, answered_at: "2026-11-12T09:24:23.000Z", anchor: { approval_id: "a3" } } },
    ] });
    await app.waitFor("id:request-answered", { timeout: 5_000 });
    expect(app.count("id:request-sealed")).toBe(1);
    expect(app.texts()).toContain("Approved");
  }, 20_000);

  test("a Session the person started asks only in that Session", async () => {
    const app = await open(APP, {
      platform: "android", storage: paired,
      host: phoneHost({ brain, worker_sessions: [session("mine", { approvals: [approval("a3", "rm -rf build")] })] }),
    });
    await app.waitFor("text:1 needs you", { timeout: 10_000 });
    expect(app.shows("id:request-card")).toBe(false);
  }, 20_000);
});

describe("a Work in Brain's thread", () => {
  const result = (patch: Record<string, unknown> = {}) => ({
    id: "wr1", seq: 1, timestamp: "2026-11-12T11:20:00.000Z", kind: "status", source: "work_result", status: "session.done",
    title: "Ship the docs", body: "The docs are live at the new address.", work_id: "w1", work_session_id: "docs", session_name: "docs",
    unread: true, work_review_state: "resolved", work_session_state: "finalized", work_result_current: true, ...patch,
  });
  const docs = session("docs", { status: "done" });

  test("a result's next steps are ghost buttons; one opens where it names, reads the result and the card becomes its line", async () => {
    const work_actions = [
      { kind: "pull_request", url: "https://github.com/daoleno/mewla/pull/4242" },
      { kind: "git_review", session_id: "docs", cwd: "/home/me/mewla" },
      { kind: "file", session_id: "docs", cwd: "/home/me/mewla", path: "docs/NOTES.md" },
      { kind: "brain_folder", path: "worklog/ship-docs" },
      { kind: "made_up", path: "x" },
    ];
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain, worker_sessions: [docs], conversations: { "brain-host": [result({ work_actions })] } }) });
    await app.waitFor("id:work-actions", { timeout: 10_000 });
    expect(app.texts().filter((t) => ["Pull request #4242", "Review changes", "NOTES.md", "Worklog"].includes(t))).toEqual(["Pull request #4242", "Review changes", "NOTES.md", "Worklog"]);
    expect(app.count("id:work-actions >> id:work-action-made_up")).toBe(0);
    await app.wait(500);
    await app.press("id:work-action-git_review");
    await app.waitFor("id:git-page");
    expect(framesOf(app.host.posts(), "brain_work_read")[0]).toMatchObject({ id: "w1" });
  }, 20_000);

  test("came back and new: a result card; opening it reads it", async () => {
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain, worker_sessions: [docs], conversations: { "brain-host": [result()] } }) });
    await app.waitFor("id:work-result", { timeout: 10_000 });
    expect(app.texts()).toContain("Ship the docs");
    expect(app.shows("id:work-unread")).toBe(true);
    await app.wait(500);
    await app.press("id:work-result-open");
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_read").length > 0);
    expect(framesOf(app.host.posts(), "brain_work_read")[0]).toMatchObject({ id: "w1" });
  }, 20_000);

  test("a new result on screen in Brain's open thread is read without a tap, once (owner 12-06: read on one app, read on all)", async () => {
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain, worker_sessions: [docs], conversations: { "brain-host": [result()] } }) });
    await app.waitFor("id:work-result", { timeout: 10_000 });
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_read").length > 0, { timeout: 5_000 });
    expect(framesOf(app.host.posts(), "brain_work_read")[0]).toMatchObject({ id: "w1" });
    // The computer has not said it is read yet (this fake keeps it unread): the app does not ask again and again.
    await app.wait(1_500);
    expect(framesOf(app.host.posts(), "brain_work_read").length).toBe(1);
  }, 20_000);

  test("live with several Workers: three Worker lines and \"N more\"; a line pushes its Session, \"more\" Work detail", async () => {
    const joined = (id: string, live: boolean) => ({ session_id: id, name: `Worker ${id}`, provider: "claude", state: live ? "running" : "done", summary: live ? `working on ${id}` : `${id} done`, live, joined_at: "2026-11-12T11:00:00Z", ended_at: live ? undefined : "2026-11-12T11:10:00Z", updated_at: "2026-11-12T11:10:00Z" });
    const current_work = [{ work_id: "w1", revision: 3, title: "Ship the docs", status: "running", unread_result: false, attempt_session_id: "d",
      worker_sessions: [joined("a", false), joined("b", false), joined("c", true), joined("d", true)] }];
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({
      brain: { ...brain, current_work }, worker_sessions: ["a", "b", "c", "d"].map((id) => session(id, { status: id === "a" || id === "b" ? "done" : "running", phase: "verifying" })),
      conversations: { "brain-host": [result({ unread: false, status: "session.done" })] },
    }) });
    await app.waitFor("id:work-card", { timeout: 10_000 });
    expect(app.count("id:work-card-worker")).toBe(3);
    expect(app.texts()).toContain("1 more");
    expect(app.texts()).toContain("Worker a  a done");
    expect(app.texts().join(" ")).not.toContain("Worker d");
    // No Worker line draws a progress of its own: the judged one is the Work's (SPEC §11 Progress).
    expect(app.count("id:work-card-worker >> id:progress-mark")).toBe(0);
    await app.wait(500);
    await app.press("id:work-card-worker >> nth=2");
    await app.waitFor("id:session-status");
    await app.back();
    await app.waitFor("id:work-card-more");
    await app.wait(500);
    await app.press("id:work-card-more");
    await app.waitFor("id:work-detail");
  }, 20_000);

  test("a Work's state is its most urgent Worker's: Needs you over a running Worker, never Running", async () => {
    const a = "mh-aaaa", b = "mh-bbbb";
    const current_work = [{ work_id: "w2", revision: 1, title: "Docs refresh", status: "running", unread_result: false, attempt_session_id: a,
      worker_sessions: [
        { session_id: a, name: "Quickstart rewrite", provider: "claude", state: "running", summary: "Rewriting the quickstart", live: true, joined_at: "2026-11-12T11:00:00Z", updated_at: "2026-11-12T11:01:00Z" },
        { session_id: b, name: "Screenshot refresh", provider: "codex", state: "running", summary: "Retaking screenshots", live: true, joined_at: "2026-11-12T11:00:00Z", updated_at: "2026-11-12T11:01:00Z" },
      ] }];
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({
      brain: { ...brain, current_work },
      worker_sessions: [session(a, { name: "Quickstart rewrite", status: "running" }), session(b, { name: "Screenshot refresh", status: "blocked", needs_attention: true, delegated: true, prompt: SIGN_IN })],
      conversations: { "brain-host": [result({ unread: false, title: "Docs refresh", work_id: "w2" })] },
    }) });
    await app.waitFor("id:work-card-state", { timeout: 10_000 });
    expect(app.texts()).toContain("Needs you");
    expect(app.count("id:work-card-worker")).toBe(2);
  }, 20_000);

  // 12-31: a Worker that has said "done" queues what it is handed until its turn stops, and its line went on saying Done.
  test("a prompt handed to a Worker that said done: its line waits, then says Not sent when its agent stopped without it, never Done", async () => {
    const id = "mh-dddd";
    const work = (row: object, revision = 1) => [{ work_id: "w4", revision, title: "Price list", status: "running", unread_result: false, attempt_session_id: id,
      worker_sessions: [
        { session_id: "mh-eeee", name: "Photos", provider: "codex", state: "done", summary: "Photos retaken", live: false, joined_at: "2026-11-12T11:00:00Z", ended_at: "2026-11-12T11:01:00Z", updated_at: "2026-11-12T11:01:00Z" },
        { session_id: id, name: "New prices", provider: "claude", live: true, joined_at: "2026-11-12T11:00:00Z", updated_at: "2026-11-12T11:01:00Z", ...row },
      ] }];
    const at = (patch: object) => session(id, { name: "New prices", delegated: true, ...patch });
    const waiting = at({ status: "running", handed: "waiting" });
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({
      brain: { ...brain, current_work: work({ state: "running", handed: "waiting" }) }, worker_sessions: [waiting],
      conversations: { "brain-host": [result({ unread: false, title: "Price list", work_id: "w4" })] },
    }) });
    await app.waitFor("id:work-card-state", { timeout: 10_000 });
    const line = () => app.texts("id:work-card-worker >> nth=1").join(" ");
    expect(line()).toContain("Waiting");
    expect(app.texts("id:work-card-state").join()).toBe("Waiting");
    expect(app.shows("id:work-card-worker >> nth=1 >> id:row-live")).toBe(false);
    await app.host.send("app.daemonPush", { type: "worker_session_updated", worker_session: at({ status: "unknown", handed: "not_sent", updated_at: Date.now() + 1000 }) });
    await app.waitUntil(() => line().includes("Not sent"), { timeout: 5_000 });
    expect(app.texts("id:work-card-state").join()).toBe("Not sent");
    // Its Session closes over it: the Work's own row says the same.
    await app.host.send("app.daemonPush", { type: "worker_session_archived", worker_session: at({ status: "removed" }) });
    await app.host.send("app.daemonPush", { type: "brain_snapshot", brain: { ...brain, current_work: work({ state: "ended", handed: "not_sent", live: false }, 2) } });
    await app.wait(500);
    expect(line()).toContain("Not sent");
    expect(line()).not.toContain("Done");
  }, 20_000);

  test("a delegated Worker's own report (--attention user_input) is Brain's: no card, no Needs you, no count (owner 2026-11-13, shot 11)", async () => {
    const a = "mh-cccc";
    const current_work = [{ work_id: "w3", revision: 1, title: "Plaza fix", status: "needs_input", unread_result: false, attempt_session_id: a,
      worker_sessions: [{ session_id: a, name: "ArcAIProdCloudflare", provider: "claude", state: "running", summary: "Plaza fix done, no rollback needed", live: true, joined_at: "2026-11-13T09:00:00Z", updated_at: "2026-11-13T09:01:00Z" }] }];
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({
      brain: { ...brain, current_work },
      worker_sessions: [session(a, { name: "ArcAIProdCloudflare", status: "blocked", needs_attention: true, attention: "user_input", delegated: true, summary: "Plaza fix done, no rollback needed. Should I also purge the cache?" })],
      conversations: { "brain-host": [result({ unread: false, title: "Plaza fix", work_id: "w3" })] },
    }) });
    await app.waitFor("text:Plaza fix done, no rollback needed", { timeout: 10_000 });
    await app.wait(300);
    expect(app.texts()).toContain("1 in progress");
    expect(app.texts()).not.toContain("Needs you");
    expect(app.count("id:request-card")).toBe(0);
    expect(app.count("id:request-open-terminal")).toBe(0);
    expect(app.count("id:home-cat-dot")).toBe(0);
  }, 20_000);

  test("a Work with one Session is that Session's row, named without its Session id and never by its terminal footer", async () => {
    const id = "mh-17b3337d43f38037916f0e5b";
    const footer = "⏵⏵ bypass permissions on (shift+tab to cycle)";
    const current_work = [{ work_id: "w1", revision: 2, title: "Hello file", status: "running", unread_result: false, attempt_session_id: id,
      worker_sessions: [{ session_id: id, name: `Hello writer (${id})`, provider: "claude", state: "running", summary: footer, live: true, joined_at: "2026-11-12T11:00:00Z", updated_at: "2026-11-12T11:01:00Z" }] }];
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({
      brain: { ...brain, current_work }, worker_sessions: [session(id, { name: `Hello writer (${id})`, status: "running", summary: footer, last_output_lines: [footer] })],
      conversations: { "brain-host": [result({ unread: false, title: "Hello file" })] },
    }) });
    await app.waitFor("id:work-card-one", { timeout: 10_000 });
    // No title row: the Work's title is not written over its one Session's row.
    expect(app.count("id:work-card-title")).toBe(0);
    const shown = app.texts().join(" ");
    expect(shown).toContain("Hello writer");
    expect(shown).not.toContain("(mh-");
    expect(shown).not.toContain("bypass permissions");
  }, 20_000);

  test("read: the quiet line opens the result sheet, whose Open session opens the Session", async () => {
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain, worker_sessions: [docs], conversations: { "brain-host": [result({ unread: false })] } }) });
    await app.waitFor("id:work-line", { timeout: 10_000 });
    await app.wait(500);
    await app.press("id:work-line");
    await app.waitFor("id:work-result-sheet");
    expect(app.texts()).toContain("The docs are live at the new address.");
    await app.press("id:work-sheet-open-session");
    await app.waitFor("id:session-status");
  }, 20_000);
});

describe("a Work whose Worker ended, in Brain's thread (an ended Worker's conversation, 12-04)", () => {
  const ended = (id: string, name: string) => ({ session_id: id, name, provider: "claude", state: "done", summary: "Renamed everywhere", live: false, joined_at: "2026-12-04T03:00:00Z", ended_at: "2026-12-04T03:10:00Z", updated_at: "2026-12-04T03:10:00Z" });
  const chat = (said: string) => [
    { id: "u1", seq: 1, kind: "user_message", timestamp: "2026-12-04T03:00:00.000Z", body: "Rename it in the docs" },
    { id: "a1", seq: 2, kind: "assistant_message", timestamp: "2026-12-04T03:00:05.000Z", body: said },
  ];
  const line = (patch: Record<string, unknown> = {}) => ({
    id: "wr1", seq: 1, timestamp: "2026-12-04T03:11:00.000Z", kind: "status", source: "work_result", status: "session.done",
    title: "Rename the app", body: "Renamed everywhere.", work_id: "w-old", work_session_id: "%3", session_name: "renamer", unread: false,
    work_review_state: "resolved", work_session_state: "finalized", work_result_current: true, ...patch,
  });

  test("a closed Work's quiet line opens its sheet, whose Open conversation reads the Worker that ended, with no composer; the next Worker opens too", async () => {
    const current_work = [
      { work_id: "w-old", revision: 3, title: "Rename the app", status: "done", unread_result: false, attempt_session_id: "%3", summary: "Renamed everywhere.", worker_sessions: [ended("%3", "renamer")] },
      { work_id: "w-two", revision: 3, title: "Fix the docs", status: "done", unread_result: false, attempt_session_id: "%4", summary: "Docs fixed.", worker_sessions: [ended("%4", "doc fixer")] },
    ];
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({
      brain: { ...brain, current_work },
      conversations: { "brain-host": [line(), line({ id: "wr2", seq: 2, title: "Fix the docs", body: "Docs fixed.", work_id: "w-two", work_session_id: "%4", session_name: "doc fixer" })], "%3": chat("Renamed it in the docs as well."), "%4": chat("Fixed the broken link in the docs.") },
    }) });
    await app.waitFor("id:work-line", { timeout: 10_000 });
    await app.wait(500);
    await app.press("id:work-line >> nth=0");
    await app.waitFor("id:work-result-sheet");
    expect(app.shows("id:work-sheet-open-session")).toBe(false);
    await app.press("id:work-sheet-open-conversation");
    await app.waitFor("text:Renamed it in the docs as well.", { timeout: 10_000 });
    expect(app.texts()).toContain("renamer");
    expect(app.count("id:composer")).toBe(0);
    // Back to Brain, and the second Work's Worker opens as its own conversation, not the first's.
    await app.back();
    await app.waitFor("id:work-line", { timeout: 10_000 });
    await app.press("id:work-line >> nth=1");
    await app.waitFor("id:work-result-sheet");
    await app.press("id:work-sheet-open-conversation");
    await app.waitFor("text:Fixed the broken link in the docs.", { timeout: 10_000 });
    expect(app.texts().includes("Renamed it in the docs as well.")).toBe(false);
    expect(app.count("id:composer")).toBe(0);
  }, 40_000);

  test("a closed Work the computer's current list no longer holds: Open conversation asks the computer who worked on it and opens that Worker, read only", async () => {
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({
      brain,
      conversations: { "brain-host": [line()], "%3": chat("Renamed it in the docs as well.") },
      replies: { brain_work_detail: { type: "brain_work_detail", work: { work_id: "w-old", revision: 9, title: "Rename the app", status: "done", created_at: "2026-12-04T03:00:00Z", updated_at: "2026-12-04T03:10:00Z", worker_sessions: [ended("%3", "renamer")] } } },
    }) });
    await app.waitFor("id:work-line", { timeout: 10_000 });
    await app.wait(500);
    await app.press("id:work-line");
    await app.waitFor("id:work-result-sheet");
    await app.press("id:work-sheet-open-conversation");
    await app.waitFor("text:Renamed it in the docs as well.", { timeout: 10_000 });
    expect(app.texts()).toContain("renamer");
    expect(app.count("id:composer")).toBe(0);
  }, 20_000);

  test("a Work that still stands but whose one Worker ended: its row opens that Worker's conversation, read only", async () => {
    const current_work = [{ work_id: "w-wait", revision: 2, title: "Rename the app", status: "waiting", progress_mode: "waiting", unread_result: false, attempt_session_id: "%3", worker_sessions: [ended("%3", "renamer")] }];
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({
      brain: { ...brain, current_work },
      conversations: { "brain-host": [line({ work_id: "w-wait", status: "session.needs_input", work_session_state: "open" })], "%3": chat("Renamed it in the docs as well.") },
    }) });
    await app.waitFor("id:work-card-one", { timeout: 10_000 });
    await app.press("id:work-card-one");
    await app.waitFor("text:Renamed it in the docs as well.", { timeout: 10_000 });
    expect(app.count("id:composer")).toBe(0);
  }, 20_000);
});

describe("a parked Work in Brain's thread (owner 2026-11-19: \"看不懂这个，你需要我干啥？\")", () => {
  test("its card is the Work as the judge names it, never its Session's code name, Brain's note or its Worker's last words; it asks nothing", async () => {
    const x = "mh-e446ef4e423358b21b991722";
    const note = "11-20 03:17Z retention run; Trigger c57a7c00 pings the Worker after 04:40Z to collect repair numbers and remove the recorder";
    const current_work = [{ work_id: "w-x", revision: 1, title: "XcodeLogsViewerHang", status: "waiting", progress_mode: "waiting", unread_result: false, wait_for: note,
      wake: { kind: "user_input", ref: note }, progress: { stage: "moving", percent: 95 },
      shown: { title: "Xcode Logs 查看器卡死修复", line: "无需你操作：等明早 11:17 日志清理跑完，再核对修复效果", status: "waiting" },
      worker_sessions: [{ session_id: x, name: "XcodeLogsViewerHang", provider: "claude", state: "ended", summary: "#10 released: CI rerun green, pin freeride-aws#114 (e7daa7b)", live: false, joined_at: "2026-11-19T05:00:00Z", updated_at: "2026-11-19T09:56:55Z" }] }];
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({
      brain: { ...brain, current_work },
      conversations: { "brain-host": [{ id: "wx", seq: 1, timestamp: new Date().toISOString(), kind: "status", source: "work_result", status: "session.uncertain",
        title: "XcodeLogsViewerHang", body: "Worker's turn ended without a progress report; review the result.", work_id: "w-x", work_session_id: x, session_name: x, unread: false,
        work_review_state: "resolved", work_session_state: "open", work_result_current: true }] },
    }) });
    await app.waitFor("id:work-card-one", { timeout: 10_000 });
    expect(app.texts()).toContain("Xcode Logs 查看器卡死修复");
    expect(app.texts()).toContain("无需你操作：等明早 11:17 日志清理跑完，再核对修复效果");
    for (const raw of ["XcodeLogsViewerHang", "Trigger c57a7c00", "#10 released"]) expect(app.texts().some((t) => t.includes(raw))).toBe(false);
    // Parked on something else, it keeps its ring and is never a request.
    expect(app.shows("label:95 percent")).toBe(true);
    expect(app.count("id:work-asks")).toBe(0);
    expect(app.texts()).not.toContain("1 needs you");
  }, 20_000);
});

describe("a Work with several Workers in Brain's thread (owner's phone 11-19 22:45)", () => {
  test("once judged, its card is the Work's line and how many Workers, never each Session's code name and last words", async () => {
    const [a, b] = ["mh-aaaa", "mh-bbbb"];
    const current_work = [{ work_id: "w-aws", revision: 1, title: "FreerideCiToAws", status: "waiting", progress_mode: "waiting", unread_result: false,
      shown: { title: "CI 与 Looper 迁至 AWS", line: "无需你操作：CI 与 Looper 已在 AWS，等待 Mac Studio 清理。", status: "waiting" },
      worker_sessions: [
        { session_id: a, name: "FreerideCiToAws", provider: "claude", state: "ended", summary: "Delegated Session ended; outcome is unknown", live: false, joined_at: "2026-11-19T02:00:00Z", updated_at: "2026-11-19T04:22:00Z" },
        { session_id: b, name: "FreerideCiToAws2", provider: "claude", state: "ended", summary: "Session store LIVE at infra level, variable NOT set", live: false, joined_at: "2026-11-19T05:00:00Z", updated_at: "2026-11-19T14:39:00Z" },
      ] }];
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({
      brain: { ...brain, current_work },
      conversations: { "brain-host": [{ id: "wa", seq: 1, timestamp: new Date().toISOString(), kind: "status", source: "work_result", status: "session.uncertain",
        title: "FreerideCiToAws", body: "Delegated Session ended; outcome is unknown", work_id: "w-aws", unread: false,
        work_review_state: "resolved", work_session_state: "open", work_result_current: true }] },
    }) });
    await app.waitFor("id:work-card-workers", { timeout: 10_000 });
    expect(app.texts()).toContain("CI 与 Looper 迁至 AWS");
    expect(app.texts()).toContain("无需你操作：CI 与 Looper 已在 AWS，等待 Mac Studio 清理。");
    expect(app.texts()).toContain("2 Workers");
    for (const raw of ["FreerideCiToAws", "outcome is unknown", "variable NOT set"]) expect(app.texts().some((t) => t.includes(raw))).toBe(false);
  }, 20_000);
});

describe("a real question, as the owner meets it (owner 2026-11-13, shot 11)", () => {
  const QUESTION = "The plaza fix is live on test. Prod has zero channels, so the plaza stays empty there until a channel is added: do I add the Gemini channel to prod now, with the same group and mappings as test, or wait for your review of the test setup first?";

  test("Brain's question on a Work is that Work's card: the whole question, its choices as rows, Brain's pick; a choice answers at once", async () => {
    const a = "mh-cccc";
    const current_work = [{ work_id: "w4", revision: 1, title: "ArcAIProdCloudflare", status: "needs_input", unread_result: false, attempt_session_id: a,
      question: QUESTION, choices: ["Add it to prod now", "Wait for my review"], recommended: "Wait for my review", attention_since: new Date().toISOString(),
      worker_sessions: [{ session_id: a, name: "ArcAIProdCloudflare", provider: "claude", state: "running", summary: "Plaza fix done", live: true, joined_at: "2026-11-13T09:00:00Z", updated_at: "2026-11-13T09:01:00Z" }] }];
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({
      brain: { ...brain, current_work },
      worker_sessions: [session(a, { name: "ArcAIProdCloudflare", status: "running", delegated: true })],
      conversations: { "brain-host": [{ id: "wr4", seq: 1, timestamp: new Date().toISOString(), kind: "status", source: "work_result", status: "session.needs_input",
        title: "ArcAIProdCloudflare", body: "Plaza fix done", work_id: "w4", work_session_id: a, session_name: "ArcAIProdCloudflare", unread: false,
        work_review_state: "queued", work_session_state: "open", work_result_current: true }] },
      replies: { brain_work_action: { type: "brain_work_action", status: "ok", admission: "accepted" } },
    }) });
    await app.waitFor("id:work-asks", { timeout: 10_000 });
    // The whole question, never cut; the choices; Brain's pick on its row; no terminal, no docked card.
    expect(app.texts()).toContain(QUESTION);
    expect(app.texts()).toContain("Brain asks");
    expect(app.shows("id:work-asks-pick")).toBe(true);
    expect(app.texts()).toContain("Something else…");
    expect(app.count("id:request-open-terminal")).toBe(0);
    expect(app.count("id:request-card")).toBe(0);
    expect(app.texts()).toContain("1 needs you");
    await app.press("id:work-asks-choice-Wait for my review");
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_action").length > 0);
    expect(framesOf(app.host.posts(), "brain_work_action").at(-1)).toMatchObject({ id: "w4", action: "reply", text: "Wait for my review" });
  }, 20_000);

  test("a question's rows are one keyboard list: Tab reaches them, a digit chooses that row (owner 12-03: the rows did not read as buttons)", async () => {
    const a = "mh-cccc";
    const current_work = [{ work_id: "w4", revision: 1, title: "ArcAIProdCloudflare", status: "needs_input", unread_result: false, attempt_session_id: a,
      question: QUESTION, choices: ["Add it to prod now", "Wait for my review", "Skip it"], recommended: "Wait for my review", attention_since: new Date().toISOString(),
      worker_sessions: [{ session_id: a, name: "ArcAIProdCloudflare", provider: "claude", state: "running", summary: "Plaza fix done", live: true, joined_at: "2026-11-13T09:00:00Z", updated_at: "2026-11-13T09:01:00Z" }] }];
    const app = await open(APP, { platform: "web", storage: paired, host: phoneHost({
      brain: { ...brain, current_work },
      worker_sessions: [session(a, { name: "ArcAIProdCloudflare", status: "running", delegated: true })],
      conversations: { "brain-host": [{ id: "wr4", seq: 1, timestamp: new Date().toISOString(), kind: "status", source: "work_result", status: "session.needs_input",
        title: "ArcAIProdCloudflare", body: "Plaza fix done", work_id: "w4", work_session_id: a, session_name: "ArcAIProdCloudflare", unread: false,
        work_review_state: "queued", work_result_current: true, work_session_state: "open" }] },
      replies: { brain_work_action: { type: "brain_work_action", status: "ok", admission: "accepted" } },
    }) });
    await app.waitFor("id:work-asks", { timeout: 10_000 });
    // Tab until a row of the question has the focus: a digit does nothing anywhere else, so the first one sent after
    // that is the answer. Row 3 is "Skip it".
    for (let i = 0; i < 80 && framesOf(app.host.posts(), "brain_work_action").length === 0; i++) {
      await app.keyboard.press("tab");
      await app.keyboard.press("3");
    }
    await app.waitUntil(() => framesOf(app.host.posts(), "brain_work_action").length > 0);
    expect(framesOf(app.host.posts(), "brain_work_action").at(-1)).toMatchObject({ id: "w4", action: "reply", text: "Skip it" });
  }, 40_000);

  test("a card the computer cannot draw says Open, which opens the Session, never only its terminal (owner 11-13 19:4x)", async () => {
    // A question whose options only the agent's transcript holds, read without it: the computer cannot draw it.
    const odd = { id: "p-9", kind: "choice", provider: "claude", title: "Pick a region for the new bucket", call_id: "c-9", questions: [{ question: "Pick a region for the new bucket", options: [] }] };
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain, worker_sessions: [session("infra", { delegated: true, prompt: odd })] }) });
    await app.waitFor("id:request-open-terminal", { timeout: 10_000 });
    expect(app.texts()).toContain("Open");
    expect(app.texts()).not.toContain("Open terminal");
    expect(app.texts()).toContain("Pick a region for the new bucket");
    await app.press("id:request-open-terminal");
    await app.waitFor("id:session-status");
  }, 20_000);

  test("a Submit the computer refuses says why and offers the Session, never a dead end (owner 12-08)", async () => {
    const reviewer = { id: "p-7", kind: "choice", provider: "claude", title: "Waiting for your choice", call_id: "c-7", questions: [{ header: "Reviewer login", question: "How should Play's reviewers sign in?",
      allows_other: true, options: [{ number: 1, label: "Dedicated reviewer account (Recommended)" }, { number: 2, label: "Direct database password update" }] }] };
    const refused = "The Terminal doesn't show this question; answer it there.";
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain, worker_sessions: [session("play", { delegated: true, prompt: reviewer })],
      replies: { answer_prompt: { type: "error", code: "answer_prompt_refused", message: refused } } }) });
    await app.waitFor("id:request-card", { timeout: 10_000 });
    await app.wait(500);
    await app.press("id:choice-option-1");
    await app.waitFor("id:choice-submit");
    expect(app.shows("id:choice-open-terminal")).toBe(false);
    await app.press("id:choice-submit");
    await app.waitFor("id:request-failed", { timeout: 10_000 });
    expect(framesOf(app.host.posts(), "answer_prompt").at(-1)).toMatchObject({ worker_id: "play", prompt_answer: { prompt_id: "p-7", answers: [{ selected: [1], other: "" }] } });
    expect(app.texts()).toContain(refused);
    // The card stays, Submit can be tried again, and the way out opens the Session where it is answered.
    expect(app.enabled("id:choice-submit")).toBe(true);
    expect(app.shows("id:choice-open-terminal")).toBe(true);
    expect(app.texts()).toContain("Open");
    await app.press("id:choice-open-terminal");
    await app.waitFor("id:session-status");
  }, 25_000);

  test("Later puts a card aside: it leaves the thread's foot, Needs you keeps it, and it is answered there", async () => {
    const app = await open(APP, {
      platform: "android", storage: paired,
      host: phoneHost({ brain, worker_sessions: [session("docs", { delegated: true, approvals: [approval("a1", "git push origin main")] })] }),
    });
    await app.waitFor("id:request-card", { timeout: 10_000 });
    await app.press("id:request-later");
    await app.waitUntil(() => !app.shows("id:request-card"));
    // Still open: the count keeps it, and so does the tray.
    expect(app.texts()).toContain("1 needs you");
    await app.press("id:state-control");
    await app.waitFor("id:tray-needs");
    await app.press("id:tray-needs >> id:tray-request >> nth=0");
    await app.waitFor("id:tray-open-request >> id:prompt-option-allow");
    expect(app.shows("id:tray")).toBe(true);
    await app.press("id:tray-open-request >> id:request-show-command");
    await app.waitFor("text:git push origin main");
  }, 20_000);
});

// A Claude Code or Codex never signed in on this computer stopped at its sign-in in the terminal, where nobody sits
// (Windows 11, 11-16): the sign-in is a card in the Session's chat, answered from the phone.
describe("an agent's sign-in", () => {
  const claudeSignIn = { id: "s-1", kind: "signin", provider: "claude", title: "Sign in to Claude Code", link: "https://claude.com/cai/oauth/authorize?code=true", input: "Code from the sign-in page" };
  const codexSignIn = { id: "s-2", kind: "signin", provider: "codex", title: "Sign in to Codex", link: "https://auth.openai.com/codex/device", code: "ABCD-1234Z", options: [{ number: 1, label: "Cancel" }] };

  test("Claude's: open its page, paste the code it gives; the code goes once and is sealed as \"Code sent\"", async () => {
    const host = phoneHost({ brain, worker_sessions: [session("mine", { prompt: claudeSignIn })], conversations: { mine: { available: true, events: [] } }, replies: { answer_prompt: { type: "prompt_answered" } } });
    const app = await open(APP, { platform: "android", storage: paired, host });
    await app.host.send("links.open", { url: "mewla://sessions/mine" });
    await app.waitFor("id:request-card", { timeout: 10_000 });
    expect(app.texts()).toContain("Sign in");
    expect(app.texts()).toContain("Open sign-in page");
    expect(app.enabled("id:signin-send")).toBe(false);
    await app.type("id:signin-input", "abc#state-1");
    await app.press("id:signin-send");
    await app.waitFor("id:request-sealed");
    expect(framesOf(app.host.posts(), "answer_prompt").at(-1)).toMatchObject({ worker_id: "mine", prompt_answer: { prompt_id: "s-1", text: "abc#state-1" } });
    expect(app.texts()).toContain("Code sent");
    expect(app.texts().some((text) => text.includes("abc#state-1"))).toBe(false);
  }, 20_000);

  test("Codex's: its page and one-time code; Cancel is its Esc", async () => {
    const host = phoneHost({ brain, worker_sessions: [session("cx", { command: "codex", provider: "codex", prompt: codexSignIn })], replies: { answer_prompt: { type: "prompt_answered" } } });
    const app = await open(APP, { platform: "android", storage: paired, host });
    await app.host.send("links.open", { url: "mewla://sessions/cx" });
    await app.waitFor("id:request-card", { timeout: 10_000 });
    expect(app.texts()).toContain("ABCD-1234Z");
    expect(app.shows("id:signin-input")).toBe(false);
    await app.press("id:prompt-option-1");
    await app.waitFor("id:request-sealed");
    expect(framesOf(app.host.posts(), "answer_prompt").at(-1)).toMatchObject({ worker_id: "cx", prompt_answer: { prompt_id: "s-2", number: 1 } });
  }, 20_000);
});
