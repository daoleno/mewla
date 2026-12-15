import { describe, expect, open, test } from "nsh/test";
import { framesOf, paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";
const brain = { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: "2026-11-11T07:00:00.000Z" } };
const session = (id: string, patch: Record<string, unknown> = {}) => ({ id, name: id, status: "blocked", cwd: "/home/me/mewla", command: "claude", provider: "claude", updated_at: Date.now(), ...patch });
const TYPED = "十分钟后再试一次";

// One question, one answer: the shape Teddy's card had (12-15). Picking a row goes on to the review and Submit; typing in
// Other must reach the same review, not leave the card with no way to send (owner 12-15).
const oneOf = (multi: boolean) => ({ id: "p-1", kind: "choice", provider: "claude", title: "Waiting for your choice", call_id: "c-1", questions: [{ header: "Retry", question: "When should it run again?", multi_select: multi,
  allows_other: true, options: [{ number: 1, label: "Now" }, { number: 2, label: "Tomorrow" }] }] });
const asked = (multi: boolean) => ({
  id: "claude-tool:toolu_1", seq: 1, timestamp: new Date().toISOString(), kind: "tool", tool_name: "AskUserQuestion", call_id: "toolu_1",
  choice: { kind: "AskUserQuestion", state: "pending", questions: [{ header: "Retry", question: "When should it run again?", multi_select: multi, options: [{ label: "Now" }, { label: "Tomorrow" }] }] },
});

const sessions = (multi = false, storage: Record<string, string> = paired) => open(APP, { platform: "android", storage, host: phoneHost({ brain, worker_sessions: [session("play", { delegated: true, prompt: oneOf(multi) })],
  replies: { answer_prompt: { type: "prompt_answered" } } }) });
const brains = (multi = false, storage: Record<string, string> = paired) => open(APP, { platform: "android", storage, host: phoneHost({ brain, conversations: { "brain-host": [asked(multi)] }, replies: { answer_choice: { type: "choice_answered" } } }) });

async function ready(app: Awaited<ReturnType<typeof open>>) {
  await app.waitFor("id:request-card", { timeout: 10_000 });
  await app.wait(500);
}

for (const [where, start, via] of [["a Session's question", sessions, "answer_prompt"], ["Brain's question", brains, "answer_choice"]] as const) {
  describe(`one single-choice question in ${where}: Other reaches the review and Submit`, () => {
    test("typed Other: Review, the answer in the review, Submit sends it as typed", async () => {
      const app = await start();
      await ready(app);
      await app.press("id:choice-other-open");
      // Blank cannot go on.
      await app.waitFor("id:choice-next");
      expect(app.enabled("id:choice-next")).toBe(false);
      await app.type("id:choice-other", "   ");
      expect(app.enabled("id:choice-next")).toBe(false);
      await app.type("id:choice-other", TYPED);
      await app.waitUntil(() => app.enabled("id:choice-next"));
      expect(app.texts()).toContain("Review");
      expect(app.shows("id:choice-submit")).toBe(false);
      await app.press("id:choice-next");
      await app.waitFor("id:choice-submit");
      expect(app.texts()).toContain("Review your answers");
      expect(app.texts()).toContain(TYPED);
      await app.press("id:choice-submit");
      await app.waitFor("id:request-sealed", { timeout: 10_000 });
      const frame = framesOf(app.host.posts(), via).at(-1) as Record<string, any>;
      const answers = (frame.prompt_answer ?? frame.choice_answer).answers;
      expect(answers).toEqual([{ selected: [], other: TYPED }]);
      expect(app.texts()).toContain(TYPED);
    }, 25_000);

    test("back from the review keeps what was typed, and it can be changed", async () => {
      const app = await start();
      await ready(app);
      await app.press("id:choice-other-open");
      await app.type("id:choice-other", TYPED);
      await app.press("id:choice-next");
      await app.waitFor("id:choice-submit");
      await app.press("id:choice-back");
      await app.waitFor("id:choice-other");
      expect(app.value("id:choice-other")).toBe(TYPED);
      await app.clear("id:choice-other");
      await app.type("id:choice-other", "明天");
      await app.press("id:choice-next");
      await app.waitFor("id:choice-submit");
      expect(app.texts()).toContain("明天");
      expect(app.texts()).not.toContain(TYPED);
    }, 25_000);

    test("a reload keeps what was typed, and Review is there to go on", async () => {
      const app = await start();
      await ready(app);
      await app.press("id:choice-other-open");
      await app.type("id:choice-other", TYPED);
      await app.wait(600);
      const again = await start(false, app.storage());
      await ready(again);
      await again.waitUntil(() => again.value("id:choice-other") === TYPED, { timeout: 3_000 });
      expect(again.enabled("id:choice-next")).toBe(true);
    }, 25_000);

    test("a listed option still goes straight to the review, Submit sends its number", async () => {
      const app = await start();
      await ready(app);
      expect(app.shows("id:choice-next")).toBe(false);
      await app.press("id:choice-option-1");
      await app.waitFor("id:choice-submit");
      await app.press("id:choice-submit");
      await app.waitFor("id:request-sealed", { timeout: 10_000 });
      const frame = framesOf(app.host.posts(), via).at(-1) as Record<string, any>;
      expect((frame.prompt_answer ?? frame.choice_answer).answers).toEqual([{ selected: [1], other: "" }]);
    }, 25_000);

    test("a single multi-select still has its own Review, and Other counts there", async () => {
      const app = await start(true);
      await ready(app);
      await app.press("id:choice-other-open");
      await app.type("id:choice-other", TYPED);
      await app.press("id:choice-option-0");
      await app.waitUntil(() => app.enabled("id:choice-next"));
      await app.press("id:choice-next");
      await app.waitFor("id:choice-submit");
      await app.press("id:choice-submit");
      await app.waitFor("id:request-sealed", { timeout: 10_000 });
      const frame = framesOf(app.host.posts(), via).at(-1) as Record<string, any>;
      expect((frame.prompt_answer ?? frame.choice_answer).answers).toEqual([{ selected: [0], other: TYPED }]);
    }, 25_000);
  });
}
