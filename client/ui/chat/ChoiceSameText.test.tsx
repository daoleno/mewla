import { describe, expect, open, test } from "nsh/test";
import { framesOf, paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";
const brain = { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: "2026-11-11T07:00:00.000Z" } };
const session = (id: string, patch: Record<string, unknown> = {}) => ({ id, name: id, status: "blocked", cwd: "/home/me/mewla", command: "claude", provider: "claude", updated_at: Date.now(), ...patch });
// The same words, the same prompt id: what two Sessions that ask one question show (12-15). Two requests, never one by their words.
const asking = (askedAt: string) => ({ id: "p-1", kind: "choice", provider: "claude", title: "Waiting for your choice", call_id: `c-${askedAt}`, asked_at: askedAt, questions: [{ header: "Retry", question: "When should it run again?", allows_other: true, options: [{ number: 1, label: "Now" }, { number: 2, label: "Tomorrow" }] }] });

describe("two requests with the same words", () => {
  test("each is its own card, each answer goes to the Session that asked, and one does not seal the other", async () => {
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain,
      worker_sessions: [session("one", { delegated: true, prompt: asking("2026-12-15T04:11:59.404Z") }), session("two", { delegated: true, prompt: asking("2026-12-15T04:12:03.001Z") })],
      replies: { answer_prompt: { type: "prompt_answered" } } }) });
    await app.waitFor("id:request-card", { timeout: 10_000 });
    await app.wait(500);
    expect(app.shows("label:Work, 2 need you")).toBe(true);
    expect(app.count("id:request-stacked")).toBe(1);
    await app.press("id:choice-option-0");
    await app.waitFor("id:choice-submit");
    await app.press("id:choice-submit");
    await app.waitFor("id:request-sealed", { timeout: 10_000 });
    const first = framesOf(app.host.posts(), "answer_prompt");
    expect(first).toHaveLength(1);
    // The one that asked first is answered; the other still waits, as one request.
    expect(app.shows("label:Work, 1 needs you")).toBe(true);
    expect(app.shows("id:request-card")).toBe(true);
    await app.press("id:choice-option-1");
    await app.waitFor("id:choice-submit");
    await app.press("id:choice-submit");
    await app.waitUntil(() => framesOf(app.host.posts(), "answer_prompt").length === 2, { timeout: 10_000 });
    const posts = framesOf(app.host.posts(), "answer_prompt") as Record<string, any>[];
    expect(posts.map((p) => p.worker_id).sort()).toEqual(["one", "two"]);
    expect(posts.find((p) => p.worker_id === "one")!.prompt_answer.answers).toEqual([{ selected: [0], other: "" }]);
    expect(posts.find((p) => p.worker_id === "two")!.prompt_answer.answers).toEqual([{ selected: [1], other: "" }]);
    await app.waitUntil(() => !app.shows("id:request-card"), { timeout: 5_000 });
    expect(app.shows("id:work-badge")).toBe(false);
  }, 40_000);
});
