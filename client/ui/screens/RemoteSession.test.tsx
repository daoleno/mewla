import { describe, expect, open, test } from "nsh/test";
import { framesOf, paired, phoneHost, pressUntil } from "../testing/fixtures";

/**
 * The owner, 12-24: a Worker on another computer had no chat, only a picture of its terminal, "why not the same as
 * ours?". One whose computer gives its thread opens as any Session of the computer in use: its chat, the composer,
 * the model. What differs is one line while that computer is not heard from. A computer with an older Mewla keeps the
 * terminal, and says once that updating it brings the chat.
 */
const APP = "../FakeDaemonApp.tsx";
const started = Date.UTC(2026, 11, 24, 3, 0, 0);
const caps = { structured_events: true, model_profile_managed: false, model_profile_active_switch: false };
const remote = (over: Record<string, unknown> = {}) => ({
  id: "rw-0123456789abcdef01", name: "Ledger drill", status: "running", delegated: true, cwd: "/Users/me/ledger", command: "claude", provider: "claude",
  started_at: started, process_id: 77, updated_at: Date.now(), computer: "Mini", computer_id: "ab".repeat(32), capabilities: { ...caps, remote_chat: true }, ...over,
});
const transcript = [
  { id: "u1", seq: 1, kind: "user_message", timestamp: "2026-12-24T03:00:00.000Z", body: "Compare the two books" },
  { id: "a1", seq: 2, kind: "assistant_message", timestamp: "2026-12-24T03:00:05.000Z", body: "They agree, row for row. ![plot](out/plot.png)" },
];

async function session(worker: Record<string, unknown>, more: Record<string, unknown> = {}, from: "link" | "allSessions" = "link") {
  const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain: {}, worker_sessions: [worker], conversations: { [String(worker.id)]: transcript },
    replies: { computers: { type: "computers", open_requests: 0, remote_terminal: true, computers: [{ daemon_id: "ab".repeat(32), name: "Mini", online: true }] } }, ...more }) });
  await app.waitFor("id:home-cat", { timeout: 15_000 });
  if (from === "allSessions") {
    // A tap there opens it with what the row knew (its hint), as most are opened.
    await app.host.send("links.open", { url: "mewla://sessions" });
    await pressUntil(app, "id:tray-all-sessions", "id:session-row");
    await pressUntil(app, "id:session-row", "id:session-chat");
  } else await app.host.send("links.open", { url: `mewla://sessions/${String(worker.id)}` });
  return app;
}

/** Brain's Work it serves; a computer that took back its yes is named with it. */
const work = { work_id: "w-ledger", revision: 1, title: "check-the-ledger", status: "running", progress_mode: "owned", attempt_session_id: remote().id, attempt_delegated: true, updated_at: new Date().toISOString() };
const taken = { brain: { workers: [], open_work: [], current_work: [work] }, refused_by: { [remote().id]: "Mini" } };
const refusedLine = "Mini no longer lets this computer use it. What ran there may run on.";

describe("a Worker on another computer", () => {
  test("opens on its chat, and what is typed goes to it as to any Session", async () => {
    const app = await session(remote());
    await app.waitFor("id:session-chat", { timeout: 10_000 });
    await app.waitUntil(() => app.texts().some((t) => t.includes("They agree, row for row.")), { timeout: 10_000 });
    expect(app.shows("id:session-mode")).toBe(true);
    expect(app.texts()).toContain("on Mini");
    expect(app.shows("id:session-away")).toBe(false);
    // A picture is read by its Session: the path is on that computer.
    await app.waitUntil(() => framesOf(app.host.posts(), "codex_asset").some((f) => f.worker_id === remote().id && f.path === "out/plot.png"), { timeout: 5_000 });
    await app.type("id:composer", "就在这里");
    await app.press("id:send");
    await app.waitUntil(() => framesOf(app.host.posts(), "send_input").some((f) => f.worker_id === remote().id && f.text === "就在这里"), { timeout: 5_000 });
  }, 30_000);

  test("in the Mac's window its title says where it runs", async () => {
    const worker = remote();
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: phoneHost({ brain: {}, worker_sessions: [worker], conversations: { [String(worker.id)]: transcript } }) });
    await app.waitFor("id:composer", { timeout: 15_000 });
    await app.host.send("links.open", { url: `mewla://sessions/${worker.id}` });
    await app.waitFor("id:session-chat", { timeout: 10_000 });
    expect(JSON.stringify(app.accessibility("id:session-title"))).toContain("Claude Code · on Mini · ledger");
  }, 30_000);

  test("stays readable while its computer is away, and says since when", async () => {
    const app = await session(remote({ computer_quiet_since: "2026-12-20T07:02:00.000Z" }));
    await app.waitFor("id:session-away", { timeout: 10_000 });
    expect(app.texts().some((t) => t.startsWith("Not heard from Mini since "))).toBe(true);
    expect(app.texts().some((t) => t.includes("They agree, row for row."))).toBe(true);
    expect(app.shows("id:session-elsewhere")).toBe(false);
  }, 30_000);

  // The reviewer of #175: "nothing was typed" was said under the Work's bar, where nobody saw it.
  test("what its terminal says about the link is below the Work's bar, and below the line that it is away", async () => {
    const brain = { workers: [], open_work: [], current_work: [{ work_id: "w-ledger", revision: 1, title: "check-the-ledger", status: "running", progress_mode: "owned", attempt_session_id: remote().id, attempt_delegated: true, updated_at: new Date().toISOString(),
      worker_sessions: [{ session_id: remote().id, name: "Ledger drill", provider: "claude", state: "running", live: true, joined_at: new Date(started).toISOString(), updated_at: new Date().toISOString() }] }] };
    const app = await session(remote(), { brain });
    await app.waitFor("id:session-work-bar", { timeout: 10_000 });
    await app.press("id:session-mode");
    await app.waitFor("id:terminal-group", { timeout: 10_000 });
    await app.nativeEvent("id:terminal-surface", "size", { cols: 43, rows: 38, keys: true });
    await app.waitUntil(() => framesOf(app.host.posts(), "terminal_open").length > 0, { timeout: 5_000 });
    await app.host.send("app.daemonPush", { type: "terminal_opened", session_id: "t1", target_id: remote().id, cols: 43, rows: 38 });
    const said = "not connected to the computer this runs on; nothing was typed";
    await app.host.send("app.daemonPush", { type: "terminal_error", session_id: "t1", message: said });
    await app.waitFor("id:terminal-notice", { timeout: 5_000 });
    expect(app.texts()).toContain(said);
    const under = (id: string) => { const box = app.layout(id)!; return box.y + box.height; };
    expect(app.layout("id:terminal-notice")!.y).toBeGreaterThan(under("id:session-work-bar"));
    await app.host.send("app.daemonPush", { type: "worker_session_list", worker_sessions: [remote({ computer_quiet_since: "2026-12-20T07:02:00.000Z" })] });
    await app.waitFor("id:terminal-away", { timeout: 5_000 });
    expect(app.layout("id:terminal-away")!.y).toBeGreaterThan(under("id:session-work-bar"));
    await app.waitUntil(() => app.layout("id:terminal-notice")!.y > under("id:terminal-away"), { timeout: 3_000 });
    // Read, it goes on a tap, as the Session's own notes do.
    await app.press("id:terminal-notice");
    await app.waitUntil(() => !app.shows("id:terminal-notice"), { timeout: 3_000 });
    // Taken off this computer, it runs on there: the notice says why it closed, not that the program ended.
    const why = "Desk may not use Mini: only the person lets it, in the Mewla app";
    await app.host.send("app.daemonPush", { type: "terminal_error", session_id: "t1", message: why });
    await app.host.send("app.daemonPush", { type: "terminal_exit", session_id: "t1", exit_code: 1 });
    await app.wait(300);
    expect(app.texts()).toContain(why);
    expect(app.texts().some((t) => t.startsWith("The program ended"))).toBe(false);
  }, 30_000);

  // The second review of #175: the open chat stayed as it was, a message to it waited with a clock, and its page said
  // only that it is not listed.
  test("says so when its computer took back the yes: in the open chat, to a message, and on its page", async () => {
    const app = await session(remote(), { ...taken, replies: { send_input: { type: "input_failed", code: "computer_refused", message: "Mini no longer lets this computer use it; what ran there may run on" } } });
    await app.waitUntil(() => app.texts().some((t) => t.includes("They agree, row for row.")), { timeout: 10_000 });
    expect(app.texts()).not.toContain(refusedLine);
    await app.type("id:composer", "half typed");
    await app.host.send("app.daemonPush", { type: "worker_session_list", worker_sessions: [] });
    await app.waitUntil(() => app.texts().includes(refusedLine), { timeout: 5_000 });
    expect(app.texts().some((t) => t.includes("They agree, row for row."))).toBe(true);
    // At once, not after the resends of a computer that could not take it.
    await app.press("id:send");
    await app.waitUntil(() => app.texts().some((t) => t.startsWith("Not sent")), { timeout: 5_000 });
    // Opened again, nothing of it is listed: its page says the same.
    await app.host.send("links.open", { url: "mewla://brain" });
    await app.waitFor("id:composer", { timeout: 10_000 });
    await app.host.send("links.open", { url: `mewla://sessions/${remote().id}` });
    await app.waitUntil(() => app.texts().includes("Open its Work") && app.texts().includes(refusedLine), { timeout: 10_000 });
  }, 30_000);

  // The reviewer of #175: opened by a tap in All Sessions, both became an empty terminal and the typed text was gone.
  for (const [how, refused] of [["its computer took back the yes", true], ["it was closed", false]] as const) {
    test(`opened from All Sessions, its chat and what is typed stay when ${how}`, async () => {
      const app = await session(remote(), refused ? taken : {}, "allSessions");
      await app.waitUntil(() => app.texts().some((t) => t.includes("They agree, row for row.")), { timeout: 10_000 });
      await app.type("id:composer", "half typed");
      await app.host.send("app.daemonPush", { type: "worker_session_list", worker_sessions: [] });
      if (refused) await app.waitUntil(() => app.texts().includes(refusedLine), { timeout: 5_000 });
      else await app.wait(3_000);
      expect(app.shows("id:session-chat")).toBe(true);
      expect(app.shows("id:terminal-group")).toBe(false);
      expect(app.texts().some((t) => t.includes("They agree, row for row."))).toBe(true);
      expect(app.value("id:composer")).toBe("half typed");
      expect(framesOf(app.host.posts(), "terminal_open").some((f) => f.target_id === remote().id)).toBe(false);
    }, 30_000);
  }

  test("is still read here once its agent ended", async () => {
    const app = await session(remote({ status: "done" }));
    await app.waitUntil(() => app.texts().some((t) => t.includes("They agree, row for row.")), { timeout: 10_000 });
    expect(app.shows("id:session-elsewhere")).toBe(false);
  }, 30_000);

  test("on an older Mewla keeps its terminal, and says once what an update brings", async () => {
    const old = remote({ capabilities: { ...caps, structured_events: false }, computer_outdated: true, status: "done" });
    const app = await session(old);
    await app.waitFor("id:terminal-notice", { timeout: 10_000 });
    expect(app.texts()).toContain("Update Mewla on Mini to get this Session's chat here.");
    expect(app.shows("id:session-chat")).toBe(false);
    expect(app.shows("id:session-mode")).toBe(false);
    await app.press("id:terminal-notice");
    await app.host.send("links.open", { url: "mewla://brain" });
    await app.waitFor("id:composer", { timeout: 10_000 });
    await app.host.send("links.open", { url: `mewla://sessions/${old.id}` });
    await app.wait(1_500);
    expect(app.texts().some((t) => t.startsWith("Update Mewla on Mini"))).toBe(false);
  }, 40_000);
});
