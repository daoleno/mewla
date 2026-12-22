import { describe, expect, open, test } from "nsh/test";
import { framesOf, paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";
const session = { id: "w1", name: "notes", status: "done", cwd: "/home/me/mewla", command: "claude", provider: "claude", updated_at: Date.now() };
const transcript = [
  { id: "u1", seq: 1, kind: "user_message", timestamp: "2026-01-02T03:04:00.000Z", body: "Add a readme" },
  { id: "a1", seq: 2, kind: "assistant_message", timestamp: "2026-01-02T03:04:05.000Z", body: "Added." },
];
const brain = { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", status: "done", cwd: "/home/me", command: "claude", provider: "claude", updated_at: Date.now() } };
const daemon = { brain, worker_sessions: [session], conversations: { "brain-host": [], w1: transcript }, suggestions: { w1: "now add a license" } };

/** A desktop browser opened on the Session's URL. */
function desk() {
  const secure = new Map<string, string>();
  return {
    platform: "web" as const,
    width: 1280,
    height: 800,
    storage: paired,
    host: {
      params: { daemon },
      handlers: {
        "secure.get": ({ key }: { key: string }) => secure.get(key) ?? null,
        "secure.set": ({ key, value }: { key: string; value: string }) => void secure.set(key, value),
        "secure.remove": ({ key }: { key: string }) => void secure.delete(key),
        "app.origin": "http://127.0.0.1:1",
        "links.initial": null,
        "app.testFrame": null,
        "web.initialPath": { path: "/sessions/w1", state: null },
        "web.setLocation": null,
      },
    },
  };
}

type App = Awaited<ReturnType<typeof open>>;
const sent = (app: App) => framesOf(app.host.posts(), "send_input");
/** The empty field's placeholder is the suggestion. */
const offers = (app: App) => app.shows("text:/^now add a license$/");

async function phone() {
  const app = await open(APP, { platform: "android", storage: paired, host: phoneHost(daemon) });
  await app.host.send("links.open", { url: "mewla://sessions/w1" });
  await app.waitFor("text:Added.", { timeout: 10_000 });
  await app.waitFor("id:composer-suggestion", { timeout: 10_000 });
  return app;
}

describe("the suggested next prompt", () => {
  test("on a phone a tap fills the box and sends nothing", async () => {
    const app = await phone();
    expect(offers(app)).toBe(true);
    expect(app.value("id:composer")).toBe("");
    expect(app.enabled("id:send")).toBe(false);
    await app.press("id:composer-suggestion");
    expect(app.value("id:composer")).toBe("now add a license");
    expect(app.enabled("id:send")).toBe(true);
    expect(app.shows("id:composer-suggestion")).toBe(false);
    expect(sent(app)).toHaveLength(0);
  }, 20_000);

  test("typing hides it, and an emptied box offers it again", async () => {
    const app = await phone();
    await app.type("id:composer", "n");
    expect(app.shows("id:composer-suggestion")).toBe(false);
    await app.clear("id:composer");
    await app.waitFor("id:composer-suggestion");
    expect(offers(app)).toBe(true);
  }, 20_000);

  test("a long press puts it aside for the field's own menu; the next one is offered", async () => {
    const app = await phone();
    await app.longPress("id:composer-suggestion");
    expect(app.shows("id:composer-suggestion")).toBe(false);
    expect(app.value("id:composer")).toBe("");
    // The same words after another turn are a new offer.
    await app.host.send("app.conversation", { worker: "w1", activity: { id: "t2", status: "running", started_at: "2026-01-02T03:05:00.000Z" } });
    await app.waitUntil(() => !offers(app));
    await app.host.send("app.conversation", { worker: "w1", activity: null });
    await app.waitFor("id:composer-suggestion");
    expect(sent(app)).toHaveLength(0);
  }, 20_000);

  test("on a desktop Tab fills the box", async () => {
    const app = await open(APP, desk());
    await app.waitFor("text:Added.", { timeout: 10_000 });
    await app.waitUntil(() => offers(app));
    expect(app.shows("id:composer-suggestion")).toBe(false);
    // Focus the field and leave it empty: Tab is the field's key.
    await app.type("id:composer", "x");
    await app.clear("id:composer");
    await app.keyboard.press("tab");
    expect(app.value("id:composer")).toBe("now add a license");
    expect(sent(app)).toHaveLength(0);
  }, 20_000);

  test("Brain's chat offers it too", async () => {
    const state = { ...daemon, conversations: { "brain-host": transcript, w1: [] }, suggestions: { "brain-host": "now add a license" } };
    const app = await open(APP, { platform: "android", storage: paired, host: phoneHost(state) });
    await app.waitFor("id:composer-suggestion", { timeout: 10_000 });
    await app.press("id:composer-suggestion");
    expect(app.value("id:composer")).toBe("now add a license");
    expect(sent(app)).toHaveLength(0);
  }, 20_000);

  test("it is gone while a turn runs, from a send to its reply, and when Claude offers none", async () => {
    const app = await phone();
    await app.host.send("app.conversation", { worker: "w1", activity: { id: "t2", status: "running", started_at: "2026-01-02T03:05:00.000Z" } });
    await app.waitUntil(() => !app.shows("id:composer-suggestion"));
    expect(offers(app)).toBe(false);
    await app.host.send("app.conversation", { worker: "w1", activity: null });
    await app.waitFor("id:composer-suggestion");

    await app.host.send("app.conversation", { worker: "w1", upserts: [{ id: "u2", seq: 3, kind: "user_message", timestamp: "2026-01-02T03:06:00.000Z", body: "Thanks" }] });
    await app.waitUntil(() => !app.shows("id:composer-suggestion"));
    await app.host.send("app.conversation", { worker: "w1", upserts: [{ id: "a2", seq: 4, kind: "assistant_message", timestamp: "2026-01-02T03:06:05.000Z", body: "Welcome." }] });
    await app.waitFor("id:composer-suggestion");

    await app.host.send("app.suggest", { worker: "w1", suggestion: "" });
    await app.waitUntil(() => !app.shows("id:composer-suggestion"));
  }, 20_000);
});
