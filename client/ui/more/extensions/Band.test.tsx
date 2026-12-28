import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, framesOf, paired, phoneHost } from "../../testing/fixtures";

// Xiaomi Band, the extension the phone holds (client/band/README.md): listed where Labs is on, added, switched, removed.
const APP = "../../FakeDaemonApp.tsx";
const catalog = [{ id: "notion", name: "Notion", available: true, setup_url: "", description: "Pages" }];
const computer = { brain: { chat_thread_id: "t-now" }, replies: { connections: { type: "connections_result", connections: { catalog, accounts: [] } } } };
const labs = { ...paired, "mewla:v1:early_updates": "on" };
const NEW = { there: true, added: false, on: false, problem: "", sentAt: 0 };

function phone(start: Partial<typeof NEW> = {}, set: () => string | Promise<string> = () => "") {
  const calls: string[] = [];
  let state = { ...NEW, ...start };
  const host = phoneHost(computer, {
    "live.bandState": () => (calls.push("state"), { ...state }),
    "live.bandSet": async ({ on }: { on: boolean }) => {
      calls.push(on ? "on" : "off");
      state.added = true;
      const problem = on ? await set() : "";
      state = { ...state, on: on && !problem, problem, sentAt: on && !problem ? Date.now() : 0 };
      return problem;
    },
    "live.bandRemove": () => (calls.push("remove"), (state = { ...NEW }), null),
    "live.countsRead": () => state.on,
  });
  host.params = { ...host.params, earlyFeed: "https://example.test/ota-early.json" } as typeof host.params;
  return { calls, host, state: () => state };
}

const acts = (calls: string[]) => calls.filter((c) => c !== "state");
type App = Awaited<ReturnType<typeof open>>;
async function extensions(app: App) {
  await app.waitFor("id:composer", { timeout: 10_000 });
  await app.host.send("links.open", { url: "mewla://plugins" });
  await app.waitFor("id:service-notion", { timeout: 10_000 });
}

describe("Xiaomi Band in Extensions", () => {
  test("added, switched, removed: the computer keeps the counts fresh only while it is on, and removal leaves nothing", async () => {
    const { calls, host, state } = phone();
    const app = await open(APP, { platform: "android", storage: labs, host, network: expoTokenService });
    const refresh = () => framesOf(app.host.posts(), "register_push").at(-1)?.live_refresh === true;
    await extensions(app);
    await app.waitFor("id:extension-band-add");
    expect(acts(calls)).toEqual([]);

    await app.press("id:extension-band-add");
    await app.waitFor("text:Sent just now");
    await app.waitUntil(refresh);
    await app.press("id:band-switch");
    await app.waitFor("text:Off");
    await app.waitUntil(() => !refresh());
    await app.press("id:band-switch");
    await app.waitFor("text:Sent just now");
    await app.waitUntil(refresh);

    app.onDialog((dialog) => {
      expect(dialog.title).toBe("Remove Xiaomi Band?");
      return "Remove";
    });
    await app.press("id:band-remove");
    await app.waitFor("id:extension-band-add");
    await app.waitUntil(() => !refresh());
    expect(acts(calls)).toEqual(["on", "off", "on", "remove"]);
    expect(state()).toEqual(NEW);
  }, 40_000);

  test("what stands in the way is one short line; it stays in the list, and can be tried again", async () => {
    let problem = "permission";
    const { host } = phone({}, () => problem);
    const app = await open(APP, { platform: "android", storage: labs, host });
    await extensions(app);
    await app.press("id:extension-band-add");
    await app.waitFor("text:Not allowed on this phone");
    problem = "";
    await app.press("id:band-switch");
    await app.waitFor("text:Sent just now");
  }, 30_000);

  test("without Labs nobody finds it, but one added before stays", async () => {
    const plain = phone();
    const app = await open(APP, { platform: "android", storage: paired, host: plain.host });
    await extensions(app);
    await app.waitUntil(() => plain.calls.includes("state"));
    await app.wait(300);
    expect(app.shows("id:extension-band")).toBe(false);

    const kept = await open(APP, { platform: "android", storage: paired, host: phone({ added: true, on: true, problem: "away" }).host });
    await extensions(kept);
    await kept.waitFor("id:extension-band");
    await kept.waitFor("text:Band not connected");
  }, 30_000);

  test("a phone without the band's app, an iPhone and an older Android app do not have it", async () => {
    const without = await open(APP, { platform: "android", storage: labs, host: phone({ there: false }).host });
    await extensions(without);
    await without.wait(300);
    expect(without.shows("id:extension-band")).toBe(false);

    const iphone = phone({ added: true, on: true });
    const ios = await open(APP, { platform: "ios", storage: labs, host: iphone.host });
    await extensions(ios);
    await ios.wait(300);
    expect(ios.shows("id:extension-band")).toBe(false);
    expect(iphone.calls).toEqual([]);

    const older = await open(APP, { platform: "android", storage: labs, host: phoneHost(computer) });
    await extensions(older);
    await older.wait(300);
    expect(older.shows("id:extension-band")).toBe(false);
  }, 40_000);
});
