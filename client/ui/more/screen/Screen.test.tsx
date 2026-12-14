import { describe, expect, open, test, type StubResponse } from "nsh/test";
import { KEYBOARD_SENTINEL } from "../../../core/screen/screenPageModel";
import { SCREEN_TOO_OLD } from "../../../core/screen/screen";
import { LIVE_DEADLINE_REASON } from "../../../core/screen/screenLiveDeadline";
import { VIEWER_NOT_GRANTED, VIEWER_NOT_READY, viewerWatchTiming } from "../../../core/screen/viewerWatch";
import { pressWhenEnabled } from "../../testing/fixtures";

const HARNESS = "./testing/ScreenHarness.tsx";
const SCREEN = "http://desk.test:9877/screen?video=webrtc";
const DISPLAY = "http://desk.test:9877/display";
const IPHONE = "http://desk.test:9877/iphone";
const VIEWER = "ws://desk.test:9877/screen/viewer";

function secureStore() {
  const secure = new Map<string, string>();
  return {
    "secure.get": ({ key }: { key: string }) => secure.get(key) ?? null,
    "secure.set": ({ key, value }: { key: string; value: string }) => void secure.set(key, value),
    "secure.remove": ({ key }: { key: string }) => void secure.delete(key),
  };
}

const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });

const base = { supported: true, platform: "darwin", name: "Studio", disabled: false, approved: true, ready: true, keep_awake: true, permissions: [], video: "webrtc" };
const codex = { worker: "w1", name: "Codex", since: "2026-11-11T08:00:00Z" };
const claude = { worker: "w2", name: "Claude", since: "2026-11-11T08:01:00Z" };

type Network = Record<string, StubResponse | ((request: { method: string; url: string; body?: string | null }) => StubResponse)>;

function options(network: Network, extra: { below?: unknown; worker?: string; rttMs?: number; platform?: "ios" | "android" | "web" | "macos"; width?: number; height?: number; phone?: Record<string, unknown>; viewerSilent?: boolean; socketOpenMs?: number } = {}) {
  return {
    platform: extra.platform,
    width: extra.width,
    height: extra.height,
    host: {
      params: { page: { name: "screen", worker: extra.worker }, below: extra.below, rttMs: extra.rttMs, viewerSilent: extra.viewerSilent, socketOpenMs: extra.socketOpenMs },
      handlers: {
        ...secureStore(),
        "app.daemon": () => ({ error: "not in this test" }),
        "app.socketOpened": null,
        "app.socketClosed": null,
        "app.socketSent": null,
        "phone.status": () => extra.phone ?? { supported: false, enabled: false },
      },
    },
    network,
  };
}

type App = Awaited<ReturnType<typeof open>>;
const opened = (app: App, url = VIEWER) => app.host.posts().filter((p) => p.name === "app.socketOpened" && (p.data as { url: string }).url.startsWith(url));
const closed = (app: App, url = VIEWER) => app.host.posts().filter((p) => p.name === "app.socketClosed" && (p.data as { url: string }).url.startsWith(url));
const posted = (app: App, url: string) => app.requests().filter((r) => r.method === "POST" && r.url === url).map((r) => JSON.parse(String(r.body)));

const FIT = (m: unknown) => (m as { type?: string }).type === "fit";
const sent = (app: App) => app.host.posts().filter((p) => p.name === "app.socketSent").map((p) => (p.data as { message: unknown }).message);

async function goLive(app: App) {
  await app.waitUntil(() => opened(app).length > 0);
  await app.host.send("app.viewer", { type: "connected", width: 1280, height: 800 });
  await app.waitFor("id:screen-indicator");
}

describe("Screen: setup", () => {
  test("a computer that has not allowed this phone asks, and Turn on Screen sends enable", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json({ ...base, approved: false, ready: false }), [`POST ${SCREEN}`]: json({ ...base, approved: false, ready: false }) }));
    await app.waitFor("id:screen-turn-on");
    expect(app.texts()).toContain("Turn on Screen");
    await app.press("id:screen-turn-on");
    await app.waitUntil(() => posted(app, SCREEN).length > 0);
    expect(posted(app, SCREEN)[0]).toEqual({ action: "enable" });
  });

  test("a screen turned off at the computer says how to turn it on", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json({ ...base, disabled: true, ready: false }) }));
    await app.waitFor("text:Screen is off");
    expect(app.texts()).toContain("Run mewla screen enable on Studio.");
  });

  test("waiting for permissions follows the computer: a grant that needs a restart brings Restart Mewla", async () => {
    let status = { ...base, ready: false, can_restart: true, permissions: [{ id: "rec", name: "Screen Recording", granted: false, can_open: true }] };
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: () => json(status) }));
    await app.waitFor("text:Screen Recording");
    expect(app.texts()).toContain("Open settings");
    expect(app.texts()).toContain("Ask on Studio");
    status = { ...status, permissions: [{ id: "rec", name: "Screen Recording", granted: false, can_open: true, restart_required: true } as never] };
    await app.waitFor("id:screen-restart", { timeout: 8_000 });
    expect(app.texts()).not.toContain("Ask on Studio");
  });

  test("Restart Mewla asks the computer, keeps looking until it is back, then opens the screen", async () => {
    let status: Record<string, unknown> = { ...base, ready: false, can_restart: true, permissions: [{ id: "rec", name: "Screen Recording", granted: false, restart_required: true }] };
    const app = await open(HARNESS, options({
      [`GET ${SCREEN}`]: () => json(status),
      [`POST ${SCREEN}`]: () => {
        status = { ...base };
        return { status: 202, headers: { "content-type": "application/json" }, body: JSON.stringify(status) };
      },
    }));
    await app.waitFor("id:screen-restart");
    await app.press("id:screen-restart");
    await app.waitFor("text:Restarting Mewla…");
    // The page says so as it asks: the request is on its way, not yet made.
    await app.waitUntil(() => posted(app, SCREEN).length > 0);
    expect(posted(app, SCREEN)).toEqual([{ action: "restart" }]);
    await app.waitUntil(() => opened(app).length > 0, { timeout: 8_000 });
  });

  // REVIEW-919a184d9: the restart happens (away, then answering again) and the grant still waits: Screen says so and
  // its step is System Settings on that computer's list (its daemon), not Restart Mewla again until that is done.
  test("Restart Mewla that leaves the grant waiting says so, and its step opens settings there, then one restart more", async () => {
    let process = 1;
    const waiting = () => ({ ...base, ready: false, can_restart: true, started: `p${process}`, permissions: [{ id: "rec", name: "Screen Recording", granted: false, can_open: true, restart_required: true, state: "restart" }] });
    let away = 0;
    const app = await open(HARNESS, options({
      [`GET ${SCREEN}`]: () => (away > 0 ? (away--, away === 0 && (process += 1), { status: 503, body: "restarting" }) : json(waiting())),
      [`POST ${SCREEN}`]: (request) => {
        if (JSON.parse(String(request.body)).action === "restart") away = 2;
        return json(waiting());
      },
    }));
    await app.waitFor("id:screen-restart");
    await app.press("id:screen-restart");
    await app.waitUntil(() => app.texts().some((text) => text.includes("restarted and macOS still doesn't let it use") && text.includes("turn Mewla off and on again")), { timeout: 20_000 });
    expect(app.texts()).not.toContain("Restart Mewla");
    expect(posted(app, SCREEN)).toEqual([{ action: "restart" }]);
    // The step opens System Settings on that permission's list there; then one restart more is what is left.
    await app.press("id:screen-restart");
    await app.waitUntil(() => posted(app, SCREEN).some((body) => JSON.stringify(body) === JSON.stringify({ action: "open_settings", permission: "rec" })), { timeout: 5_000 });
    await app.waitUntil(() => app.texts().includes("Restart Mewla"), { timeout: 5_000 });
    expect(posted(app, SCREEN).filter((body) => (body as { action?: string }).action === "restart").length).toBe(1);
  }, 40_000);

  // The daemon takes the request and never restarts (its restart failure is only logged): Screen says it didn't
  // restart; the person quits Mewla there and opens it again (a new process, still waiting): Check again says so, from
  // the process /screen names, and offers the next step instead of "didn't restart" again.
  // An older daemon (/screen names no process): away and back still waiting is the same step, without "restarted".
  test("an older daemon: Restart Mewla that leaves the grant waiting gets System Settings there, never said to have restarted", async () => {
    const waiting = { ...base, ready: false, can_restart: true, permissions: [{ id: "rec", name: "Screen Recording", granted: false, can_open: true, restart_required: true, state: "restart" }] };
    let away = 0;
    const app = await open(HARNESS, options({
      [`GET ${SCREEN}`]: () => (away > 0 ? (away--, { status: 503, body: "restarting" }) : json(waiting)),
      [`POST ${SCREEN}`]: (request) => {
        if (JSON.parse(String(request.body)).action === "restart") away = 2;
        return json(waiting);
      },
    }));
    await app.waitFor("id:screen-restart");
    await app.press("id:screen-restart");
    await app.waitUntil(() => app.texts().some((text) => text.startsWith("macOS still doesn't let Mewla") && text.includes("turn Mewla off and on again")), { timeout: 20_000 });
    expect(app.texts().some((text) => text.includes("restarted"))).toBe(false);
    await app.press("id:screen-restart");
    await app.waitUntil(() => posted(app, SCREEN).some((body) => JSON.stringify(body) === JSON.stringify({ action: "open_settings", permission: "rec" })), { timeout: 5_000 });
    await app.waitUntil(() => app.texts().includes("Restart Mewla"), { timeout: 5_000 });
    expect(posted(app, SCREEN).filter((body) => (body as { action?: string }).action === "restart").length).toBe(1);
  }, 40_000);

  // REVIEW-5b2c3b67d: a read fails once and the same process answers still waiting; the restart comes after and counts.
  test("Restart Mewla: a failed read, then the same Mewla still waiting, then the new one in effect: waits for it and opens the screen, one restart, no System Settings", async () => {
    let process = 1;
    let granted = false;
    // After the request: one failed read (the network), the same process twice, away, then the new process.
    const script: Array<"fail" | "same" | "away" | "new"> = [];
    const now = () => (granted ? { ...base, started: `p${process}` } : { ...base, ready: false, can_restart: true, started: `p${process}`, permissions: [{ id: "rec", name: "Screen Recording", granted: false, can_open: true, restart_required: true, state: "restart" }] });
    const app = await open(HARNESS, options({
      [`GET ${SCREEN}`]: () => {
        const step = script.shift();
        if (step === "fail") return { status: 503, body: "network" };
        if (step === "away") {
          process = 2;
          granted = true;
          return { status: 503, body: "restarting" };
        }
        return json(now());
      },
      [`POST ${SCREEN}`]: (request) => {
        if (JSON.parse(String(request.body)).action === "restart") script.push("fail", "same", "same", "away");
        return json(now());
      },
    }));
    await app.waitFor("id:screen-restart");
    await app.press("id:screen-restart");
    let said: string[] = [];
    await app.waitUntil(() => {
      said = [...said, ...app.texts().filter((text) => /restarted|still doesn't let|didn't restart|hasn't answered|hasn't read|Mewla is back/.test(text))];
      return opened(app).length > 0;
    }, { timeout: 30_000 });
    expect(process).toBe(2);
    expect(said).toEqual([]);
    expect(posted(app, SCREEN)).toEqual([{ action: "restart" }]);
  }, 40_000);

  test("Restart Mewla that never restarts: didn't restart, and Check again after the person quit and reopened says it restarted", async () => {
    let process = 1;
    const waiting = () => ({ ...base, ready: false, can_restart: true, started: `p${process}`, permissions: [{ id: "rec", name: "Screen Recording", granted: false, can_open: true, restart_required: true, state: "restart" }] });
    const app = await open(HARNESS, options({
      [`GET ${SCREEN}`]: () => json(waiting()),
      [`POST ${SCREEN}`]: () => json(waiting()),
    }));
    await app.waitFor("id:screen-restart");
    await app.press("id:screen-restart");
    await app.waitUntil(() => app.texts().some((text) => text.includes("didn't restart")), { timeout: 90_000 });
    expect(app.texts()).toContain("Check again");
    process += 1;
    await app.press("id:screen-restart");
    await app.waitUntil(() => app.texts().some((text) => text.includes("restarted and macOS still doesn't let it use")), { timeout: 5_000 });
    expect(posted(app, SCREEN).filter((body) => (body as { action?: string }).action === "restart").length).toBe(1);
  }, 120_000);

  test("a Linux computer without a screen offers the virtual screen, which it keeps", async () => {
    const app = await open(HARNESS, options({
      [`GET ${SCREEN}`]: json({ ...base, supported: false, platform: "linux", ready: false }),
      "POST http://desk.test:9877/browser": json({ virtual_screen: false }),
    }));
    await app.waitFor("id:virtual-screen");
    await pressWhenEnabled(app, "id:virtual-screen");
    await app.waitUntil(() => app.requests().filter((r) => r.url === "http://desk.test:9877/browser").length === 2);
    const last = app.requests().filter((r) => r.url === "http://desk.test:9877/browser").at(-1)!;
    expect(JSON.parse(String(last.body))).toEqual({ action: "settings", enabled: true });
  });

  test("turning the virtual screen on shows the agents' displays at once", async () => {
    const app = await open(HARNESS, options({
      [`GET ${SCREEN}`]: json({ ...base, supported: false, platform: "linux", ready: false }),
      "POST http://desk.test:9877/browser": (request) => json({ virtual_screen: JSON.parse(String(request.body)).enabled === true }),
      [`GET ${DISPLAY}`]: json({ displays: [], available: true, video: "webrtc" }),
    }));
    // `enabled` throws while no view matches: the switch first, then that it takes a press.
    await app.waitFor("id:virtual-screen");
    await pressWhenEnabled(app, "id:virtual-screen");
    await app.waitFor("text:Nothing on screen");
  });
});

describe("Screen: agents", () => {
  test("while an agent uses the screen, Watch and Stop are offered (no Take over), and Stop tells the computer", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json({ ...base, agent: codex, agents: [codex] }), [`POST ${SCREEN}`]: json({ ...base, agent: codex, agents: [codex] }) }));
    await app.waitFor("id:screen-agents");
    expect(app.texts()).toContain("Codex is using the screen");
    expect(app.shows("label:Watch Codex")).toBe(true);
    expect(app.texts().some((t) => /take over/i.test(t))).toBe(false);
    expect(opened(app)).toHaveLength(0);
    await app.press("label:Stop Codex");
    await app.waitUntil(() => posted(app, SCREEN).length > 0);
    expect(posted(app, SCREEN)[0]).toEqual({ action: "stop_agent", worker: "w1" });
  });

  test("the agent card follows the computer: a second agent shows up with its own Watch and Stop", async () => {
    let status: Record<string, unknown> = { ...base, agent: codex, agents: [codex] };
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: () => json(status) }));
    await app.waitFor("text:Codex is using the screen");
    status = { ...base, agent: codex, agents: [codex, claude] };
    await app.waitFor("text:2 agents are using the screen", { timeout: 8_000 });
    expect(app.shows("label:Watch Claude")).toBe(true);
    expect(app.shows("label:Stop Claude")).toBe(true);
  });

  test("Watch shows the agent's screen, shared with it (no keyboard of the person's own), with Stop; when it finishes the screen opens", async () => {
    let status: Record<string, unknown> = { ...base, agent: codex, agents: [codex, claude] };
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: () => json(status) }));
    await app.waitFor("label:Watch Claude");
    await app.press("label:Watch Claude");
    await app.waitUntil(() => opened(app).length === 1);
    expect((opened(app)[0].data as { url: string }).url).toContain("watch=1");
    expect((opened(app)[0].data as { url: string }).url).toContain("worker=w2");
    await app.host.send("app.viewer", { type: "connected", width: 1280, height: 800 });
    await app.waitFor("id:watch-stop");
    expect(app.shows("label:Stop Claude")).toBe(true);
    expect(app.shows("label:Show keyboard")).toBe(false);
    // The agent finishes: the computer ends the watch, the page looks again and opens the screen.
    status = { ...base };
    await app.host.send("app.socketEnd", { reason: "agent finished" });
    await app.waitUntil(() => opened(app).length === 2);
    expect((opened(app)[1].data as { url: string }).url).not.toContain("watch=1");
    expect(app.shows("id:screen-lost")).toBe(false);
  });

  test("an older computer (no video in its status) is told to update before any viewer opens", async () => {
    const { video: _, ...old } = base;
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(old) }));
    await app.waitFor(`text:${SCREEN_TOO_OLD}`);
    await new Promise((resolve) => setTimeout(resolve, 300));
    expect(opened(app).length).toBe(0);
  });

  test("an older computer (its RFB stream's first bytes) is told to update, once, also while watching", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json({ ...base, agent: codex, agents: [codex] }) }));
    await app.waitFor("label:Watch Codex");
    await app.press("label:Watch Codex");
    await app.waitUntil(() => opened(app).length === 1);
    await app.host.send("app.socketBytes", { text: "RFB 003.008\n" });
    await app.waitFor(`text:${SCREEN_TOO_OLD}`);
    await new Promise((resolve) => setTimeout(resolve, 300));
    expect(opened(app).length).toBe(1);
  });

  test("Stop while watching tells the computer and looks again: the screen opens once the agent is off it", async () => {
    let status: Record<string, unknown> = { ...base, agent: codex, agents: [codex] };
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: () => json(status), [`POST ${SCREEN}`]: () => json(status) }));
    await app.waitFor("id:screen-agents");
    await app.press("label:Watch Codex");
    await goLive(app);
    expect((opened(app)[0].data as { url: string }).url).toContain("watch=1");
    status = { ...base };
    await app.press("id:watch-stop");
    await app.waitUntil(() => posted(app, SCREEN).length > 0);
    expect(posted(app, SCREEN)[0]).toEqual({ action: "stop_agent", worker: "w1" });
    // Nothing holds the agent off and nothing waits on it: the person's own view opens, shared with any agent.
    await app.waitUntil(() => opened(app).length === 2);
    expect((opened(app)[1].data as { url: string }).url).not.toContain("watch=1");
  });

  test("an agent using the iPhone has its own row: Done tells it, Watch opens iPhone use", async () => {
    const iphone = { enabled: true, state: "ready", summary: "", active: { worker: "w9", name: "Gemini", since: "2026-11-11T08:00:00Z" } };
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json({ ...base, agent: codex, agents: [codex] }), [`GET ${IPHONE}`]: json(iphone), [`POST ${IPHONE}`]: json(iphone) }));
    await app.waitFor("text:Gemini is using your iPhone");
    await app.press("label:Done: tell the agent you finished on your iPhone");
    await app.waitUntil(() => posted(app, IPHONE).length > 0);
    expect(posted(app, IPHONE)[0]).toEqual({ handoff_done: true });
    await app.press("label:Stop Gemini on your iPhone");
    await app.waitUntil(() => posted(app, IPHONE).length > 1);
    expect(posted(app, IPHONE)[1]).toEqual({ stop_agent: true });
    await app.press("label:Watch Gemini on your iPhone");
    await app.waitFor("text:iPhone use");
  });

  test("on the computer itself: the agents with Stop, the iPhone row, and keep awake in the menu", async () => {
    const iphone = { enabled: true, state: "ready", summary: "", active: { worker: "w9", name: "Gemini", since: "2026-11-11T08:00:00Z" } };
    const local = { ...base, local: true, keep_awake: false, agent: codex, agents: [codex] };
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(local), [`POST ${SCREEN}`]: json({ ...local, keep_awake: true }), [`GET ${IPHONE}`]: json(iphone) }));
    await app.waitFor("id:screen-local");
    expect(app.shows("label:Stop Codex")).toBe(true);
    await app.waitFor("text:Gemini is using your iPhone");
    expect(opened(app)).toHaveLength(0);
    // ⋯ keeps its 44 pt and its three dots: the header's controls never shrink under the title (craft: one dot on Android).
    expect(Math.round(app.layout("id:screen-options")!.width)).toBe(44);
    await app.press("id:screen-options");
    await app.press("text:Keep this computer awake");
    await app.waitUntil(() => posted(app, SCREEN).length > 0);
    expect(posted(app, SCREEN)[0]).toEqual({ keep_awake: true });
  });

  test("an open menu and the agent card's buttons survive the computer being asked again", async () => {
    const app = await open(HARNESS, { ...options({ [`GET ${SCREEN}`]: () => json({ ...base, keep_awake: false, agent: codex, agents: [codex] }), [`POST ${SCREEN}`]: json({ ...base, agent: codex, agents: [codex] }) }), clock: {} });
    await app.waitFor("id:screen-agents");
    await app.press("id:screen-options");
    await app.wait(3_500);
    await app.press("text:Keep this computer awake");
    await app.waitUntil(() => posted(app, SCREEN).length > 0);
    expect(posted(app, SCREEN)[0]).toEqual({ keep_awake: true });
  });

  test("where phone use is on, the menu has Phone with who is using it", async () => {
    const phone = { supported: true, enabled: true, agent: "Claude" };
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json({ ...base, agent: codex, agents: [codex] }) }, { platform: "android", phone }));
    await app.waitFor("id:screen-agents");
    await app.press("id:screen-options");
    await app.waitFor("id:screen-phone");
    expect(app.texts()).toContain("Claude");
  });

  test("where phone use is off, the menu has no Phone", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json({ ...base, agent: codex, agents: [codex] }) }, { platform: "android", phone: { supported: true, enabled: false } }));
    await app.waitFor("id:screen-agents");
    await app.press("id:screen-options");
    await app.waitFor("text:Let this computer sleep");
    expect(app.shows("id:screen-phone")).toBe(false);
  });
});

describe("Screen: the live viewer", () => {
  test("leaving the page closes the viewer", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base) }, { below: { name: "settings-phone" } }));
    await goLive(app);
    expect(closed(app)).toHaveLength(0);
    await app.back();
    await app.waitUntil(() => closed(app).length === 1);
  });

  test("the soft keyboard's field goes back to empty after each key, so a key is sent once (screen [67])", async () => {
    const app = await open(HARNESS, { ...options({ [`GET ${SCREEN}`]: json(base) }), platform: "android" as const });
    await goLive(app);
    await app.press("label:Show keyboard");
    await app.waitFor("id:remote-key-bar");
    await app.type("id:remote-keyboard", "a");
    await app.waitUntil(() => app.value("id:remote-keyboard") === KEYBOARD_SENTINEL);
    await app.type("id:remote-keyboard", "b");
    await app.waitUntil(() => app.value("id:remote-keyboard") === KEYBOARD_SENTINEL);
  });

  test("a switch of computer closes the viewer", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base), "GET http://laptop.test:9877/screen?video=webrtc": json({ ...base, name: "Laptop" }) }));
    await goLive(app);
    await app.host.send("app.daemonSwitch", { id: "s2", name: "Laptop", url: "ws://laptop.test:9877/ws" });
    await app.waitUntil(() => closed(app).length === 1);
    await app.waitUntil(() => opened(app, "ws://laptop.test:9877/screen/viewer").length === 1);
  });

  test("away from the app the viewer closes; back, it looks first and waits for an agent instead of taking over", async () => {
    let status: Record<string, unknown> = { ...base };
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: () => json(status) }));
    await goLive(app);
    await app.setLifecycle("background");
    await app.waitUntil(() => closed(app).length === 1);
    status = { ...base, agent: codex, agents: [codex] };
    await app.setLifecycle("active");
    await app.waitFor("text:Codex is using the screen");
    expect(opened(app)).toHaveLength(1);
  });

  test("Reconnect looks first: with an agent at work it shows the agent card", async () => {
    let status: Record<string, unknown> = { ...base };
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: () => json(status) }));
    await goLive(app);
    await app.host.send("app.socketEnd", { reason: "screen closed" });
    await app.waitFor("id:screen-lost");
    expect(app.texts()).toContain("screen closed");
    status = { ...base, agent: codex, agents: [codex] };
    await app.press("id:screen-reconnect");
    await app.waitFor("text:Codex is using the screen");
    expect(opened(app)).toHaveLength(1);
  });

  test("the connection dot opens the diagnostics; a computer that may sleep offers Keep awake", async () => {
    const status = { ...base, keep_awake: false, power: { source: "ac", percent: 80, keeping_awake: false } };
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(status), [`POST ${SCREEN}`]: json({ ...status, keep_awake: true }) }));
    await goLive(app);
    expect(app.shows("label:Connection needs attention")).toBe(true);
    await app.host.send("app.viewer", { type: "stats", fps: 24, kbps: 1800, inputMs: 45, width: 1280, height: 800 });
    await app.host.send("app.socketPush", { message: { type: "stats", path: "relay", route: "lan", transport: "webrtc", updates: 24, bytes: 200000, encode_ms: 6, encode_max_ms: 9, kbps: 3000 } });
    await app.press("id:screen-indicator");
    await app.waitFor("text:Connection");
    const texts = app.texts();
    for (const text of ["Route", "LAN", "Network", "To screen", "45 ms", "Frame rate", "24 fps", "Data", "1.8 Mb/s", "Computer", "This computer may sleep"]) expect(texts).toContain(text);
    expect(texts.some((t) => t.startsWith("Charger · 80%"))).toBe(true);
    await app.press("id:screen-keep-awake");
    await app.waitUntil(() => posted(app, SCREEN).length > 0);
    expect(posted(app, SCREEN)[0]).toEqual({ keep_awake: true });
  });

  test("a phone taking the computer's own screen asks for a desktop of its stage's shape; a browser does not", async () => {
    const phone = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base) }, { platform: "android" }));
    await phone.waitUntil(() => opened(phone).length > 0);
    expect((opened(phone)[0]!.data as { url: string }).url).toMatch(/[?&]shape=\d+x\d+/);
    const browser = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base) }, { platform: "web", width: 1280, height: 800 }));
    await browser.waitUntil(() => opened(browser).length > 0);
    expect((opened(browser)[0]!.data as { url: string }).url).not.toContain("shape=");
  });

  test("the computer hears what the phone saw of the picture, a few seconds apart, for its one line per view", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base) }));
    await goLive(app);
    const seen = () => sent(app).filter((m) => (m as { type?: string }).type === "seen") as Record<string, number>[];
    await app.host.send("app.viewer", { type: "stats", fps: 24, kbps: 1800, inputMs: 45, width: 1280, height: 800, freezes: 2, freezeMs: 1300, dropped: 3 });
    await app.waitUntil(() => seen().length === 1);
    expect(seen()[0]).toMatchObject({ fps: 24, freezes: 2, freeze_ms: 1300, dropped: 3 });
    expect(seen()[0]!.first_ms).toBeGreaterThan(0);
    expect(seen()[0]!.open_ms).toBeGreaterThan(0);
    // The next second's stats are not sent again: once in five seconds is enough for a log line.
    await app.host.send("app.viewer", { type: "stats", fps: 25, kbps: 1800, inputMs: 45, width: 1280, height: 800, freezes: 2, freezeMs: 1300, dropped: 3 });
    expect(seen()).toHaveLength(1);
  });

  test("a slow connection that lasts lights the dot and is said once in the header", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base) }, { rttMs: 400 }));
    await goLive(app);
    await app.waitFor("id:screen-slow-note", { timeout: 9_000 });
    expect(app.texts()).toContain("Slow connection");
    expect(app.shows("label:Connection needs attention")).toBe(true);
    await app.press("id:screen-indicator");
    await app.waitFor("text:Connection");
    expect(app.texts().filter((t) => t === "Slow connection").length).toBeGreaterThanOrEqual(1);
  });

  test("a locked computer shows a lock with its own label", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json({ ...base, locked: true }) }));
    await app.waitUntil(() => opened(app).length > 0);
    await app.host.send("app.viewer", { type: "connected", width: 1280, height: 800 });
    await app.waitFor("label:Computer is locked, connection details");
  });

  test("held sideways the picture owns the display: the controls stand in a rail beside it", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base) }));
    await goLive(app);
    expect(app.shows("id:screen-rail")).toBe(false);
    await app.setViewport(844, 390);
    await app.waitFor("id:screen-rail");
    expect(app.shows("id:screen-rail-options")).toBe(true);
    await app.setViewport(390, 844);
    await app.waitUntil(() => !app.shows("id:screen-rail"));
    expect(opened(app)).toHaveLength(1);
  });

  const shapesSent = (app: App) => sent(app).filter((m) => (m as { type?: string }).type === "shape");

  test("a turn asks the Mac for a desktop of the new shape in the same view, and turning back asks again", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base) }));
    await goLive(app);
    expect(new URL((opened(app)[0].data as { url: string }).url).searchParams.get("shape")).toBe("390x712");
    await app.setViewport(844, 390);
    await app.waitUntil(() => shapesSent(app).length === 1);
    // Sideways the picture owns the whole window.
    expect(shapesSent(app)[0]).toEqual({ type: "shape", width: 844, height: 390 });
    // The keyboard in the same orientation asks nothing.
    await app.setViewport(844, 200);
    await app.wait(600);
    expect(shapesSent(app)).toHaveLength(1);
    await app.setViewport(390, 844);
    await app.waitUntil(() => shapesSent(app).length === 2);
    expect(shapesSent(app)[1]).toEqual({ type: "shape", width: 390, height: 712 });
    // Never a new view.
    expect(opened(app)).toHaveLength(1);
  });

  test("a phone turned and back within a moment asks the Mac for nothing", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base) }));
    await goLive(app);
    await app.setViewport(844, 390);
    await app.setViewport(390, 844);
    await app.setViewport(844, 390);
    await app.setViewport(390, 844);
    await app.wait(900);
    expect(shapesSent(app)).toHaveLength(0);
  });

  test("a turn does not ask a computer that shows its screen as it is", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json({ ...base, platform: "windows" }) }));
    await goLive(app);
    await app.setViewport(844, 390);
    await app.wait(900);
    expect(shapesSent(app)).toHaveLength(0);
    expect(opened(app)).toHaveLength(1);
  });

  test("a Mac that couldn't lay its screen out for the phone says so, and the view stays up with its picture", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base) }));
    await goLive(app);
    expect(app.shows("id:screen-shape-problem")).toBe(false);
    await app.host.send("app.socketPush", { message: { type: "shape", problem: "layout" } });
    await app.waitFor("id:screen-shape-problem");
    expect(app.texts()).toContain("Showing the screen as it is");
    expect(app.shows("id:screen-lost")).toBe(false);
  });

  test("the menu disconnects while live and reconnects after", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base) }));
    await goLive(app);
    await app.press("id:screen-options");
    await app.press("text:Disconnect");
    await app.waitFor("id:screen-lost");
    await app.press("id:screen-options");
    // The menu names the computer it is about.
    expect(app.texts()).toContain("Studio");
    await app.press("id:screen-menu-reconnect");
    await app.waitUntil(() => opened(app).length === 2);
  });
});

describe("Screen: Linux agent displays", () => {
  const linux = { ...base, platform: "linux", supported: false, ready: false, agent_displays: true };
  const display = (id: string, extra: Record<string, unknown> = {}) => ({ id, width: 1280, height: 800, apps: 1, ...extra });
  const DISPLAY_VIEWER = "ws://desk.test:9877/display/viewer";

  test("a Linux computer lists each agent's display, or says nothing is on screen", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(linux), [`GET ${DISPLAY}`]: json({ displays: [], available: true, video: "webrtc" }) }));
    await app.waitFor("text:Nothing on screen");
  });

  test("on a phone, the Linux page's options show only when they hold the Phone row (screen [72])", async () => {
    const network = { [`GET ${SCREEN}`]: json(linux), [`GET ${DISPLAY}`]: json({ displays: [], available: true, video: "webrtc" }) };
    const off = await open(HARNESS, options(network, { platform: "android", phone: { supported: true, enabled: false } }));
    await off.waitFor("text:Nothing on screen");
    expect(off.shows("id:screen-options")).toBe(false);
  });

  test("on a phone with phone use on, the Linux page's options hold the Phone row", async () => {
    const network = { [`GET ${SCREEN}`]: json(linux), [`GET ${DISPLAY}`]: json({ displays: [], available: true, video: "webrtc" }) };
    const on = await open(HARNESS, options(network, { platform: "android", phone: { supported: true, enabled: true } }));
    await on.waitFor("id:screen-options");
    // The button shows once Phone use is read; a press before its first layout lands nowhere.
    for (let tries = 0; !on.shows("id:screen-phone") && tries < 5; tries += 1) {
      await on.press("id:screen-options");
      await on.waitFor("id:screen-phone", { timeout: 1_000 }).catch(() => {});
    }
    expect(on.shows("id:screen-phone")).toBe(true);
  });

  test("a first read that fails ends the wait and explains it", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(linux), [`GET ${DISPLAY}`]: { status: 500, headers: { "content-type": "application/json" }, body: JSON.stringify({ error: "boom" }) } }));
    await app.waitFor("text:That didn't finish");
    expect(app.texts()).toContain("Nothing on screen");
  });

  test("a display view whose socket drops before its picture shows, with no word from the computer, tries again twice", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(linux), [`GET ${DISPLAY}`]: json({ displays: [display("w1")], available: true, video: "webrtc" }) }, { platform: "android" }));
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    await app.host.send("app.socketEnd", { reason: "" });
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 2, { timeout: 4_000 });
    await app.host.send("app.socketEnd", { reason: "" });
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 3, { timeout: 4_000 });
    await app.host.send("app.socketEnd", { reason: "" });
    await new Promise((resolve) => setTimeout(resolve, 2_500));
    expect(opened(app, DISPLAY_VIEWER)).toHaveLength(3);
  });

  test("a display view the computer ends with a reason, or one that was live, is not tried again", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(linux), [`GET ${DISPLAY}`]: json({ displays: [display("w1")], available: true, video: "webrtc" }) }, { platform: "android" }));
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    await app.host.send("app.viewer", { type: "connected", width: 1280, height: 800 });
    await app.host.send("app.socketEnd", { reason: "" });
    await new Promise((resolve) => setTimeout(resolve, 1_500));
    expect(opened(app, DISPLAY_VIEWER)).toHaveLength(1);
  });

  test("the stage has no Take over: Stop is its one switch, and a Stop that fails says so", async () => {
    const app = await open(HARNESS, options({
      [`GET ${SCREEN}`]: json(linux),
      [`GET ${DISPLAY}`]: json({ displays: [display("w1", { name: "Sign in to Acme (mh-17b3337d43f38037916f0e5b)" })], available: true, video: "webrtc" }),
      [`POST ${DISPLAY}`]: { status: 500, headers: { "content-type": "application/json" }, body: JSON.stringify({ error: "halt failed" }) },
    }, { platform: "android" }));
    await app.waitFor("id:display-w1");
    // The Worker's name, never the daemon's Session id.
    await app.waitFor("text:Sign in to Acme");
    expect(app.texts().some((t) => t.includes("mh-"))).toBe(false);
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    await app.host.send("app.viewer", { type: "connected", width: 1280, height: 800 });
    await app.waitFor("id:stage-stop");
    expect(app.texts().some((t) => /take over|give back/i.test(t))).toBe(false);
    await app.press("label:Stop Sign in to Acme");
    await app.waitFor("id:displays-issue");
    expect(app.texts()).toContain("That didn't finish");
    expect(posted(app, DISPLAY)[0]).toEqual({ action: "halt", worker: "w1" });
  });

  test("a page left for the person after its agent ended is named by its page, has no Stop, and Close tells the computer (12-03)", async () => {
    let listed = [display("w1", { name: "Google sign-in · accounts.google.com", browser: 1, apps: 0, handoff: true, left: true, page: "accounts.google.com" })];
    const app = await open(HARNESS, options({
      [`GET ${SCREEN}`]: json(linux),
      [`GET ${DISPLAY}`]: () => json({ displays: listed, available: true, video: "webrtc" }),
      [`POST ${DISPLAY}`]: () => {
        listed = [];
        return json({ ok: true });
      },
    }, { platform: "android" }));
    await app.waitFor("id:display-w1");
    await app.waitFor("text:Google sign-in · accounts.google.com");
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    await app.host.send("app.viewer", { type: "connected", width: 1280, height: 800 });
    // The person types into it as it is; there is no agent to stop, and nothing to hand back.
    await app.waitFor("id:stage-close");
    expect(app.shows("id:stage-stop")).toBe(false);
    expect(app.texts().some((t) => /take over|give back|done/i.test(t))).toBe(false);
    await pressWhenEnabled(app, "id:stage-close");
    await app.waitFor("text:Nothing on screen");
    expect(posted(app, DISPLAY)[0]).toEqual({ action: "close", worker: "w1" });
  });

  test("watching an agent's browser display lays it out for the phone, with no hold: the view's size goes once, the keyboard never re-lays it, and the real host is in ⋯ (a phone's bar has no room for it)", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(linux), [`GET ${DISPLAY}`]: json({ displays: [display("w1", { browser: 1, apps: 0 })], available: true, video: "webrtc" }) }, { platform: "android" }));
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    await app.host.send("app.viewer", { type: "connected", width: 1280, height: 800 });
    await app.host.send("app.viewer", { type: "size", width: 412, height: 760, dpr: 2.625 });
    await app.waitUntil(() => sent(app).some((m) => FIT(m)));
    expect(sent(app)).toContainEqual({ type: "fit", width: 412, height: 760, dpr: 2.625 });
    await app.host.send("app.socketPush", { message: { type: "reflow", on: true, host: "www.github.com" } });
    await app.press("id:screen-options");
    await app.waitUntil(() => app.texts().some((t) => t.endsWith(" · github.com")));
    expect(app.shows("id:stage-domain")).toBe(false);
    await app.back();
    // The keyboard comes up: the view gets shorter, and nothing is laid out again.
    await app.host.send("app.viewer", { type: "size", width: 412, height: 430, dpr: 2.625 });
    await app.wait(100);
    expect(sent(app).filter((m) => FIT(m))).toHaveLength(1);
    // Turned sideways: laid out again, though the stage leaves a page only about 236 points high (11-30).
    await app.host.send("app.viewer", { type: "size", width: 915, height: 236, dpr: 2.625 });
    await app.waitUntil(() => sent(app).filter((m) => FIT(m)).length === 2);
    // The computer is never asked to hold the agent, nor told the app went away.
    const types = sent(app).map((m) => (m as { type?: string }).type);
    expect(types).not.toContain("hold");
    expect(types).not.toContain("away");
  });

  test("a view whose page says its size before its socket opens asks for its shape once it opens (12-09, lane phone)", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(linux), [`GET ${DISPLAY}`]: json({ displays: [display("w1", { browser: 1, apps: 0 })], available: true, video: "webrtc" }) }, { platform: "android", socketOpenMs: 1500 }));
    await app.wait(500);
    expect(opened(app, DISPLAY_VIEWER)).toHaveLength(0);
    await app.host.send("app.viewer", { type: "size", width: 412, height: 835, dpr: 2.625 });
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1, { timeout: 5_000 });
    await app.waitUntil(() => sent(app).some((m) => FIT(m)), { timeout: 3_000 });
    expect(sent(app)).toContainEqual({ type: "fit", width: 412, height: 835, dpr: 2.625 });
  });

  test("Stop sits in the header, upright and on its side: no bar under the picture", async () => {
    const network = { [`GET ${SCREEN}`]: json(linux), [`GET ${DISPLAY}`]: json({ displays: [display("w1", { browser: 1, apps: 0 })], available: true, video: "webrtc" }) };
    for (const size of [{ width: 915, height: 411 }, { width: 412, height: 760 }]) {
      const app = await open(HARNESS, options(network, { platform: "android", ...size }));
      await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
      await app.host.send("app.viewer", { type: "connected", width: 1280, height: 800 });
      await app.waitFor("id:stage-stop");
      expect(app.shows("id:stage-bar")).toBe(false);
    }
  });

  test("leaving the page closes the display, which puts it back; only the agent shown streams", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(linux), [`GET ${DISPLAY}`]: json({ displays: [display("w1"), display("w2")], available: true, video: "webrtc" }) }, { below: { name: "settings-phone" } }));
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    await app.wait(200);
    expect(opened(app, DISPLAY_VIEWER)).toHaveLength(1);
    await app.back();
    await app.waitUntil(() => closed(app, DISPLAY_VIEWER).length === 1);
  });

  test("a switch of computer closes every display", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(linux), [`GET ${DISPLAY}`]: json({ displays: [display("w1")], available: true, video: "webrtc" }), "GET http://laptop.test:9877/screen?video=webrtc": json(base) }));
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    await app.host.send("app.daemonSwitch", { id: "s2", name: "Laptop", url: "ws://laptop.test:9877/ws" });
    await app.waitUntil(() => closed(app, DISPLAY_VIEWER).length === 1);
  });

  test("away from the app every display closes; back, they reconnect", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(linux), [`GET ${DISPLAY}`]: json({ displays: [display("w1")], available: true, video: "webrtc" }) }));
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    await app.setLifecycle("background");
    await app.waitUntil(() => closed(app, DISPLAY_VIEWER).length === 1);
    await app.setLifecycle("active");
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 2);
  });

  test("away from the app the view pauses: the computer hears away, the last picture stays, and back the same view goes live with no wait shown", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(linux), [`GET ${DISPLAY}`]: json({ displays: [display("w1")], available: true, video: "webrtc" }) }, { platform: "android" }));
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    await app.host.send("app.viewer", { type: "connected", width: 1280, height: 800 });
    await app.host.send("app.viewer", { type: "size", width: 412, height: 760, dpr: 2.625 });
    await app.waitUntil(() => sent(app).filter((m) => FIT(m)).length === 1);
    await app.setLifecycle("background");
    await app.waitUntil(() => closed(app, DISPLAY_VIEWER).length === 1);
    // The computer hears it first and keeps the page's layout for the view that comes back (vdisplay.AwayKeep).
    const types = sent(app).map((m) => (m as { type?: string }).type);
    expect(types.lastIndexOf("away")).toBe(types.length - 1);
    expect(types).not.toContain("hold");
    await app.setLifecycle("active");
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 2);
    // The last picture shows at once: no spinner over it while the new stream comes up.
    expect(app.shows("id:stage-wait")).toBe(false);
    expect(app.shows("id:stage-lost")).toBe(false);
    await app.host.send("app.viewer", { type: "size", width: 412, height: 760, dpr: 2.625 });
    await app.waitUntil(() => sent(app).filter((m) => FIT(m)).length === 2);
    await app.host.send("app.viewer", { type: "connected", width: 1280, height: 800 });
    expect(app.shows("id:stage-wait")).toBe(false);
  });

  test("back from away, a viewer that could not keep the last picture shows the wait at once", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(linux), [`GET ${DISPLAY}`]: json({ displays: [display("w1")], available: true, video: "webrtc" }) }, { platform: "android" }));
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    await app.host.send("app.viewer", { type: "connected", width: 1280, height: 800 });
    await app.setLifecycle("background");
    await app.waitUntil(() => closed(app, DISPLAY_VIEWER).length === 1);
    await app.host.send("app.viewer", { type: "still", on: false });
    await app.setLifecycle("active");
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 2);
    await app.waitUntil(() => app.shows("id:stage-wait"), { timeout: 1_000 });
  });

  test("back from away, a stream that takes long shows its wait over the dimmed last picture", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(linux), [`GET ${DISPLAY}`]: json({ displays: [display("w1")], available: true, video: "webrtc" }) }, { platform: "android" }));
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    await app.host.send("app.viewer", { type: "connected", width: 1280, height: 800 });
    await app.setLifecycle("background");
    await app.waitUntil(() => closed(app, DISPLAY_VIEWER).length === 1);
    await app.setLifecycle("active");
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 2);
    expect(app.shows("id:stage-wait")).toBe(false);
    await app.waitUntil(() => app.shows("id:stage-wait"), { timeout: 4_000 });
    await app.host.send("app.viewer", { type: "connected", width: 1280, height: 800 });
    await app.waitUntil(() => !app.shows("id:stage-wait"));
  });

  test("on a Mac whose window is on screen without the focus, a Linux computer's displays still read and show (screen: didn't answer)", async () => {
    const network = {
      [`GET ${SCREEN}`]: json(base),
      [`GET ${DISPLAY}`]: json({ displays: [], available: true, video: "webrtc" }),
      "GET http://laptop.test:9877/screen?video=webrtc": json({ ...linux, name: "Laptop" }),
      "GET http://laptop.test:9877/display": json({ displays: [display("w1")], available: true, video: "webrtc" }),
    };
    const app = await open(HARNESS, options(network, { platform: "macos", width: 1280, height: 800 }));
    await goLive(app);
    // The person works in another app beside Mewla's window: still on screen, so the picture stays.
    await app.setLifecycle("inactive");
    await new Promise((resolve) => setTimeout(resolve, 300));
    expect(closed(app)).toHaveLength(0);
    await app.host.send("app.daemonSwitch", { id: "s2", name: "Laptop", url: "ws://laptop.test:9877/ws" });
    await app.waitUntil(() => opened(app, "ws://laptop.test:9877/display/viewer").length === 1);
    expect(app.requests().some((r) => r.method === "GET" && r.url === "http://laptop.test:9877/display")).toBe(true);
    expect(app.shows("id:busy-failed")).toBe(false);
    // Hidden or minimized, it is away.
    await app.setLifecycle("background");
    await app.waitUntil(() => closed(app, "ws://laptop.test:9877/display/viewer").length === 1);
  });

  test("on a phone, covered (inactive) is away: the display view closes", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(linux), [`GET ${DISPLAY}`]: json({ displays: [display("w1")], available: true, video: "webrtc" }) }, { platform: "android" }));
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    await app.setLifecycle("inactive");
    await app.waitUntil(() => closed(app, DISPLAY_VIEWER).length === 1);
  });

  test("the route's worker opens Screen on that agent's display; the chip switches to another", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(linux), [`GET ${DISPLAY}`]: json({ displays: [display("w1", { name: "Research" }), display("w2", { name: "SignIn" })], available: true, video: "webrtc" }) }, { worker: "w2", platform: "android" }));
    await app.waitFor("id:display-w2");
    expect(app.shows("id:display-w1")).toBe(false);
    await app.press("id:stage-chip");
    await app.waitFor("id:stage-agent-w1");
    await app.press("id:stage-agent-w1");
    await app.waitFor("id:display-w1");
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 2 && closed(app, DISPLAY_VIEWER).length === 1);
  });
});

describe("Screen: a Mac's agent browser windows", () => {
  const window = (id: string, name: string, extra: Record<string, unknown> = {}) => ({ id, name, width: 800, height: 500, apps: 0, browser: 1, idle_s: 3, ...extra });
  const DISPLAY_VIEWER = "ws://desk.test:9877/display/viewer";

  test("a Chrome-only Worker's window is listed first, by name, live; the Mac's own screen is one tap away and back", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base), [`GET ${DISPLAY}`]: json({ displays: [window("mh-signin", "SignIn")], available: true, video: "webrtc" }) }));
    await app.waitFor("id:display-mh-signin");
    expect(app.texts()).toContain("SignIn");
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    expect((opened(app, DISPLAY_VIEWER)[0].data as { url: string }).url).toContain("worker=mh-signin");
    // Nothing of the Mac's own screen opens under the agents' windows.
    expect(opened(app)).toHaveLength(0);
    await app.press("id:screen-options");
    await app.press("id:displays-own-screen");
    await app.waitUntil(() => opened(app).length === 1);
    await app.waitUntil(() => closed(app, DISPLAY_VIEWER).length === 1);
    await app.host.send("app.viewer", { type: "connected", width: 1280, height: 800 });
    await app.waitFor("id:screen-indicator");
    await app.press("id:screen-options");
    await app.waitFor("id:screen-agent-windows");
    expect(app.texts()).toContain("Agent's browser window");
    await app.press("id:screen-agent-windows");
    await app.waitFor("id:display-mh-signin");
    await app.waitUntil(() => closed(app).length === 1);
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 2);
  });

  test("a page its agent left for the person is laid out for a desktop pane as it opens, with no hold and no Done (12-07)", async () => {
    // 12-07: the owner opened a Mac Worker's captcha in the desktop app: an 800x500 window shown as a short strip
    // between black bands, and nothing reached it. The view now lays the display out at the pane's shape.
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base), [`GET ${DISPLAY}`]: json({ displays: [window("mh-play", "Play console", { left: true, page: "groups.google.com" })], available: true, video: "webrtc", front: true }) }, { platform: "web", width: 1280, height: 800 }));
    await app.waitFor("id:display-mh-play");
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    await app.host.send("app.viewer", { type: "connected", width: 800, height: 500 });
    await app.host.send("app.viewer", { type: "size", width: 1100, height: 700, dpr: 2 });
    await app.waitUntil(() => sent(app).some((m) => FIT(m)));
    expect(sent(app)).toContainEqual({ type: "fit", width: 1100, height: 700, dpr: 2 });
    expect(sent(app).some((m) => (m as { type?: string }).type === "hold")).toBe(false);
    expect(app.texts().some((t) => /^(done|take over|give back)$/i.test(t))).toBe(false);
  });

  test("at the Mac, Show on brings the agent's window onto its screen; the stage says where it is, and Put back returns it (12-07)", async () => {
    let front = false;
    const app = await open(HARNESS, options({
      [`GET ${SCREEN}`]: json(base),
      [`GET ${DISPLAY}`]: () => json({ displays: [window("mh-play", "Play console", { left: true, front })], available: true, video: "webrtc", front: true }),
      [`POST ${DISPLAY}`]: (request) => {
        front = JSON.parse(String(request.body)).action === "front";
        return json({ ok: true });
      },
    }, { platform: "android" }));
    await app.waitFor("id:display-mh-play");
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    await app.host.send("app.viewer", { type: "connected", width: 800, height: 500 });
    await app.press("id:screen-options");
    await app.waitFor("text:Show on Studio");
    await app.press("id:stage-front");
    await app.waitFor("id:stage-front-overlay");
    expect(app.texts()).toContain("On Studio's screen");
    expect(posted(app, DISPLAY)[0]).toEqual({ action: "front", worker: "mh-play" });
    expect(app.texts()).toContain("Put back");
    await app.press("id:stage-front-back");
    await app.waitUntil(() => !app.shows("id:stage-front-overlay"));
    expect(posted(app, DISPLAY).at(-1)).toEqual({ action: "back", worker: "mh-play" });
  });

  test("opened for a Worker (its Work card's Screen), it is at that Worker's window", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base), [`GET ${DISPLAY}`]: json({ displays: [window("mh-a", "Research"), window("mh-signin", "SignIn")], available: true, video: "webrtc" }) }, { worker: "mh-signin" }));
    await app.waitFor("id:display-mh-signin");
    expect(app.shows("id:display-mh-a")).toBe(false);
    expect(opened(app)).toHaveLength(0);
  });

  test("an agent's window takes the person's keys as it is: the keyboard has the Mac's keys, Paste and the editing keys", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base), [`GET ${DISPLAY}`]: json({ displays: [window("mh-signin", "SignIn")], available: true, video: "webrtc" }) }, { platform: "android" }));
    await app.waitFor("id:display-mh-signin");
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    await app.host.send("app.viewer", { type: "connected", width: 800, height: 500 });
    await pressWhenEnabled(app, "label:Show keyboard");
    await app.waitFor("text:⌘");
    expect(app.shows("id:key-paste")).toBe(true);
    expect(app.shows("label:Backspace")).toBe(true);
  });

  test("input that cannot reach the window's page says so over the picture with its one fix, and goes when it reaches it (2026-11-21)", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base), [`GET ${DISPLAY}`]: json({ displays: [window("mh-signin", "SignIn")], available: true, video: "webrtc" }) }, { platform: "android" }));
    await app.waitFor("id:display-mh-signin");
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    await app.host.send("app.viewer", { type: "connected", width: 800, height: 500 });
    expect(app.shows("id:stage-input-issue")).toBe(false);
    await app.host.send("app.socketPush", { message: { type: "input", problem: "the page in front is not one the agent's browser tools hold" } });
    await app.waitFor("id:stage-input-issue");
    expect(app.texts()).toContain("This page isn't taking your input");
    expect(app.texts()).toContain("Ask the agent to open this page again.");
    await app.host.send("app.socketPush", { message: { type: "input", problem: "" } });
    await app.waitUntil(() => !app.shows("id:stage-input-issue"));
  });

  test("a locked Mac says so over its window with Unlock, which opens the Mac's own screen (2026-11-21)", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base), [`GET ${DISPLAY}`]: json({ displays: [window("mh-signin", "SignIn")], available: true, video: "webrtc" }) }, { platform: "android" }));
    await app.waitFor("id:display-mh-signin");
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    await app.host.send("app.viewer", { type: "connected", width: 800, height: 500 });
    await app.host.send("app.socketPush", { message: { type: "state", locked: true } });
    await app.waitFor("id:stage-locked");
    expect(app.texts().some((text) => text.endsWith(" is locked"))).toBe(true);
    await app.press("text:Unlock");
    await app.waitUntil(() => opened(app).length === 1);
  });

  test("the last window closing hands the page to the Mac's own screen", async () => {
    let list = [window("mh-signin", "SignIn")];
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base), [`GET ${DISPLAY}`]: () => json({ displays: list, available: true, video: "webrtc" }) }));
    await app.waitFor("id:display-mh-signin");
    list = [];
    await app.waitUntil(() => opened(app).length === 1, { timeout: 10_000 });
    await app.waitUntil(() => closed(app, DISPLAY_VIEWER).length === 1);
  });

  test("a window that opens while Screen is up shows at once, also before this device may view the Mac", async () => {
    let list: unknown[] = [];
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json({ ...base, approved: false, ready: false }), [`GET ${DISPLAY}`]: () => json({ displays: list, available: true, video: "webrtc" }) }));
    await app.waitFor("id:screen-enable");
    list = [window("mh-signin", "SignIn")];
    await app.waitFor("id:display-mh-signin", { timeout: 6_000 });
    expect(app.texts()).toContain("SignIn");
  });

  test("a Mac without agent windows (or an older Mewla) opens its own screen as before", async () => {
    const none = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base), [`GET ${DISPLAY}`]: json({ displays: [], available: true, video: "webrtc" }) }));
    await none.waitUntil(() => opened(none).length === 1);
    const older = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base), [`GET ${DISPLAY}`]: { status: 404, headers: { "content-type": "text/plain" }, body: "404 page not found" } }));
    await older.waitUntil(() => opened(older).length === 1);
  });
});

describe("Screen: a picture page that does not come up", () => {
  // 11-29: an NSH 0.6 Dev app handed a newer nsh.json had no web views; the owner waited 19 s on a spinner and closed.
  test("is said within seconds, not at the 20 s deadline", async () => {
    const app = await open(HARNESS, { ...options({ [`GET ${SCREEN}`]: json(base) }, { viewerSilent: true }), clock: {} });
    await app.clock!.runFor(200);
    await app.waitUntil(() => opened(app).length > 0);
    await app.clock!.runFor(viewerWatchTiming.deadlineMs);
    const said = app.texts().join(" ");
    expect(said).toContain(VIEWER_NOT_READY);
    expect(said).not.toContain(LIVE_DEADLINE_REASON);
  });

  test("a page that comes up is not given up on", async () => {
    const app = await open(HARNESS, { ...options({ [`GET ${SCREEN}`]: json(base) }), clock: {} });
    await app.clock!.runFor(200);
    await app.waitUntil(() => opened(app).length > 0);
    await app.clock!.runFor(viewerWatchTiming.deadlineMs + 1_000);
    const said = app.texts().join(" ");
    expect(said).not.toContain(VIEWER_NOT_READY);
    expect(said).not.toContain(VIEWER_NOT_GRANTED);
  });
});

describe("Screen in a browser", () => {
  const web = { platform: "web" as const, width: 1280, height: 800 };
  const linux = { ...base, platform: "linux", supported: false, ready: false, agent_displays: true };
  const DISPLAY_VIEWER = "ws://desk.test:9877/display/viewer";

  test("the browser's own keyboard types into the picture: no keyboard button, no hidden field", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base) }, web));
    await goLive(app);
    expect(app.shows("id:remote-view")).toBe(true);
    expect(app.shows("id:screen-keyboard")).toBe(false);
    expect(app.shows("id:remote-keyboard")).toBe(false);
    expect(app.shows("id:remote-key-bar")).toBe(false);
  });

  test("Full size asks the page to show the picture full size, with the keyboard locked (parity #29)", async () => {
    const opts = options({ [`GET ${SCREEN}`]: json(base) }, web);
    const app = await open(HARNESS, { ...opts, host: { ...opts.host, handlers: { ...opts.host.handlers, "web.fullscreen": () => ({ keyboardLocked: true }) } } });
    await goLive(app);
    await app.press("id:screen-options");
    await app.press("text:Full size");
    await app.waitUntil(() => app.host.calls().some((call) => call.name === "web.fullscreen"));
    expect(app.host.calls().find((call) => call.name === "web.fullscreen")?.data).toEqual({ testID: "remote-view", label: "Screen of Studio" });
  });

  test("a wide window keeps its header and the picture at the top", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base) }, { ...web, height: 420 }));
    await goLive(app);
    expect(app.shows("id:screen-rail")).toBe(false);
    expect(app.shows("id:screen-options")).toBe(true);
  });

  test("another window taking the focus keeps the viewer; another tab closes it, and coming back looks again", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(base) }, web));
    await goLive(app);
    await app.setLifecycle("inactive");
    await app.wait(200);
    expect(closed(app)).toHaveLength(0);
    await app.setLifecycle("background");
    await app.waitUntil(() => closed(app).length === 1);
    await app.setLifecycle("active");
    await app.waitUntil(() => opened(app).length === 2);
  });

  test("the connection sheet opens from the dot, and Keep awake works there", async () => {
    const status = { ...base, keep_awake: false, power: { source: "ac", percent: 80, keeping_awake: false } };
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(status), [`POST ${SCREEN}`]: json({ ...status, keep_awake: true }) }, web));
    await goLive(app);
    await app.host.send("app.viewer", { type: "stats", fps: 24, kbps: 1800, inputMs: 45, width: 1280, height: 800 });
    await app.press("id:screen-indicator");
    await app.waitFor("text:Connection");
    for (const text of ["Frame rate", "24 fps", "This computer may sleep"]) expect(app.texts()).toContain(text);
    await app.press("id:screen-keep-awake");
    await app.waitUntil(() => posted(app, SCREEN).length > 0);
    expect(posted(app, SCREEN)[0]).toEqual({ keep_awake: true });
  });

  test("a computer that can't share its screen doesn't send the browser to another one", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json({ ...base, supported: false, platform: "freebsd", ready: false }) }, web));
    await app.waitFor("text:Screen needs a Mac, Windows or Linux computer");
    expect(app.texts()).toContain("Open Mewla from a Mac, Windows or Linux computer.");
    expect(app.texts()).not.toContain("Choose a computer");
  });

  test("an agent at work: no iPhone row, as a browser has no iPhone use", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json({ ...base, agent: codex, agents: [codex] }), [`GET ${IPHONE}`]: json({ enabled: true, active: { worker: "w9", name: "Gemini" } }) }, web));
    await app.waitFor("text:Codex is using the screen");
    await app.wait(200);
    expect(app.requests().some((r) => r.url === IPHONE)).toBe(false);
    expect(app.texts()).not.toContain("Gemini is using your iPhone");
  });

  test("agent displays: no keyboard button on a card; another window's focus keeps them", async () => {
    const app = await open(HARNESS, options({ [`GET ${SCREEN}`]: json(linux), [`GET ${DISPLAY}`]: json({ displays: [{ id: "w1", width: 1280, height: 800, apps: 1 }], available: true, video: "webrtc" }) }, web));
    await app.waitUntil(() => opened(app, DISPLAY_VIEWER).length === 1);
    await app.host.send("app.viewer", { type: "connected", width: 1280, height: 800 });
    await app.waitFor("id:stage-stop");
    expect(app.shows("label:Show keyboard")).toBe(false);
    await app.setLifecycle("inactive");
    await app.wait(200);
    expect(closed(app, DISPLAY_VIEWER)).toHaveLength(0);
  });
});
