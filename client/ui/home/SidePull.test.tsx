import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";
const brain = { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: "2026-11-11T07:00:00.000Z" } };
const at = (i: number) => new Date(Date.UTC(2026, 10, 13, 1, 0, i)).toISOString();
const words = "A long line of words that wraps over several rows in a phone-sized chat. ".repeat(4);
const thread = Array.from({ length: 16 }, (_, i) => ({ id: `m${i}`, seq: i + 1, kind: i % 2 ? "assistant_message" : "user_message", timestamp: at(i), body: `Message ${i}. ${words}` }));

const brain0 = brain;
async function brainOnPhone(platform: "android" | "ios" | "web" = "android") {
  const app = await open(APP, { platform, storage: paired, host: phoneHost({ brain, conversations: { "brain-host": thread } }) });
  await app.waitFor("id:brain-chat", { timeout: 10_000 });
  await app.waitUntil(() => app.shows("id:brain-chat") && app.texts().some((t) => t.startsWith("Message 15.")), { timeout: 10_000 });
  return app;
}

// What headless cannot show: a code block or a table scrolling under the finger, the system's back gesture and the
// screen edges are proved on the lane phone (scripts/side-swipe-proof.sh).
describe("Brain's sideways swipes on a phone", () => {
  test("a finger moving right brings the cat's page, in from the left", async () => {
    const app = await brainOnPhone();
    await app.drag("id:brain-chat", { x: 180 });
    await app.waitFor("id:cat-panel");
    await app.waitFor("id:computer-page");
    expect(app.shows("id:tray-overlay")).toBe(false);
  }, 30_000);

  test("a finger moving left brings Work, the tray, in from the right", async () => {
    const app = await brainOnPhone();
    await app.drag("id:brain-chat", { x: -180 });
    await app.waitFor("id:tray-overlay");
    await app.waitFor("id:tray-title");
    expect(app.shows("id:cat-panel")).toBe(false);
  }, 30_000);

  test("each page goes back the way it came: the cat's page to the left, Work to the right", async () => {
    const app = await brainOnPhone();
    await app.drag("id:brain-chat", { x: 180 });
    await app.waitFor("id:cat-panel");
    // The wrong way does nothing; the way back closes it.
    await app.drag("id:cat-pan", { x: 180 });
    await app.wait(400);
    expect(app.shows("id:cat-panel")).toBe(true);
    await app.drag("id:cat-pan", { x: -180 });
    await app.waitUntil(() => !app.shows("id:cat-panel"), { timeout: 5_000 });
    await app.drag("id:brain-chat", { x: -180 });
    await app.waitFor("id:tray-pan");
    await app.drag("id:tray-pan", { x: -180 });
    await app.wait(400);
    expect(app.shows("id:tray-overlay")).toBe(true);
    await app.drag("id:tray-pan", { x: 180 });
    await app.waitUntil(() => !app.shows("id:tray-overlay"), { timeout: 5_000 });
  }, 40_000);

  test("a tap on the cat brings its page the same way, and the control's tap brings Work from the right", async () => {
    const app = await brainOnPhone();
    await app.press("id:home-cat");
    await app.waitFor("id:cat-panel");
    await app.drag("id:cat-pan", { x: -180 });
    await app.waitUntil(() => !app.shows("id:cat-panel"), { timeout: 5_000 });
    await app.press("id:state-control");
    await app.waitFor("id:tray-pan");
  }, 40_000);

  test("reading back through the thread with a sideways drift opens nothing", async () => {
    const app = await brainOnPhone();
    for (const by of [{ x: 40, y: 300 }, { x: -40, y: 300 }, { x: 60, y: -260 }]) {
      await app.drag("id:brain-chat", by);
      await app.wait(250);
      expect(app.shows("id:tray-overlay")).toBe(false);
      expect(app.shows("id:cat-panel")).toBe(false);
    }
  }, 30_000);

  test("a short, slow swipe goes back", async () => {
    const app = await brainOnPhone();
    await app.drag("id:brain-chat", { x: 40 }, { hold: 400 });
    await app.drag("id:brain-chat", { x: -30 });
    await app.wait(400);
    expect(app.shows("id:tray-overlay")).toBe(false);
    expect(app.shows("id:cat-panel")).toBe(false);
  }, 30_000);

  test("a swipe on the list moves between the project chips; only at All does a swipe right close the tray, and at the last chip it holds", async () => {
    const brain = { host_worker: { id: "host", name: "brain", status: "running" }, chat_thread_id: "t1", current_work: [
      { work_id: "w1", revision: 1, title: "w1", status: "running", unread_result: false, attempt_session_id: "alpha", attempt_delegated: true, shown: { title: "Ship the docs", line: "Two pages left", project: "Docs", changed_at: new Date(Date.now() - 60_000).toISOString() } },
      { work_id: "w2", revision: 1, title: "w2", status: "running", unread_result: false, attempt_session_id: "beta", attempt_delegated: true, shown: { title: "Fix sync", line: "Retry lands", project: "Sync", changed_at: new Date(Date.now() - 120_000).toISOString() } },
      { work_id: "w3", revision: 1, title: "w3", status: "done", unread_result: true, shown: { title: "Sync on resume", line: "Merged", project: "Sync", changed_at: new Date(Date.now() - 180_000).toISOString() } },
    ] };
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain: { ...brain0, workers: ["alpha", "beta"].map((id) => ({ id, status: "running" })), current_work: brain.current_work }, conversations: { "brain-host": thread } }) });
    await app.waitFor("id:brain-chat", { timeout: 10_000 });
    await app.drag("id:brain-chat", { x: -180 });
    await app.waitFor("id:tray-pan");
    await app.waitFor("text:Ship the docs");
    // All, Sync, Docs: a finger moving left goes on.
    await app.drag("id:tray-pan", { x: -180 });
    await app.waitUntil(() => !app.texts().includes("Ship the docs"));
    expect(app.texts()).toContain("Fix sync");
    await app.drag("id:tray-pan", { x: -180 });
    await app.waitUntil(() => !app.texts().includes("Fix sync"));
    expect(app.texts()).toContain("Ship the docs");
    // At the last chip it holds: the same chip, the tray still open.
    await app.drag("id:tray-pan", { x: -180 });
    await app.wait(500);
    expect(app.texts()).toContain("Ship the docs");
    expect(app.shows("id:tray")).toBe(true);
    // A finger moving right goes back, one chip at a time, and the tray stays while there is a chip before it.
    await app.drag("id:tray-pan", { x: 180 });
    await app.waitFor("text:Fix sync");
    await app.drag("id:tray-pan", { x: 180 });
    await app.waitFor("text:Ship the docs");
    await app.wait(300);
    expect(app.texts()).toContain("Fix sync");
    expect(app.shows("id:tray")).toBe(true);
    // At All, a finger moving right is the way back: it closes.
    await app.drag("id:tray-pan", { x: 180 });
    await app.waitUntil(() => !app.shows("id:tray"), { timeout: 5_000 });
  }, 40_000);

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
      expect([on, x, app.shows("id:tray-overlay") || app.shows("id:cat-panel")]).toEqual([on, x, false]);
    }
    // Only the table is the table's: the words of the same reply around it still swipe.
    await app.drag("text:End of the table reply.", { x: 220 });
    await app.waitFor("id:computer-page");
  }, 30_000);

  test("on the web the thread does not swipe", async () => {
    const app = await brainOnPhone("web");
    await app.drag("id:brain-chat", { x: 180 });
    await app.wait(400);
    expect(app.shows("id:tray-overlay")).toBe(false);
  }, 30_000);
});
