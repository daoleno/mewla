import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost, pressWhenEnabled, typeUntil } from "../testing/fixtures";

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

// 12-14 (owner): Brain's thread offers no fixed examples. A blank thread keeps its one short line; rows, a running turn
// and a conversation leave no empty placeholder; what the composer holds and sends is the person's own.
const EXAMPLES = ["What can you do for me?", "Fix a failing test in my project", "Remind me at 6 pm to stretch"];
const noExamples = (a: Awaited<ReturnType<typeof open>>) => {
  expect(a.shows("id:brain-starters")).toBe(false);
  for (const text of EXAMPLES) expect(a.shows(`text:${text}`)).toBe(false);
};
const watchReply = { id: "a0", seq: 1, kind: "assistant_message", timestamp: "2026-11-11T07:00:00.000Z", body: "Your disk is nearly full, but memory and CPU are fine." };
const withBrainRows = (rows: Record<string, unknown>[], extra: Record<string, unknown> = {}) =>
  phoneHost({ ...daemon, conversations: { ...daemon.conversations, "brain-host": rows }, ...extra });

describe("Brain's thread offers no fixed examples", () => {
  test("a blank thread keeps its short line; a draft is typed and sent", async () => {
    const opened = await open(APP, { platform: "android", storage: paired, host: withBrainRows([], { admitsInput: { reply: "On it." } }) });
    await opened.waitFor("id:composer", { timeout: 10_000 });
    await opened.waitFor("text:What should Brain do?", { timeout: 10_000 });
    noExamples(opened);
    await typeUntil(opened, "id:composer", "Plan my week", "id:send");
    await opened.waitUntil(() => opened.value("id:composer") === "Plan my week");
    await pressWhenEnabled(opened, "id:send");
    await opened.waitFor("text:On it.", { timeout: 10_000 });
    expect(opened.shows("text:Plan my week")).toBe(true);
    expect(opened.shows("text:What should Brain do?")).toBe(false);
    noExamples(opened);
  }, 30_000);

  test("background rows only, before the person has written: no examples under them, the composer still takes a draft", async () => {
    const opened = await open(APP, { platform: "android", storage: paired, host: withBrainRows([watchReply]) });
    await opened.waitFor("text:Your disk is nearly full, but memory and CPU are fine.", { timeout: 10_000 });
    await opened.wait(500);
    noExamples(opened);
    await typeUntil(opened, "id:composer", "half a thought", "id:send");
    await opened.waitUntil(() => opened.value("id:composer") === "half a thought", { timeout: 5_000 });
  }, 20_000);

  test("working with no message from the person: only the Working line, no examples", async () => {
    const opened = await open(APP, { platform: "android", storage: paired, host: withBrainRows([watchReply]) });
    await opened.waitFor("text:Your disk is nearly full, but memory and CPU are fine.", { timeout: 10_000 });
    await opened.host.send("app.conversation", { worker: "brain-host", upserts: [], activity: { id: "turn-1", status: "running", started_at: new Date(Date.now() - 20_000).toISOString() } });
    await opened.waitFor("id:working", { timeout: 5_000 });
    await opened.wait(500);
    noExamples(opened);
    await opened.type("id:composer", "while you work");
    await opened.waitUntil(() => opened.value("id:composer") === "while you work", { timeout: 5_000 });
  }, 20_000);

  test("working on a blank thread: no examples beside the Working line", async () => {
    const opened = await open(APP, { platform: "android", storage: paired, host: withBrainRows([]) });
    await opened.waitFor("id:composer", { timeout: 10_000 });
    await opened.host.send("app.conversation", { worker: "brain-host", upserts: [], activity: { id: "turn-1", status: "running", started_at: new Date(Date.now() - 20_000).toISOString() } });
    await opened.waitFor("id:working", { timeout: 5_000 });
    await opened.wait(500);
    noExamples(opened);
  }, 20_000);

  test("an existing conversation: its own rows, no examples", async () => {
    const opened = await open(APP, { platform: "android", storage: paired, host: withBrainRows(transcript) });
    await opened.waitFor("text:Write the plan", { timeout: 10_000 });
    await opened.wait(500);
    noExamples(opened);
  }, 20_000);
});

describe("a draft survives a page pushed over its chat (SPEC §3.8)", () => {
  test("home: typed, a Session opened from the tray, Back: the text is still there", async () => {
    const a = await app();
    await a.type("id:composer", "half a thought");
    await a.waitUntil(() => a.value("id:composer") === "half a thought");
    await a.press("id:state-control");
    await a.waitFor("id:tray-all-sessions");
    await a.press("id:tray-all-sessions");
    await a.press("id:session-row");
    await a.waitFor("text:Write the plan", { timeout: 10_000 });
    await a.back();
    await a.waitFor("id:sessions");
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
