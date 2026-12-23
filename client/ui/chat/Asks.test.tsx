import { describe, expect, open, test } from "nsh/test";
import { framesOf, paired, phoneHost } from "../testing/fixtures";

// What Brain asks in a reply is a card with its answers there and a row in Needs you (core/timeline/asks.ts).
const APP = "../FakeDaemonApp.tsx";
const at = (s: number) => new Date(Date.now() - 600_000 + s * 1000).toISOString();
const reply = (id: string, seq: number, body: string, extra: Record<string, unknown> = {}) => ({ id, seq, timestamp: at(seq), kind: "assistant_message", role: "assistant", body, ...extra });
const block = (text: string, info = "") => `\`\`\`mewla-ask${info}\n${text}\n\`\`\``;
const CLIP = block("Post the Little Nemo clip to X?\n+ Post it\n- Not yet", " work=w-1");
const SIGN_IN = block("Sign in to the test account on the desk computer");
const ask = (id: string, messageId: string, place: number, extra: Record<string, unknown> = {}) => ({
  id, question: "Post the Little Nemo clip to X?", choices: ["Post it", "Not yet"], recommended: "Post it", places: [{ message_id: messageId, block: place }], asked_at: at(1), state: "open", ...extra,
});
const todo = { question: "Sign in to the test account on the desk computer", todo: true, choices: undefined, recommended: undefined };

async function brainWith(events: Record<string, unknown>[], asks: Record<string, unknown>[], history?: Record<string, Record<string, unknown>[]>) {
  const brain = {
    chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: at(0) },
    current_work: [{ work_id: "w-1", revision: 1, title: "Little Nemo", status: "done", unread_result: false }], asks,
  };
  const app = await open(APP, { platform: "android", width: 390, height: 844, storage: paired, host: phoneHost({ brain, conversations: { "brain-host": events }, ...(history ? { history } : {}) }) });
  await app.waitFor("id:composer", { timeout: 10_000 });
  return app;
}
const sent = (app: Awaited<ReturnType<typeof brainWith>>) => framesOf(app.host.posts(), "brain_ask_action");

describe("what Brain asks in a reply", () => {
  test("is a card with its answers; a press is the answer, and the card closes into its line", async () => {
    const app = await brainWith([reply("m1", 1, `The clip is ready.\n\n${CLIP}`)], [ask("a1", "m1", 0, { work_id: "w-1" })]);
    await app.waitFor("id:ask-card");
    for (const words of ["Little Nemo", "Post the Little Nemo clip to X?", "Post it", "Not yet", "Brain's pick"]) expect(app.texts()).toContain(words);
    expect(app.texts().some((text) => text.includes("mewla-ask"))).toBe(false);
    await app.press("id:ask-choice-0");
    await app.waitFor("id:ask-line");
    expect(sent(app)).toHaveLength(1);
    expect(sent(app)[0]).toMatchObject({ id: "a1", action: "answer", text: "Post it" });
    expect(app.shows("id:ask-card")).toBe(false);
    expect(app.texts()).toContain("Post it");
    expect(app.texts()).not.toContain("Not yet");
  });

  test("something to do has Done; an ask the person does not need is dismissed; own words are an answer too", async () => {
    const app = await brainWith([reply("m1", 1, SIGN_IN), reply("m2", 2, CLIP), reply("m3", 3, CLIP)], [ask("a1", "m1", 0, todo), ask("a2", "m2", 0), ask("a3", "m3", 0)]);
    await app.waitUntil(() => app.count("id:ask-card") === 3);
    await app.press("id:ask-done");
    await app.waitUntil(() => app.count("id:ask-card") === 2);
    await app.press("id:ask-dismiss >> nth=0");
    await app.waitUntil(() => app.count("id:ask-card") === 1);
    await app.press("id:ask-other-open");
    await app.type("id:ask-other", "Tomorrow at nine");
    await app.press("id:ask-other-send");
    await app.waitUntil(() => app.count("id:ask-card") === 0);
    expect(sent(app).map(({ id, action, text }) => ({ id, action, text }))).toEqual([
      { id: "a1", action: "answer", text: "Done" }, { id: "a2", action: "dismiss", text: undefined }, { id: "a3", action: "answer", text: "Tomorrow at nine" },
    ]);
    expect(app.texts()).toContain("Not needed");
  });

  test("settled by Brain it is a line where it was asked and where it was settled; asked again, only the newest place is a card", async () => {
    const app = await brainWith([
      reply("m1", 1, CLIP), reply("m2", 2, `${block("Post it", " a1 settled")}\n\nPosting it.`), reply("m3", 3, SIGN_IN), reply("m4", 4, block("Sign in to the test account on the desk computer", " a2")),
    ], [ask("a1", "m1", 0, { state: "settled", answer: "Post it", settles: [{ message_id: "m2", block: 0 }] }), ask("a2", "m4", 0, { ...todo, places: [{ message_id: "m3", block: 0 }, { message_id: "m4", block: 0 }] })]);
    await app.waitUntil(() => app.count("id:ask-card") === 1 && app.count("id:ask-line") === 3);
    expect(app.texts().filter((text) => text === "Post it")).toHaveLength(2);
  });

  test("answered with its button, Brain closing it again adds no second line, unless that is all it says", async () => {
    const closing = block("Post it", " a1 settled");
    const app = await brainWith([reply("m1", 1, CLIP), reply("m2", 2, `${closing}\n\nPosting it.`), reply("m3", 3, closing)],
      [ask("a1", "m1", 0, { state: "answered", answer: "Post it", settles: [{ message_id: "m2", block: 0 }, { message_id: "m3", block: 0 }] })]);
    await app.waitUntil(() => app.count("id:ask-line") === 2);
    expect(app.texts()).toContain("Posting it.");
  });

  test("a reply just written shows its card at once, and its answers wait until the computer keeps the ask", async () => {
    const app = await brainWith([reply("m1", 1, CLIP)], []);
    await app.waitFor("id:ask-card");
    expect(app.enabled("id:ask-choice-0")).toBe(false);
  });

  test("its row in Needs you goes to that message in the thread", async () => {
    const long = Array.from({ length: 30 }, (_, i) => reply(`l${i}`, 10 + i, "Another part merged.\n\n".repeat(6)));
    const app = await brainWith([reply("m1", 1, `The clip is ready.\n\n${CLIP}`), ...long], [ask("a1", "m1", 0)]);
    await app.waitUntil(() => app.texts().some((text) => text.includes("needs you")));
    await app.press("id:state-control");
    await app.waitFor("id:tray-needs");
    await app.press("id:tray-request");
    await app.waitUntil(() => app.shows("id:ask-card"));
  });

  test("asked further back than the thread holds, its row opens that message in Find's view, where it is answered too", async () => {
    const old = [reply("h0", 1, "Earlier."), reply("h1", 2, `The clip is ready.\n\n${CLIP}`), reply("h2", 3, "Later.")];
    const app = await brainWith([reply("m9", 9, "Another part merged.")], [ask("a1", "h1", 0, { thread_id: "t-now" })], { "t-now": old });
    await app.waitUntil(() => app.texts().some((text) => text.includes("needs you")));
    await app.press("id:state-control");
    await app.waitFor("id:tray-request");
    await app.press("id:tray-request");
    await app.waitFor("id:ask-card");
    expect(app.shows("id:find-view")).toBe(true);
    await app.press("id:ask-choice-0");
    await app.waitFor("id:ask-line");
    expect(sent(app)[0]).toMatchObject({ id: "a1", action: "answer", text: "Post it" });
  });

  test("a refusal says so, and the card stays", async () => {
    const app = await brainWith([reply("m1", 1, CLIP)], [ask("a1", "m1", 0, { refuse: "Brain did not get your answer. Try again." })]);
    await app.waitFor("id:ask-card");
    await app.press("id:ask-choice-1");
    await app.waitUntil(() => app.texts().includes("Brain did not get your answer. Try again."));
    expect(app.shows("id:ask-card")).toBe(true);
    expect(app.enabled("id:ask-choice-1")).toBe(true);
  });
});
