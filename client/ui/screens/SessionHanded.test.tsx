import { describe, expect, open, test } from "nsh/test";
import { framesOf, paired, phoneHost, pressWhenEnabled, typeUntil } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";
const at = "2026-12-31T07:00:00.000Z";
const session = (patch: object) => ({ id: "w1", name: "Price list", status: "done", cwd: "/home/me/mewla", command: "claude", provider: "claude", delegated: true, updated_at: Date.now(), ...patch });
const transcript = [
  { id: "u1", seq: 1, kind: "user_message", timestamp: at, body: "Update the price list" },
  { id: "a1", seq: 2, kind: "assistant_message", timestamp: at, body: "The list is ready." },
];

// 12-31: a Session that has said "Done" queues what it is sent until its turn stops; its program ended with a message in that queue.
describe("a message its agent stopped without reading", () => {
  test("says Not sent with Try again, and no Working line over a transcript cut off mid-turn", async () => {
    const daemon = { worker_sessions: [session({})], conversations: { w1: transcript }, replies: { send_input: { type: "input_sent" } } };
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost(daemon) });
    await app.host.send("links.open", { url: "mewla://sessions/w1" });
    await app.waitFor("text:The list is ready.", { timeout: 10_000 });
    await app.host.send("app.conversation", { worker: "w1", upserts: [], activity: { id: "t1", status: "running", started_at: at } });
    await typeUntil(app, "id:composer", "And the tax?", "id:send");
    await pressWhenEnabled(app, "id:send");
    await app.waitUntil(() => framesOf(app.host.posts(), "send_input").length === 1, { timeout: 5_000 });
    await app.host.send("app.daemonPush", { type: "worker_session_updated", worker_session: session({ status: "running", handed: "waiting" }) });
    await app.waitFor("id:working", { timeout: 5_000 });
    expect(app.shows("id:retry")).toBe(false);
    await app.host.send("app.daemonPush", { type: "worker_session_updated", worker_session: session({ status: "unknown", handed: "not_sent" }) });
    await app.waitFor("id:retry", { timeout: 5_000 });
    expect(app.shows("text:/Not sent/")).toBe(true);
    expect(app.shows("id:working")).toBe(false);
    await app.press("id:retry");
    await app.waitUntil(() => framesOf(app.host.posts(), "send_input").length === 2, { timeout: 5_000 });
  }, 30_000);
});
