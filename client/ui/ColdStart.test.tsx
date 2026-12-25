import { describe, expect, open, test } from "nsh/test";
import { brainThreadScopeKey } from "../core/brain";
import { chatCacheKey } from "../core/conversation/draft";
import { KEPT_CONVERSATION_EVENTS } from "../core/conversation/thread";
import { paired, phoneHost } from "./testing/fixtures";

/**
 * SPEC §16.2, first rule (craft plan 12-06, wave 5): a cold start shows the last content at once. Brain's thread as it
 * last showed (its last messages) is kept on the phone, so the app opens on it while the computer is still away; the
 * computer's own copy replaces it when it answers.
 */
const host = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: "2026-12-06T07:00:00.000Z" };
const brain = { chat_thread_id: "t-now", host_worker: host };
const ts = (i: number) => new Date(Date.UTC(2026, 11, 6, 7, 0, 0) + i * 1000).toISOString();
const say = (i: number, body: string) => ({ id: `m${i}`, seq: i, kind: i % 2 ? "assistant_message" : "user_message", role: i % 2 ? "assistant" : "user", timestamp: ts(i), body });
const key = chatCacheKey("s1", host.id, brainThreadScopeKey("t-now"));

describe("a cold start", () => {
  test("opens on Brain's last messages while the computer is away; its own copy takes over when it answers", async () => {
    const kept = { available: true, events: [say(0, "Kept question."), say(1, "Kept answer from the last run.")] };
    const daemon = { brain, conversations: { "brain-host": [...kept.events, say(3, "Said since.")] } };
    const app = await open("./FakeDaemonApp.tsx", {
      platform: "android",
      storage: {
        ...paired,
        "mewla:v1:brain_last_chat:s1": JSON.stringify(brain),
        "mewla:v1:brain_last_conversation:s1": JSON.stringify({ key, conversation: kept }),
      },
      host: { ...phoneHost(daemon), params: { daemon, christmas: false, refuseSockets: ["127.0.0.1:1/"] } },
    });
    await app.waitFor("text:Kept answer from the last run.", { timeout: 5_000 });
    expect(app.texts().join("\n")).not.toContain("Said since.");
    await app.host.send("app.refuseSockets", []);
    await app.waitFor("text:Said since.", { timeout: 20_000 });
  }, 40_000);

  test("keeps the thread's last messages, not all of it, once it settles", async () => {
    const events = Array.from({ length: KEPT_CONVERSATION_EVENTS + 10 }, (_, i) => say(i, `Message ${i}.`));
    const app = await open("./FakeDaemonApp.tsx", { platform: "android", storage: paired, host: phoneHost({ brain, conversations: { "brain-host": events } }) });
    await app.waitFor(`text:Message ${events.length - 1}.`, { timeout: 10_000 });
    await app.wait(2_000);
    const raw = app.storage()["mewla:v1:brain_last_conversation:s1"];
    const stored = JSON.parse(String(raw)) as { key: string; conversation: { events: { id: string }[] } };
    expect(stored.key).toBe(key);
    expect(stored.conversation.events.map((e) => e.id)).toEqual(events.slice(-KEPT_CONVERSATION_EVENTS).map((e) => e.id));
  }, 40_000);
});
