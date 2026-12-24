import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";
const at = "2026-12-24T07:00:00.000Z";
const until = new Date(2026, 11, 24, 15, 40);
const session = (asleep: boolean) => ({
  id: "w1", name: "Watch the release", status: "running", cwd: "/home/me/mewla", command: "codex", provider: "codex",
  running_since: Date.parse(at), updated_at: Date.now(), ...(asleep ? { asleep_until: until.toISOString() } : {}),
});
const transcript = [
  { id: "u1", seq: 1, kind: "user_message", timestamp: at, body: "Watch the release to its end" },
  { id: "a1", seq: 2, kind: "assistant_message", timestamp: at, body: "Two of five are green." },
];

async function phone(asleep: boolean) {
  const daemon = { worker_sessions: [session(asleep)], conversations: { w1: transcript } };
  const app = await open(APP, { platform: "android", storage: paired, host: phoneHost(daemon) });
  await app.host.send("links.open", { url: "mewla://sessions/w1" });
  await app.waitFor("text:Two of five are green.", { timeout: 10_000 });
  await app.host.send("app.conversation", { worker: "w1", upserts: [], activity: { id: "t1", status: "running", started_at: at } });
  return app;
}

// Codex's Persistent mode: a turn asleep for hours is at work, and says until when instead of counting up.
describe("a Session whose agent sleeps within its turn", () => {
  test("says until when instead of Working", async () => {
    const app = await phone(true);
    await app.waitFor("id:sleeping", { timeout: 5_000 });
    expect(app.shows("text:/^∞ Sleeping until (15:40|3:40.PM)$/")).toBe(true);
    expect(app.shows("id:working")).toBe(false);
  }, 30_000);

  test("awake it works as ever", async () => {
    const app = await phone(false);
    await app.waitFor("id:working", { timeout: 5_000 });
    expect(app.shows("id:sleeping")).toBe(false);
  }, 30_000);
});
