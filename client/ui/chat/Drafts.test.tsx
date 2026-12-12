import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";
const host_worker = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: 1_762_840_800_000, process_id: 4242 };
const brain = { chat_thread_id: "t-now", host_worker };
const session = { id: "w1", name: "notes", status: "running", cwd: "/home/me/mewla", command: "claude", provider: "claude", started_at: 1_762_840_800_000, process_id: 77, updated_at: Date.now() };
const transcript = [
  { id: "u1", seq: 1, kind: "user_message", timestamp: "2026-11-11T07:00:00.000Z", body: "Write the plan" },
  { id: "a1", seq: 2, kind: "assistant_message", timestamp: "2026-11-11T07:00:05.000Z", body: "Wrote [the plan](/home/me/mewla/plan.md)." },
];
const daemon = { brain, worker_sessions: [session], conversations: { w1: transcript } };

async function app() {
  const opened = await open(APP, { platform: "android", storage: paired, host: phoneHost(daemon) });
  await opened.waitFor("id:composer", { timeout: 10_000 });
  await opened.waitFor("text:What should Brain do?", { timeout: 10_000 });
  return opened;
}

// 12-13: a stranger's first Brain screen is a greeting with what to try, not the agent narrating its start.
describe("Brain's empty thread", () => {
  test("offers what to try first; a tap puts it in the composer", async () => {
    const a = await app();
    expect(a.shows("id:brain-starters")).toBe(true);
    await a.press("id:brain-starter-2");
    await a.waitUntil(() => a.value("id:composer") === "Remind me at 6 pm to stretch", { timeout: 5_000 });
  }, 20_000);

  // The 12-13 Mac walk: a nearly full disk's Watch alert reached Brain before the person said anything, and its reply
  // filled the thread, so what to try never showed. It stays under such rows until the person's first message.
  test("what to try stays under Brain's rows until the person's first message", async () => {
    const watchReply = { id: "a0", seq: 1, kind: "assistant_message", timestamp: "2026-11-11T07:00:00.000Z", body: "Your disk is nearly full, but memory and CPU are fine." };
    const opened = await open(APP, { platform: "android", storage: paired, host: phoneHost({ ...daemon, conversations: { ...daemon.conversations, "brain-host": [watchReply] } }) });
    await opened.waitFor("text:Your disk is nearly full, but memory and CPU are fine.", { timeout: 10_000 });
    await opened.waitFor("id:brain-starters", { timeout: 5_000 });
    await opened.press("id:brain-starter-0");
    await opened.waitUntil(() => opened.value("id:composer") === "What can you do for me?", { timeout: 5_000 });
  }, 20_000);
});

describe("a draft survives a page pushed over its chat (SPEC §3.8)", () => {
  test("home: typed, a Session opened from the tray, Back: the text is still there", async () => {
    const a = await app();
    await a.type("id:composer", "half a thought");
    await a.waitUntil(() => a.value("id:composer") === "half a thought");
    await a.press("id:state-control");
    await a.waitFor("id:tray-row");
    await a.press("id:tray-row");
    await a.waitFor("text:Write the plan", { timeout: 10_000 });
    await a.back();
    await a.waitFor("id:home-header");
    await a.waitUntil(() => a.value("id:composer") === "half a thought", { timeout: 3_000 });
  }, 25_000);

  test("home: typed, a page opened by a link, Back: the text is still there", async () => {
    const a = await app();
    await a.type("id:composer", "half a thought");
    await a.waitUntil(() => a.value("id:composer") === "half a thought");
    await a.host.send("links.open", { url: "mewla://sessions/w1" });
    await a.waitFor("text:Write the plan", { timeout: 10_000 });
    await a.back();
    await a.waitFor("id:home-header");
    await a.waitUntil(() => a.value("id:composer") === "half a thought", { timeout: 3_000 });
  }, 25_000);

  test("a Session: typed, a file opened from its chat, Back: the text is still there", async () => {
    const a = await app();
    await a.host.send("links.open", { url: "mewla://sessions/w1" });
    await a.waitFor("text:the plan", { timeout: 10_000 });
    await a.type("id:composer", "and the tests");
    await a.waitUntil(() => a.value("id:composer") === "and the tests");
    await a.press("text:the plan");
    await a.waitFor("id:file-preview", { timeout: 10_000 });
    await a.back();
    await a.waitFor("text:Write the plan");
    await a.waitUntil(() => a.value("id:composer") === "and the tests", { timeout: 3_000 });
  }, 25_000);
});
