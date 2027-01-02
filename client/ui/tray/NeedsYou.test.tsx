import { describe, expect, test } from "nsh/test";
import { pairedTwo } from "../testing/fixtures";
import { LINKS_ASK } from "../fixture/answerScene";
import { type State, start, needs, row, words, NEMO, COPY, LINKS, TRIAL, PORT, PLAN, PUSH, LOGIN, count, sent, brainOf } from "./testing/needs";

// Needs you, answered in its own rows (owner 12-24: a tap on Answer went to the chat and landed somewhere else).
describe("a question is answered in its Needs you row", () => {
  test("short choices answer in the list through the same ask and Work requests", async () => {
    const app = await start();
    await needs(app);
    await app.press("id:tray-quick >> text:Post it");
    await app.waitUntil(() => sent(app, "brain_ask_action").length === 1);
    expect(sent(app, "brain_ask_action")[0]).toMatchObject({ id: "a2", action: "answer", text: "Post it" });
    await app.press("id:tray-quick >> text:7 days");
    await app.waitUntil(() => sent(app, "brain_work_action").length === 1);
    expect(sent(app, "brain_work_action")[0]).toMatchObject({ id: "w-trial", action: "reply", text: "7 days" });
    expect(app.shows("id:tray-open-request")).toBe(false);
    expect(app.shows("id:tray-approve")).toBe(true);
  }, 30_000);

  test("three in a row, without leaving the sheet: each says its answer, leaves, and the count goes down", async () => {
    const app = await start();
    await needs(app);
    expect(count(app)).toBe("8");
    // The long to-do: every line and link of it, Done, and a field for one's own words.
    await app.press(LINKS);
    await app.waitFor("id:tray-open-request");
    const question = words(app, "id:tray-open-request");
    for (const line of LINKS_ASK.split("\n")) expect(question).toContain(line.replace(/^· /, "·\u00a0"));
    expect(app.shows("id:ask-other-open")).toBe(true);
    await app.press("id:ask-done");
    await app.waitFor("id:tray-answered");
    expect(words(app, "id:tray-answered")).toContain("Done");
    expect(count(app)).toBe("7");
    await app.waitUntil(() => !app.shows("id:tray-answered"));
    // The next: Brain's pick first, marked.
    await app.press(NEMO);
    await app.waitFor("id:ask-choice-0");
    expect(words(app, "id:tray-open-request >> id:ask-choice-0")).toBe("Post itBrain\'s pick");
    await app.press("id:tray-open-request >> id:ask-choice-0");
    await app.waitUntil(() => count(app) === "6");
    // The one after, before the last has left.
    await app.press(COPY);
    await app.press("id:tray-open-request >> id:ask-other-open");
    await app.type("id:tray-open-request >> id:ask-other", "Keep both until Friday");
    await app.press("id:tray-open-request >> id:ask-other-send");
    await app.waitUntil(() => count(app) === "5");
    expect(sent(app, "brain_ask_action").map(({ id, action, text }) => ({ id, action, text }))).toEqual([
      { id: "a1", action: "answer", text: "Done" }, { id: "a2", action: "answer", text: "Post it" }, { id: "a3", action: "answer", text: "Keep both until Friday" },
    ]);
    expect(app.shows("id:tray")).toBe(true);
    await app.waitUntil(() => !app.shows("id:tray-answered"));
    // The card in Chat says the same.
    await app.back();
    await app.waitUntil(() => !app.shows("id:tray"));
    expect(words(app, "id:brain-chat")).toContain("Keep both until Friday");
    expect(app.shows("id:ask-card")).toBe(false);
  }, 40_000);

  test("one open at a time; the row's chevron closes it", async () => {
    const app = await start();
    await needs(app);
    await app.press(NEMO);
    await app.waitFor("id:tray-open-request");
    await app.press(TRIAL);
    await app.waitUntil(() => words(app, "id:tray-open-request").includes("14 days"));
    expect(app.count("id:tray-open-request")).toBe(1);
    await app.press("id:tray-close-request");
    await app.waitUntil(() => app.count("id:tray-open-request") === 0);
    expect(count(app)).toBe("8");
  }, 30_000);

  test("a failed send stays open and says why, the words kept, also over closing the row", async () => {
    const app = await start((state) => { brainOf(state).asks[1]!.refuse = "Brain did not get your answer. Try again."; });
    await needs(app);
    await app.press(NEMO);
    await app.press("id:tray-open-request >> id:ask-other-open");
    await app.type("id:tray-open-request >> id:ask-other", "After lunch");
    await app.press("id:tray-open-request >> id:ask-other-send");
    await app.waitUntil(() => words(app, "id:tray-open-request").includes("Brain did not get your answer. Try again."));
    expect(app.value("id:tray-open-request >> id:ask-other")).toBe("After lunch");
    expect(app.enabled("id:tray-open-request >> id:ask-other-send")).toBe(true);
    expect(count(app)).toBe("8");
    await app.press("id:tray-close-request");
    await app.waitUntil(() => app.count("id:tray-open-request") === 0);
    await app.press(NEMO);
    await app.waitFor("id:tray-open-request >> id:ask-other");
    expect(app.value("id:tray-open-request >> id:ask-other")).toBe("After lunch");
  }, 30_000);

  test("the computer's list drops the question before its reply is read: still this answer, and nothing goes to the message box", async () => {
    const app = await start((state) => { brainOf(state).asks[1]!.told_first = true; });
    await needs(app);
    await app.press(NEMO);
    await app.press("id:tray-open-request >> id:ask-other-open");
    await app.type("id:tray-open-request >> id:ask-other", "After lunch");
    await app.press("id:tray-open-request >> id:ask-other-send");
    await app.waitFor("id:tray-answered");
    expect(words(app, "id:tray-answered")).toContain("After lunch");
    expect(count(app)).toBe("7");
    expect(app.texts().some((text) => text.startsWith("The question closed"))).toBe(false);
    expect(app.value("id:composer")).toBe("");
  }, 30_000);

  test("settled elsewhere while it is open: the row says how, and what was typed waits in Brain's message box", async () => {
    let state!: State;
    const app = await start((made) => (state = made));
    await needs(app);
    await app.press(NEMO);
    await app.press("id:tray-open-request >> id:ask-other-open");
    await app.type("id:tray-open-request >> id:ask-other", "After lunch");
    const brain = brainOf(state);
    await app.host.send("app.daemonPush", { type: "brain_snapshot", brain: { ...brain, asks: brain.asks.map((ask) => (ask.id === "a2" ? { ...ask, state: "settled", answer: "Not today" } : ask)) } });
    await app.waitFor("id:tray-answered");
    expect(words(app, "id:tray-answered")).toContain("Not today");
    expect(count(app)).toBe("7");
    await app.waitUntil(() => !app.shows("id:tray-answered"));
    expect(app.texts()).toContain("The question closed. Your answer is in the message box.");
    expect(app.value("id:composer")).toBe("After lunch");
    expect(sent(app, "brain_ask_action")).toHaveLength(0);
  }, 30_000);

  test("a Work's question goes to Brain as its answer; its name opens the Work", async () => {
    const app = await start();
    await needs(app);
    await app.press(TRIAL);
    await app.waitFor("id:tray-open-request");
    expect(words(app, "id:tray-open-request >> id:ask-choice-0")).toBe("14 daysBrain\'s pick");
    await app.press("id:tray-open-request >> id:ask-choice-0");
    await app.waitFor("id:tray-answered");
    expect(words(app, "id:tray-answered")).toContain("14 days");
    expect(sent(app, "brain_work_action")[0]).toMatchObject({ id: "w-trial", action: "reply", text: "14 days" });
  }, 30_000);

  test("a Worker's question, its plan and its sign-in open their card in the row; a plain yes or no is one tap", async () => {
    const app = await start((state) => { brainOf(state).asks = []; });
    await needs(app);
    await app.press(PUSH);
    await app.waitFor("id:tray-open-request >> id:request-show-command");
    expect(words(app, "id:tray-open-request")).toContain("Deny");
    await app.press(PLAN);
    await app.waitFor("id:tray-open-request >> id:request-plan");
    // All of the plan, then its answers.
    expect(words(app, "id:request-plan")).toContain("Shorten the first run to two steps");
    await app.press("id:tray-open-request >> id:prompt-option-2");
    await app.waitFor("id:tray-answered");
    expect(words(app, "id:tray-answered")).toContain("Yes, and approve each edit");
    await app.press(LOGIN);
    await app.waitFor("id:tray-open-request >> id:signin-open");
    expect(app.shows("id:tray-open-request >> id:signin-input")).toBe(true);
    await app.press(PORT);
    await app.press("id:tray-open-request >> id:choice-option-0");
    await app.press("id:tray-open-request >> id:choice-submit");
    await app.waitUntil(() => words(app, "id:tray-answered").includes("7700"));
    expect(sent(app, "answer_prompt").map((frame) => frame.worker_id)).toEqual(["s-plan", "s-port"]);
    expect(app.shows("id:tray")).toBe(true);
  }, 40_000);

  test("the keyboard over the field: the list ends where it begins, the field over it, on a small phone too", async () => {
    const app = await start(() => {}, { width: 360, height: 640 });
    await needs(app);
    await app.press(LINKS);
    await app.waitFor("id:tray-open-request");
    await app.press("id:tray-open-request >> id:ask-other-open");
    await app.setKeyboardHeight(280);
    await app.wait(400);
    const field = app.layout("id:tray-open-request >> id:ask-other")!;
    expect(field.clipped).toBe(false);
    expect(field.y + field.height).toBeLessThanOrEqual(640 - 280);
    // Answered, the tall question closes: its answer, then the question after it, are what the list shows.
    // (Android kept the list where it was, past both; the headless list moves by itself, so only the phone showed that.)
    const shown = (selector: string) => {
      const at = app.layout(selector);
      return Boolean(at && !at.clipped && at.y >= 0 && at.y + at.height <= 640);
    };
    await app.type("id:tray-open-request >> id:ask-other", "Nora first");
    await app.press("id:tray-open-request >> id:ask-other-send");
    await app.setKeyboardHeight(0);
    await app.waitUntil(() => shown("id:tray-answered"));
    await app.waitUntil(() => !app.shows("id:tray-answered"));
    await app.waitUntil(() => shown(NEMO));
  }, 30_000);

  test("another computer's questions are its own: nothing stays open over the switch", async () => {
    const app = await start(() => {}, undefined, pairedTwo);
    await needs(app);
    await app.press(NEMO);
    await app.waitFor("id:tray-open-request");
    await app.host.send("links.open", { url: "mewla://sessions?serverId=s2" });
    await app.waitUntil(() => !app.shows("id:tray-open-request"));
    await app.waitFor("id:tray-needs");
    await app.wait(500);
    expect(app.shows("id:tray-open-request")).toBe(false);
    expect(app.shows("id:tray-answered")).toBe(false);
  }, 30_000);
});
