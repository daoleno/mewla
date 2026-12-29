import { describe, expect, open, test } from "nsh/test";
import { framesOf, paired, phoneHost } from "../../testing/fixtures";

// Brain's answer offers a kind of phone data that is off (daemon/phonedata/offer.go): its button opens that kind on this phone, and nothing is connected by it.
const APP = "../../FakeDaemonApp.tsx";
const at = (s: number) => new Date(Date.now() - 600_000 + s * 1000).toISOString();
const QUESTION = "Connect SMS so I can find yesterday's code?";
const reply = { id: "m1", seq: 1, timestamp: at(1), kind: "assistant_message", role: "assistant", body: `It came by text message.\n\n\`\`\`mewla-ask connect=sms\n${QUESTION}\n\`\`\`` };
const catalog = [{ id: "phone", name: "Phone", available: true, setup_url: "", description: "Data on your phone" }];
const state = (sms: string) => ({ computer: "a", kinds: [
  { kind: "sms", state: sms, allowed: sms === "connected" ? ["messages"] : [], background: true },
  { kind: "contacts", state: "off", allowed: [], background: true },
  { kind: "call_log", state: "off", allowed: [], background: true },
] });

/** `then`: what SMS is after Android's question. */
async function offered(then: string, opts: { connect?: string; platform?: "android" | "ios"; play?: boolean } = {}) {
  const calls: unknown[] = [];
  let sms = "off";
  const ask = { id: "a1", question: QUESTION, todo: true, connect: opts.connect ?? "sms", places: [{ message_id: "m1", block: 0 }], asked_at: at(1), state: "open" };
  const brain = { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: at(0) }, current_work: [], asks: [ask] };
  const android = (opts.platform ?? "android") === "android" && !opts.play;
  const app = await open(APP, {
    platform: opts.platform ?? "android", width: 390, height: 844, storage: paired,
    host: phoneHost({ brain, conversations: { "brain-host": [reply] }, suggestions: { "brain-host": "SMS is connected." }, connections: { catalog, accounts: [] } }, android ? {
      "phoneData.status": () => state(sms),
      "phoneData.follow": () => null,
      "phoneData.look": () => ({ sources: [], apps: [] }),
      "phoneData.connect": (body: unknown) => { calls.push(body); sms = then; return state(sms); },
    } : {}),
  });
  await app.waitFor("id:composer", { timeout: 10_000 });
  const asked = () => framesOf(app.host.posts(), "brain_ask_action").map(({ id, action }) => ({ id, action }));
  return { app, calls, asked };
}

describe("a kind of phone data Brain offers", () => {
  test("its button opens the kind on the phone, and the person connects it there", async () => {
    const { app, calls, asked } = await offered("connected");
    await app.waitFor("id:ask-connect");
    expect(app.texts()).toContain("Connect SMS");
    // Done would be no truth here, and there is nothing to answer in words.
    expect(app.shows("id:ask-done")).toBe(false);
    expect(app.shows("id:ask-other-open")).toBe(false);
    await app.press("id:ask-connect");
    await app.waitFor("id:phone-wanted-sheet", { timeout: 5_000 });
    expect(app.texts()).toContain(QUESTION);
    expect(calls).toEqual([]);
    await app.press("id:phone-wanted-connect");
    await app.waitUntil(() => !app.shows("id:phone-wanted-connect"));
    expect(calls).toEqual([{ kind: "sms" }]);
    // The computer answers Brain once the phone itself says so; the app says nothing.
    expect(asked()).toEqual([]);
  });

  test("a no to Android's question is kept: the offer goes", async () => {
    const { app, asked } = await offered("off");
    await app.press("id:ask-connect");
    await app.waitFor("id:phone-wanted-connect", { timeout: 5_000 });
    await app.press("id:phone-wanted-connect");
    await app.waitUntil(() => asked().length === 1);
    expect(asked()).toEqual([{ id: "a1", action: "dismiss" }]);
  });

  test("the message box never suggests that it is connected, with the offer open or after the no", async () => {
    const { app, asked } = await offered("off");
    await app.wait(500);
    const suggests = () => app.shows("id:composer-suggestion") || app.shows("text:/^SMS is connected\\.$/");
    expect(suggests()).toBe(false);
    await app.press("id:ask-dismiss");
    await app.waitUntil(() => asked().length === 1);
    await app.waitUntil(() => !app.shows("id:ask-connect"));
    await app.wait(500);
    expect(suggests()).toBe(false);
  });

  test("a link from anywhere opens the kind and connects nothing; one that names no kind opens nothing", async () => {
    const { app, calls } = await offered("connected");
    await app.waitFor("id:ask-connect");
    await app.host.send("links.open", { url: "mewla://phone-data/passwords" });
    await app.wait(300);
    expect(app.shows("id:phone-wanted-sheet")).toBe(false);
    // Also a kind that is behind More.
    await app.host.send("links.open", { url: "mewla://phone-data/call_log" });
    await app.waitFor("id:phone-wanted-sheet", { timeout: 5_000 });
    // It is not what Brain asked for: its question is not put beside another kind.
    expect(app.texts()).not.toContain(QUESTION);
    await app.wait(300);
    expect(calls).toEqual([]);
  });

  // Offered for another phone, or by a computer from before it knew what this one has.
  test("on a phone whose build does not have the kind there is no button to an empty page, and a link opens nothing", async () => {
    const play = await offered("off", { play: true });
    await play.app.waitFor("text:Not on this phone");
    expect(play.app.shows("id:ask-connect")).toBe(false);
    const { app } = play;
    await app.host.send("links.open", { url: "mewla://phone-data/sms" });
    await play.app.wait(300);
    expect(play.app.shows("id:composer")).toBe(true);
    // A build with some kinds, and not this one (it has SMS, contacts and the call log).
    const some = await offered("off", { connect: "health" });
    await some.app.waitFor("text:Not on this phone");
    expect(some.app.shows("id:ask-connect")).toBe(false);
  });

  test("on another device it says where, and a kind this app does not know is a plain ask", async () => {
    const iphone = await offered("off", { platform: "ios" });
    await iphone.app.waitFor("text:Open Mewla on your Android phone to connect SMS");
    expect(iphone.app.shows("id:ask-connect")).toBe(false);
    expect(iphone.app.shows("id:ask-done")).toBe(false);
    const newer = await offered("off", { connect: "dreams" });
    await newer.app.waitFor("id:ask-done");
  });
});
