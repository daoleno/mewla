import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../testing/fixtures";

// The phone's assist gesture with Mewla as its default assistant (Android: the assist.open event) on the whole app.
const APP = "../FakeDaemonApp.tsx";
const brain = { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: 1_762_840_800_000, process_id: 4242 } };

describe("the assist gesture", () => {
  test("with a Session open, Brain's chat comes to the front, its draft kept", async () => {
    const session = { id: "w1", name: "notes", status: "running", cwd: "/home/me/mewla", command: "claude", provider: "claude", started_at: 1_762_840_800_000, process_id: 77, updated_at: Date.now() };
    const transcript = [{ id: "u1", seq: 1, kind: "user_message", timestamp: "2026-11-11T07:00:00.000Z", body: "Write the plan" }];
    const host = phoneHost({ brain }, {});
    host.params = { daemon: { brain, worker_sessions: [session], conversations: { w1: transcript } } } as never;
    const app = await open(APP, { host, storage: paired, platform: "android" });
    await app.waitFor("id:composer", { timeout: 15_000 });
    await app.type("id:composer", "half a thought");
    await app.waitUntil(() => app.value("id:composer") === "half a thought");
    await app.host.send("links.open", { url: "mewla://sessions/w1" });
    await app.waitFor("text:Write the plan", { timeout: 10_000 });
    await app.host.send("assist.open", null);
    await app.waitUntil(() => !app.shows("text:Write the plan") && app.value("id:composer") === "half a thought", { timeout: 10_000 });
    expect(app.shows("id:composer")).toBe(true);
  }, 30_000);
});
