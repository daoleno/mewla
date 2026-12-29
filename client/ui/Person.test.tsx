import { describe, expect, open, test } from "nsh/test";
import { framesOf, paired, phoneHost } from "./testing/fixtures";

const host = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: "2026-11-11T07:00:00.000Z" };
const start = (platform: "android" | "macos" | "web") => open("./FakeDaemonApp.tsx", {
  platform, storage: paired,
  host: phoneHost({ brain: { chat_thread_id: "t-now", host_worker: host }, conversations: { "brain-host": [{ id: "m0", seq: 0, kind: "assistant_message", role: "assistant", timestamp: "2026-11-11T07:00:00.000Z", body: "Message 0." }] } }),
});

describe("the computer hears that the person is there", () => {
  test("opened on a phone, once; a reconnect and the way out say nothing", async () => {
    const app = await start("android");
    const told = () => framesOf(app.host.posts(), "person_here").length;
    await app.waitFor("text:Message 0.", { timeout: 10_000 });
    await app.waitUntil(() => told() === 1);
    // Out of sight, and the connection comes back by itself: nobody is there.
    await app.setLifecycle("background");
    await app.host.send("app.daemonDrop");
    await app.wait(1500);
    expect(told()).toBe(1);
  }, 30_000);

  test("a Mac left open says nothing, started or connected again; the mouse moving over it does", async () => {
    const app = await start("macos");
    const told = () => framesOf(app.host.posts(), "person_here").length;
    await app.waitFor("text:Message 0.", { timeout: 10_000 });
    await app.host.send("app.daemonDrop");
    await app.wait(1500);
    // The mouse lay there when the window opened.
    await app.hover("id:home-cat");
    await app.wait(200);
    expect(told()).toBe(0);
    await app.hover("text:Message 0.");
    await app.waitUntil(() => told() === 1);
    await app.hover("id:home-cat");
    await app.wait(300);
    expect(told()).toBe(1);
  }, 30_000);

  test("a browser's page come back to says it, one that only loaded does not", async () => {
    const app = await start("web");
    const told = () => framesOf(app.host.posts(), "person_here").length;
    await app.waitFor("text:Message 0.", { timeout: 10_000 });
    await app.wait(500);
    expect(told()).toBe(0);
    await app.setLifecycle("background");
    await app.setLifecycle("active");
    await app.waitUntil(() => told() === 1);
  }, 30_000);
});
