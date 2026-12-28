import { describe, expect, open, test } from "nsh/test";
import { framesOf, paired, phoneHost } from "../testing/fixtures";

// One piece of Brain's chat held (owner 12-28): Reply, an emoji, Copy, Select text; the quote and the way back to it.
const APP = "../FakeDaemonApp.tsx";
const at = (s: number) => new Date(Date.now() - 600_000 + s * 1000).toISOString();
const row = (id: string, seq: number, role: "user" | "assistant", body: string, extra: Record<string, unknown> = {}) => ({ id, seq, timestamp: at(seq), kind: `${role}_message`, role, body, ...extra });
const part = (title: string, id: string, words: string) => `[${title}](mewla://brain/work/${id})\n\n${words}`;
const TWO = ["Both moved this morning.", part("Pricing page", "w-price", "The new layout is ready."), part("Checkout", "w-check", "The fix is written. Shall I put it live tonight?")].join("\n\n");
const work = (id: string, title: string) => ({ work_id: id, revision: 1, title, status: "working", unread_result: false });

async function brainWith(events: Record<string, unknown>[], brain: Record<string, unknown> = {}, platform: "android" | "macos" = "android") {
  const app = await open(APP, { platform, width: platform === "macos" ? 1280 : 390, height: 844, storage: paired, host: phoneHost({
    brain: { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: at(0) }, current_work: [work("w-price", "Pricing page"), work("w-check", "Checkout")], takes_emoji: true, ...brain },
    conversations: { "brain-host": events },
  }) });
  await app.waitFor("id:composer", { timeout: 10_000 });
  await app.waitFor("id:holdable");
  return app;
}
type App = Awaited<ReturnType<typeof brainWith>>;
const sent = (app: App, type: string) => framesOf(app.host.posts(), type) as unknown as Record<string, any>[];

describe("a held piece of Brain's chat", () => {
  test("Reply quotes that Work's words in the composer, goes out bound to them, and the bubble shows them", async () => {
    const app = await brainWith([row("u0", 1, "user", "How are they?"), row("m1", 2, "assistant", TWO)]);
    expect(app.count("id:holdable")).toBe(4);
    await app.longPress("id:holdable >> nth=3");
    await app.waitFor("id:hold-emoji");
    // iOS makes a named menu one element to VoiceOver, its rows out of reach (12-28).
    expect([app.count("role:menu"), app.count("label:Message")]).toEqual([1, 0]);
    await app.press("id:hold-reply");
    await app.waitFor("id:composer-quote");
    await app.type("id:composer", "Yes, tonight");
    await app.press("id:send");
    await app.waitFor("id:bubble-quote");
    expect(sent(app, "send_input").map(({ text, work_id, reply_to }) => ({ text, work_id, reply_to }))).toEqual([
      { text: "Yes, tonight", work_id: "w-check", reply_to: { message_id: "m1", from: "brain", words: "The fix is written. Shall I put it live tonight?", text: "The fix is written. Shall I put it live tonight?" } },
    ]);
    expect(app.shows("id:composer-quote")).toBe(false);
    // The quote leads back to that piece, marked for a moment.
    await app.press("id:bubble-quote");
    await app.waitFor("id:piece-visited", { timeout: 5_000 });
  });

  test("an emoji goes to the computer with its piece, sits on it, and a second pick of it takes it back", async () => {
    const app = await brainWith([row("m1", 2, "assistant", TWO)]);
    await app.longPress("id:holdable >> nth=2");
    await app.press("id:hold-emoji-1");
    await app.waitFor("id:emoji-badge");
    await app.waitUntil(() => sent(app, "brain_react").length === 1);
    expect(sent(app, "brain_react")[0]).toMatchObject({ emoji: "👍", work_id: "w-check", reply_to: { message_id: "m1", from: "brain", words: "The fix is written. Shall I put it live tonight?" } });
    await app.press("id:emoji-badge");
    await app.press("id:hold-emoji-1");
    await app.waitUntil(() => sent(app, "brain_react").length === 2 && !app.shows("id:emoji-badge"));
    expect(sent(app, "brain_react")[1]).toMatchObject({ emoji: "" });
  });

  test("the computer's emoji show on their piece alone", async () => {
    const app = await brainWith([row("m1", 2, "assistant", TWO, { reactions: [{ emoji: "🎉", words: "The new layout is ready.", work_id: "w-price" }] })]);
    await app.waitFor("id:emoji-badge");
    expect(app.count("id:emoji-badge")).toBe(1);
    expect(app.texts()).toContain("🎉");
  });

  test("a computer from before emoji offers none, and Reply still works", async () => {
    const app = await brainWith([row("m1", 2, "assistant", "Quiet night.")], { takes_emoji: undefined });
    await app.longPress("id:holdable >> nth=0");
    await app.waitFor("id:hold-reply");
    expect(app.shows("id:hold-emoji")).toBe(false);
  });

  test("a result is held as one card and answered with its Work", async () => {
    const result = { id: "work:r1", seq: 3, timestamp: at(3), kind: "status", source: "work_result", status: "session.done", title: "Pricing page", body: "The preview is up.", work_id: "w-price", work_session_id: "@9", work_review_state: "resolved", work_session_state: "finalized", work_result_current: true };
    const app = await brainWith([row("m1", 2, "assistant", "Quiet night."), result]);
    await app.waitUntil(() => app.count("id:holdable") === 2);
    await app.longPress("id:holdable >> nth=1");
    await app.press("id:hold-reply");
    await app.waitFor("id:composer-quote");
    await app.type("id:composer", "Thanks");
    await app.press("id:send");
    await app.waitUntil(() => sent(app, "send_input").length === 1);
    expect(sent(app, "send_input")[0]).toMatchObject({ text: "Thanks", work_id: "w-price", reply_to: { message_id: "work:r1", from: "brain" } });
  });

  test("on a Mac a right click on the words opens the same menu, with nothing to select by hand", async () => {
    const app = await brainWith([row("m1", 2, "assistant", "Quiet night.")], {}, "macos");
    await app.rightClick("id:holdable >> nth=0");
    await app.waitFor("id:hold-reply");
    expect(app.shows("id:hold-emoji")).toBe(true);
    expect(app.shows("id:hold-select")).toBe(false);
  });
});
