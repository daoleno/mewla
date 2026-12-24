import { describe, expect, open, test } from "nsh/test";
import { framesOf, paired, phoneHost } from "../testing/fixtures";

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

async function session(worker: Record<string, unknown>) {
  const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain: {}, worker_sessions: [worker], conversations: { [String(worker.id)]: transcript },
    replies: { computers: { type: "computers", open_requests: 0, remote_terminal: true, computers: [{ daemon_id: "ab".repeat(32), name: "Mini", online: true }] } } }) });
  await app.waitFor("id:home-cat", { timeout: 15_000 });
  await app.host.send("links.open", { url: `mewla://sessions/${String(worker.id)}` });
  return app;
}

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
