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

// What headless cannot show: a code block or a table scrolling under the finger, the system's back gesture and the
// screen edges are proved on the lane phone (scripts/side-swipe-proof.sh).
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

  test("a short, slow swipe goes back", async () => {
    const app = await brainOnPhone();
    await app.drag("id:brain-chat", { x: -40 }, { hold: 400 });
    await app.drag("id:brain-chat", { x: 30 });
    await app.wait(400);
    expect(app.shows("id:tray-overlay")).toBe(false);
    expect(app.shows("id:computer-page")).toBe(false);
  }, 30_000);

  test("a sideways drag either way on a code block or a table opens nothing, even at their start; the words around them swipe", async () => {
    const table = ["| Problem | Cause | Fix | PR |", "|---|---|---|---|", `| Browsing takes 13–17 s | ${"every document's first paragraph is worked out again ".repeat(2)}| mark one first row | #136 |`].join("\n");
    const code = "```sh\nGH_TOKEN=$(gh auth token -u someone) gh api \"repos/example/project/commits?path=crates/platform-android/java/ScrollBox.java&per_page=10\"\n```";
    const replies = [
      { id: "code", seq: 40, kind: "assistant_message", timestamp: at(40), body: `The command:\n\n${code}\n\nEnd of the code reply.` },
      { id: "table", seq: 41, kind: "assistant_message", timestamp: at(41), body: `The fixes:\n\n${table}\n\nEnd of the table reply.` },
    ];
    const app = await open(APP, { platform: "android", width: 390, height: 844, storage: paired, host: phoneHost({ brain, conversations: { "brain-host": [...thread, ...replies] } }) });
    await app.waitFor("text:End of the table reply.", { timeout: 10_000 });
    for (const [on, x] of [["text:Browsing takes 13–17 s", 220], ["text:Browsing takes 13–17 s", -220], ["id:code-block", 220], ["id:code-block", -220]] as const) {
      await app.drag(on, { x });
      await app.wait(250);
      expect([on, x, app.shows("id:tray-overlay") || app.shows("id:computer-page")]).toEqual([on, x, false]);
    }
    // Only the table is the table's: the words of the same reply around it still swipe.
    await app.drag("text:End of the table reply.", { x: -220 });
    await app.waitFor("id:computer-page");
  }, 30_000);

  test("on the web the thread does not swipe", async () => {
    const app = await brainOnPhone("web");
    await app.drag("id:brain-chat", { x: 180 });
    await app.wait(400);
    expect(app.shows("id:tray-overlay")).toBe(false);
  }, 30_000);
});
