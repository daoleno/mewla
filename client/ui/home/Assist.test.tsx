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
    // The message box has the keyboard: a key lands in it with no tap before.
    await new Promise((resolve) => setTimeout(resolve, 300));
    await app.keyboard.press("x");
    await app.waitUntil(() => app.value("id:composer") === "half a thoughtx");
  }, 30_000);

  test("with Brain unable to start, the keyboard does not come up by itself once Brain is back later", async () => {
    const down = { ...brain, host_problem: { code: "not_ready", executor: "claude", detail: "Pick a theme", installed_executors: ["claude"] } };
    const app = await open(APP, { host: phoneHost({ brain }, {}), storage: paired, platform: "android" });
    await app.waitFor("id:composer", { timeout: 15_000 });
    const typed = async () => {
      await app.keyboard.press("k");
      return app.value("id:composer");
    };
    const back = async (after: number) => {
      await app.host.send("app.daemonPush", { type: "brain_snapshot", brain: down });
      await app.waitFor("text:Brain can't start");
      await app.host.send("assist.open", null);
      await new Promise((resolve) => setTimeout(resolve, after));
      await app.host.send("app.daemonPush", { type: "brain_snapshot", brain });
      await app.waitUntil(() => !app.texts().includes("Brain can't start"));
      await new Promise((resolve) => setTimeout(resolve, 300));
    };
    await back(5_500);
    expect(await typed()).toBe("");
    // Back in a moment, it does.
    await back(300);
    expect(await typed()).toBe("k");
  }, 30_000);
});
