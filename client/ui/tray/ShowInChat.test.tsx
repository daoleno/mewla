import { describe, expect, test } from "nsh/test";
import { COPY_ASK, NEMO_ASK } from "../fixture/answerScene";
import { type App, start, needs, row, words, NEMO, count } from "./testing/needs";

// From a question to where it was asked, and from a notification to the question (owner 12-24).
describe("Show in chat", () => {
  const inView = (app: App, height = 844) => {
    const card = app.layout("id:ask-marked");
    expect(card).not.toBeNull();
    expect(card!.clipped).toBe(false);
    expect(card!.y).toBeGreaterThanOrEqual(0);
    expect(card!.y + card!.height).toBeLessThanOrEqual(height);
  };

  test("lands on the card, marked, at the end of a long reply hours back", async () => {
    const app = await start();
    await needs(app);
    await app.press(NEMO);
    await app.press("id:ask-show");
    await app.waitFor("id:ask-marked");
    await app.waitUntil(() => !app.shows("id:tray"));
    await app.wait(400);
    inView(app);
    expect(words(app, "id:brain-chat")).toContain(NEMO_ASK);
  }, 30_000);

  test("asked further back than the thread holds, in the thread as it was then", async () => {
    const app = await start((state) => {
      const events = state.conversations!["brain-host"] as Record<string, unknown>[];
      state.history = { "t-now": events };
      state.conversations = { ...state.conversations, "brain-host": events.slice(-3) };
    });
    await needs(app);
    await app.press(NEMO);
    await app.press("id:ask-show");
    await app.waitFor("id:ask-marked");
    await app.wait(400);
    expect(app.shows("id:find-view")).toBe(true);
    inView(app);
  }, 30_000);

  test("the mark goes when the person moves on", async () => {
    const app = await start();
    await needs(app);
    await app.press(NEMO);
    await app.press("id:ask-show");
    await app.waitFor("id:ask-marked");
    await app.drag("id:brain-chat", { x: 0, y: -120 });
    await app.waitUntil(() => !app.shows("id:ask-marked"));
  }, 30_000);
});

describe("a notification's question", () => {
  test("opens in its row, ready to answer: Brain's ask, a Worker that needs input", async () => {
    const app = await start();
    await app.host.send("links.open", { url: "mewla://sessions?ask=ask%3Aa3&serverId=s1" });
    await app.waitFor("id:tray-open-request >> id:ask-choice-0");
    expect(words(app, "id:tray-open-request")).toContain(COPY_ASK);
    await app.host.send("push.opened", { data: { worker_id: "s-push", request: "session:s-push", screen: "terminal", server_id: "s1" } });
    await app.waitFor("id:tray-open-request >> id:request-show-command");
    expect(app.count("id:tray-open-request")).toBe(1);
  }, 30_000);

  test("answered meanwhile, a Worker's leads to its Session, Brain's to the list", async () => {
    const app = await start((state) => { state.worker_sessions = state.worker_sessions!.map((s) => (s.id === "s-push" ? { ...s, status: "running", approvals: undefined, needs_attention: false } : s)); });
    await app.host.send("links.open", { url: "mewla://sessions?ask=ask%3Agone&serverId=s1" });
    await app.waitFor("id:tray-needs");
    await app.wait(3500);
    expect(app.shows("id:tray-open-request")).toBe(false);
    await app.host.send("links.open", { url: "mewla://sessions?ask=session%3As-push&serverId=s1" });
    await app.waitUntil(() => app.shows("id:session-mode") || app.shows("id:session-chat") || !app.shows("id:tray-needs"), { timeout: 8000 });
  }, 40_000);
});
