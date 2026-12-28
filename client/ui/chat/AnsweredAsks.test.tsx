import { describe, expect, open, test } from "nsh/test";
import { framesOf, paired, phoneHost } from "../testing/fixtures";

// A message that answers what Brain asked (owner 12-28: "现在看不出来啥是问题，啥是答案"): the bubble is the answer, the
// question is quoted over it as a reply quotes a piece, and everything done with the message is done with the answer.
const APP = "../FakeDaemonApp.tsx";
const at = (s: number) => new Date(Date.now() - 600_000 + s * 1000).toISOString();
const row = (id: string, seq: number, role: "user" | "assistant", body: string, extra: Record<string, unknown> = {}) => ({ id, seq, timestamp: at(seq), kind: `${role}_message`, role, body, ...extra });
const QUESTION = "Which copy of the **trip notes** should stay, and what should happen to the other one, seeing that both were edited while one device was offline?";
const PLAIN = QUESTION.replace(/\*\*/g, "");
const ANSWER = "Keep the newest";
const ASKING = `Two devices edited the notes.\n\n\`\`\`mewla-ask\n${QUESTION}\n+ ${ANSWER}\n- Both\n\`\`\``;
const answer = (id: string, seq: number, body: string, to: Record<string, unknown>) => row(id, seq, "user", body, { reply_to: { from: "brain", ...to } });
const ofAsk = answer("a1", 3, ANSWER, { message_id: "m1", words: QUESTION, ask_id: "a7" });
const ofWork = answer("a2", 4, "Friday morning", { message_id: "work-question:w-clip", words: "When should the clip go out?" });
const clip = { work_id: "w-clip", title: "Little Nemo clip" };
const KEPT = { id: "a7", question: QUESTION, choices: [ANSWER, "Both"], places: [{ message_id: "m1", block: 0 }], asked_at: at(2), state: "answered", answer: ANSWER };

async function brainWith(events: Record<string, unknown>[], size: { width?: number; height?: number; fontScale?: number; platform?: "android" | "ios" | "macos"; asks?: Record<string, unknown>[] } = {}) {
  const platform = size.platform ?? "android";
  const app = await open(APP, { platform, width: size.width ?? (platform === "macos" ? 1280 : 390), height: size.height ?? 844, fontScale: size.fontScale ?? 1, storage: paired, host: phoneHost({
    brain: { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: at(0) }, current_work: [{ work_id: "w-clip", revision: 1, title: "Little Nemo clip", status: "working", unread_result: false }], takes_emoji: true, asks: size.asks ?? [{ ...KEPT }] },
    admitsInput: {},
    conversations: { "brain-host": events },
  }) });
  await app.waitFor("id:bubble-quote", { timeout: 10_000 });
  return app;
}
type App = Awaited<ReturnType<typeof brainWith>>;
const sent = (app: App, type: string) => framesOf(app.host.posts(), type) as unknown as Record<string, any>[];
const thread = [row("m1", 2, "assistant", ASKING), ofAsk];
/** The answer's bubble, the last piece of the thread. */
const bubble = (app: App) => `id:holdable >> nth=${app.count("id:holdable") - 1}`;

describe("an answered question in Brain's chat", () => {
  test("the bubble is the answer, the question is quoted over it, and no framing shows", async () => {
    const app = await brainWith([...thread, { ...ofWork, ...clip }]);
    expect(app.count("id:bubble-quote")).toBe(2);
    expect(app.texts()).toContain(ANSWER);
    expect(app.texts()).toContain("Friday morning");
    // Plain words: no marks, no ids, no "Re:".
    expect(app.texts()).toContain(PLAIN);
    expect(app.texts().filter((text) => /Re:|\(ask |\(work |\*\*/.test(text))).toEqual([]);
    expect(app.count(`label:Answer to Brain: ${PLAIN}`)).toBe(1);
    // A Work's own question says whose it is, in the quote and not in a chip over the bubble.
    expect(app.count("label:Answer to Little Nemo clip: When should the clip go out?")).toBe(1);
    expect(app.texts().filter((text) => text === "Little Nemo clip")).toHaveLength(1);
  });

  test("a tap on the quote goes to where it was asked", async () => {
    const later = Array.from({ length: 14 }, (_, i) => row(`l${i}`, 10 + i, "assistant", `Later news ${i}.\n\nAnd a second paragraph of it, long enough to take a few lines of a phone.`));
    const app = await brainWith([...thread, ...later, answer("a3", 40, "Both after all", { message_id: "m1", words: QUESTION, ask_id: "a7" })]);
    await app.wait(500);
    await app.press("id:bubble-quote >> nth=" + (app.count("id:bubble-quote") - 1));
    await app.waitFor("id:piece-visited", { timeout: 5_000 });
    // The piece marked is the one that asks: the answered card, on screen.
    const [mark, card] = [(await app.layout("id:piece-visited"))!, (await app.layout("id:ask-line"))!];
    expect(card.y).toBeGreaterThanOrEqual(0);
    expect(card.y + card.height).toBeLessThanOrEqual(844);
    expect(card.y).toBeGreaterThanOrEqual(mark.y);
    expect(card.y + card.height).toBeLessThanOrEqual(mark.y + mark.height + 1);
  });

  test("copy, reply and emoji take the answer", async () => {
    const app = await brainWith(thread);
    await app.longPress(bubble(app));
    await app.press("id:hold-copy");
    await app.wait(300);
    expect(await app.clipboard()).toBe(ANSWER);
    await app.longPress(bubble(app));
    await app.press("id:hold-emoji-1");
    await app.waitUntil(() => sent(app, "brain_react").length === 1);
    expect(sent(app, "brain_react")[0]).toMatchObject({ text: ANSWER, reply_to: { message_id: "a1", from: "you", words: ANSWER } });
    await app.longPress(bubble(app));
    await app.press("id:hold-reply");
    await app.waitFor("id:composer-quote");
    await app.type("id:composer", "Thanks");
    await app.press("id:send");
    await app.waitUntil(() => sent(app, "send_input").length === 1);
    expect(sent(app, "send_input")[0]!.reply_to).toMatchObject({ message_id: "a1", from: "you", words: ANSWER });
  });

  test("an answer changed later quotes the same question", async () => {
    const app = await brainWith(thread);
    await app.press("id:user-message-text");
    await app.waitFor("id:edit-chip");
    expect(app.value("id:composer")).toBe(ANSWER);
    await app.clear("id:composer");
    await app.type("id:composer", "Keep both");
    await app.press("id:send");
    await app.waitUntil(() => sent(app, "send_input").length === 1);
    const [{ text, work_id, reply_to }] = sent(app, "send_input") as [Record<string, any>];
    expect({ text, work_id }).toEqual({ text: "Keep both", work_id: undefined });
    expect(reply_to).toEqual({ message_id: "m1", from: "brain", words: PLAIN, ask_id: "a7" });
    await app.waitUntil(() => app.count("id:bubble-quote") === 2);
  });

  test("the ask's card says the answer as it was changed", async () => {
    const app = await brainWith(thread);
    await app.press("id:user-message-text");
    await app.waitFor("id:edit-chip");
    await app.clear("id:composer");
    await app.type("id:composer", "Both");
    await app.press("id:send");
    // The card's line and the new message.
    await app.waitUntil(() => app.texts().filter((text) => text === "Both").length === 2);
  });

  test("a card answered here follows a change made after it", async () => {
    const app = await brainWith(thread, { asks: [{ ...KEPT, state: "open", answer: undefined }] });
    await app.press("id:ask-choice-0");
    await app.waitFor("id:ask-line");
    await app.press("id:user-message-text");
    await app.waitFor("id:edit-chip");
    await app.clear("id:composer");
    await app.type("id:composer", "Both");
    await app.press("id:send");
    await app.waitUntil(() => app.texts().filter((text) => text === "Both").length === 2);
  });

  test("a reply to a result card is a reply, whatever its row is called", async () => {
    const app = await brainWith([answer("a4", 4, "Thanks", { message_id: "work:r1", words: "The preview is up." })]);
    expect(app.count("label:In reply to Brain: The preview is up.")).toBe(1);
  });

  test("on a Mac a right click copies the answer alone", async () => {
    const app = await brainWith(thread, { platform: "macos" });
    await app.rightClick(bubble(app));
    await app.press("id:hold-copy");
    await app.wait(300);
    expect(await app.clipboard()).toBe(ANSWER);
  });

  test("a Work's answer changed later stays about that Work", async () => {
    const app = await brainWith([{ ...ofWork, ...clip }]);
    await app.press("id:user-message-text");
    await app.waitFor("id:edit-chip");
    expect(app.value("id:composer")).toBe("Friday morning");
    await app.clear("id:composer");
    await app.type("id:composer", "Saturday instead");
    await app.press("id:send");
    await app.waitUntil(() => sent(app, "send_input").length === 1);
    expect(sent(app, "send_input")[0]).toMatchObject({ text: "Saturday instead", work_id: "w-clip", reply_to: { message_id: "work-question:w-clip", words: "When should the clip go out?" } });
  });

  // The narrowest phone and the largest text, a long question over a long answer.
  for (const size of [{ width: 320, fontScale: 1 }, { width: 320, fontScale: 2 }, { width: 390, fontScale: 2, platform: "ios" as const }]) {
    test(`at ${size.width} points and text ${size.fontScale} the quote stays two lines inside the bubble`, async () => {
      const long = "Keep the newest, but copy the packing list at the bottom of the older one across first, then move the older one to the trash.";
      const app = await brainWith([row("m1", 2, "assistant", ASKING), answer("a1", 3, long, { message_id: "m1", words: QUESTION, ask_id: "a7" })], size);
      await app.wait(300);
      const frame = async (query: string) => (await app.layout(query))!;
      const [quote, message, words, said] = [await frame("id:bubble-quote"), await frame("id:user-message"), await frame(`text:${PLAIN} >> nth=1`), await frame("id:user-message-text")];
      for (const part of [quote, message, words, said]) {
        expect(part.x).toBeGreaterThanOrEqual(0);
        expect(part.x + part.width).toBeLessThanOrEqual(size.width);
      }
      // Quiet and small over the answer: two lines of caption type, however long the question is.
      expect(words.height).toBeLessThanOrEqual(2 * 20 * size.fontScale);
      expect(quote.y + quote.height).toBeLessThanOrEqual(said.y);
    });
  }
});
