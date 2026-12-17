import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";
const brain = { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: "2026-11-11T07:00:00.000Z" } };
const at = (i: number) => new Date(Date.UTC(2026, 10, 13, 1, 0, i)).toISOString();
const words = "A long line of words that wraps over several rows in a phone-sized chat. ".repeat(4);
const thread = Array.from({ length: 16 }, (_, i) => ({ id: `m${i}`, seq: i + 1, kind: i % 2 ? "assistant_message" : "user_message", timestamp: at(i), body: `Message ${i}. ${words}` }));

async function brainOnPhone(platform: "android" | "ios" | "web" = "android") {
  const app = await open(APP, { platform, storage: paired, host: phoneHost({ brain, conversations: { "brain-host": thread } }) });
  await app.waitFor("id:brain-chat", { timeout: 10_000 });
  await app.waitUntil(() => app.shows("id:brain-chat") && app.texts().some((t) => t.startsWith("Message 15.")), { timeout: 10_000 });
  return app;
}

// What headless cannot show: a code block or a table that can still scroll keeps a sideways drag from the page's pan
// (NSH's Box.scrollTakes on Android, pan_scroll_handoff on iOS); headless runs no such scroll inside a TextView, so
// that, the system's back gesture and the screen edges are proved on the lane phone (scripts/side-swipe-proof.sh).
describe("Brain's sideways swipes on a phone", () => {
  test("a finger moving left brings the cat's page", async () => {
    const app = await brainOnPhone();
    await app.drag("id:brain-chat", { x: -180 });
    await app.waitFor("id:computer-page");
  }, 30_000);

  test("a finger moving right brings Work, the tray", async () => {
    const app = await brainOnPhone();
    await app.drag("id:brain-chat", { x: 180 });
    await app.waitFor("id:tray-overlay");
    await app.waitFor("id:tray-title");
  }, 30_000);

  test("reading back through the thread with a sideways drift opens nothing", async () => {
    const app = await brainOnPhone();
    for (const by of [{ x: 40, y: 300 }, { x: -40, y: 300 }, { x: 60, y: -260 }]) {
      await app.drag("id:brain-chat", by);
      await app.wait(250);
      expect(app.shows("id:tray-overlay")).toBe(false);
      expect(app.shows("id:computer-page")).toBe(false);
    }
  }, 30_000);

  test("a short swipe goes back; a long press then a drag is selecting, not swiping", async () => {
    const app = await brainOnPhone();
    await app.drag("id:brain-chat", { x: -40 }, { hold: 400 });
    await app.drag("id:brain-chat", { x: 30 });
    await app.drag("id:brain-chat", { x: 180 }, { hold: 700 });
    await app.wait(400);
    expect(app.shows("id:tray-overlay")).toBe(false);
    expect(app.shows("id:computer-page")).toBe(false);
  }, 30_000);

  test("on the web the thread does not swipe", async () => {
    const app = await brainOnPhone("web");
    await app.drag("id:brain-chat", { x: 180 });
    await app.wait(400);
    expect(app.shows("id:tray-overlay")).toBe(false);
  }, 30_000);
});
