import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../testing/fixtures";

/**
 * Owner 12-25: a band stood behind the composer and cut the conversation off in a straight line, taller with the
 * Christmas cat on it. The composer floats over the thread: the thread runs to the bottom of the page, and ends
 * above whatever height the composer has.
 */
const APP = "../FakeDaemonApp.tsx";
const SLOW = { timeout: 10_000 };
const at = (i: number) => new Date(Date.UTC(2026, 11, 25, 7, 0, i)).toISOString();
const words = "A long line of words that wraps over several rows in a phone-sized chat. ";
const thread = Array.from({ length: 30 }, (_, i) => ({ id: `m${i}`, seq: i + 1, kind: i % 2 ? "assistant_message" : "user_message", timestamp: at(i), body: i === 29 ? "The very last line." : `Message ${i}. ${words.repeat(3)}` }));
const brain = { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: at(0) } };
const session = { id: "w1", name: "longchat", status: "done", cwd: "/home/me/mewla", command: "claude", provider: "claude", updated_at: Date.now() };

type App = Awaited<ReturnType<typeof open>>;

async function chat(where: "brain" | "session", christmas = false, platform: "android" | "ios" = "android"): Promise<{ app: App; list: string; worker: string }> {
  const daemon = phoneHost({ brain, worker_sessions: [session], conversations: { "brain-host": thread, w1: thread } });
  const app = await open(APP, { platform, width: 412, height: 915, safeArea: { top: 47, bottom: 34, left: 0, right: 0 }, storage: paired, clock: { time: Date.UTC(2026, 11, 25, 10) }, host: { ...daemon, params: { ...daemon.params, christmas } } });
  if (where === "session") await app.host.send("links.open", { url: "mewla://sessions/w1" });
  const list = where === "brain" ? "id:brain-chat" : "id:session-chat";
  await app.waitFor(list, SLOW);
  await app.waitFor("text:The very last line.", SLOW);
  await app.wait(500);
  return { app, list, worker: where === "brain" ? "brain-host" : "w1" };
}

const bottom = (app: App, id: string) => {
  const box = app.layout(id)!;
  return box.y + box.height;
};
/** The last line stands above all of the composer, just above it: neither under it nor far off. */
function endsAbove(app: App, what: string, line = "text:The very last line.") {
  const gap = app.layout("id:composer-dock")!.y - bottom(app, line);
  expect([what, gap >= 0 && gap < 60 ? "just above" : Math.round(gap)]).toEqual([what, "just above"]);
  expect([what, app.shows("id:jump-latest")]).toEqual([what, false]);
}

for (const [where, platform] of [["brain", "android"], ["session", "android"], ["brain", "ios"], ["session", "ios"]] as const) {
  describe(`the composer over ${where === "brain" ? "Brain's" : "a Session's"} thread, ${platform}`, () => {
    test("the thread runs under it to the bottom of the page, and ends above it whatever its height", async () => {
      const { app, list } = await chat(where, false, platform);
      expect(Math.round(bottom(app, list))).toBe(Math.round(bottom(app, "id:composer-dock")));
      expect(app.layout(list)!.y + app.layout(list)!.height).toBeGreaterThan(bottom(app, "id:composer-field"));
      endsAbove(app, "at rest");
      await app.type("id:composer", "one\ntwo\nthree\nfour");
      await app.wait(500);
      endsAbove(app, "several lines");
      await app.paste("id:composer", { files: ["assets/pets/p13/working.webp"] });
      await app.waitFor("id:attachment-tray", SLOW);
      await app.wait(500);
      endsAbove(app, "a file attached");
      await app.setKeyboardHeight(300);
      await app.wait(500);
      expect(bottom(app, "id:composer-dock")).toBeLessThanOrEqual(615.5);
      expect(Math.round(bottom(app, list))).toBe(Math.round(bottom(app, "id:composer-dock")));
      endsAbove(app, "the keyboard up");
      await app.setKeyboardHeight(0);
      await app.wait(500);
      endsAbove(app, "the keyboard down");
      await app.clear("id:composer");
      await app.wait(500);
      endsAbove(app, "short again");
    }, 60_000);

    test("follows a reply as it streams, and keeps the reader's place when the composer grows", async () => {
      const { app, list, worker } = await chat(where, false, platform);
      for (let n = 1; n <= 6; n += 1) {
        await app.host.send("app.conversation", { worker, upserts: [{ id: "r1", seq: 100, kind: "assistant_message", timestamp: at(100), body: `${words.repeat(n * 2)}\n\nEnd of the reply.` }], activity: { id: "turn-9", status: "running", started_at: at(100) } });
        await app.wait(200);
      }
      await app.host.send("app.conversation", { worker, upserts: [], activity: null });
      await app.wait(2500);
      endsAbove(app, "after the stream", "text:End of the reply.");
      await app.scroll(list, -1200);
      await app.wait(300);
      const jump = app.layout("id:jump-latest")!;
      expect(jump.y + jump.height).toBeLessThanOrEqual(app.layout("id:composer-dock")!.y);
      const seen = app.texts().filter((t) => t.startsWith("Message "))[0]!;
      const before = app.layout(`text:${seen}`)!.y;
      await app.type("id:composer", "one\ntwo\nthree\nfour");
      await app.wait(500);
      expect(Math.abs(app.layout(`text:${seen}`)!.y - before)).toBeLessThanOrEqual(1);
      expect(app.shows("id:jump-latest")).toBe(true);
      await app.press("id:jump-latest");
      await app.wait(800);
      endsAbove(app, "after the jump", "text:End of the reply.");
    }, 60_000);
  });
}

describe("what sits on the composer", () => {
  test("Christmas: the last line clears the cat, asleep and singing", async () => {
    const { app } = await chat("brain", true);
    await app.waitFor("id:christmas-cat", SLOW);
    await app.wait(500);
    endsAbove(app, "asleep");
    expect(bottom(app, "text:The very last line.")).toBeLessThanOrEqual(app.layout("id:christmas-cat")!.y);
    await app.press("id:christmas-cat");
    await app.wait(500);
    endsAbove(app, "singing");
    expect(bottom(app, "text:The very last line.")).toBeLessThanOrEqual(app.layout("id:christmas-cat")!.y);
  }, 60_000);
});
