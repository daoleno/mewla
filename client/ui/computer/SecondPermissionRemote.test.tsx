import { describe, expect, open, test } from "nsh/test";
import { pairedTwo, phoneHost } from "../testing/fixtures";

// REVIEW-3fe96a989 1: Desk (another computer's Mac, not this one) lacks Screen recording and Accessibility; the daemon
// names the first one missing. Allow asks Desk's daemon to open the list of the permission pressed for, named in the
// request: a daemon reading its status at that moment would name the next one once the first was given meanwhile, and
// open a list the person never pressed for. What the row says after Allow is about that permission only: an answer that
// already names the next leaves the next row without the first one's line. Lab, paired beside it, is asked nothing.
const APP = "../FakeDaemonApp.tsx";
const LINE = "On Desk, allow Mewla in macOS's prompt or turn it on in System Settings.";
const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });

/** Desk's daemon, scripted: its grants, what the app posted, and which list it opened for each post (as the daemon:
 * the named permission, else its status's own first missing). */
function desk() {
  const grants: Record<string, string> = { screen_recording: "off", accessibility: "off" };
  const posts: Record<string, unknown>[] = [];
  const opened: string[] = [];
  const missing = () => ["screen_recording", "accessibility"].find((id) => grants[id] !== "granted");
  const status = () => ({
    enabled: true, browser: { state: "ready", summary: "" },
    computer: { state: missing() ? "permission" : "ready", summary: "", ...(missing() ? { fix: "open_settings", permission: missing() } : {}),
      permissions: [{ id: "screen_recording", name: "Screen Recording", state: grants.screen_recording }, { id: "accessibility", name: "Accessibility", state: grants.accessibility }],
      started: "p1" },
  });
  const post = (request: { body?: string | null }) => {
    const body = JSON.parse(request.body ?? "{}") as Record<string, unknown>;
    posts.push(body);
    if (body.fix === "open_settings") opened.push(String(body.permission ?? missing()));
    return json(status());
  };
  return { grants, posts, opened, status, post };
}

async function openDesk(d: ReturnType<typeof desk>, labPosts: unknown[], guides: unknown[]) {
  // No `app.pairing`: Desk is not this Mac's own daemon, so Allow is Desk's daemon's, never this Mac's guide.
  const base = phoneHost({ brain: { chat_thread_id: "t-now" }, conversations: { "brain-host": [] } }, { "app.permissionGuide": (data: unknown) => void guides.push(data) });
  return open(APP, {
    platform: "macos", width: 1280, height: 800, storage: pairedTwo,
    host: { ...base, params: { ...base.params, devScript: { open: "computer" } } },
    network: {
      "GET http://127.0.0.1:1/agent-use": () => json(d.status()),
      "POST http://127.0.0.1:1/agent-use": d.post,
      "GET http://127.0.0.1:2/agent-use": () => json({ enabled: false, browser: { state: "ready", summary: "" } }),
      "POST http://127.0.0.1:2/agent-use": (request: { body?: string | null }) => (labPosts.push(request.body), json({})),
    } as never,
  });
}

describe("A press as the page's own reading arrives", () => {
  // REVIEW-3fe96a989 2: the page reads the computer every 5 s while a permission is missing. A press that landed as a
  // reading came back went to the button that reading replaced, and nothing was asked. Pressed right as each of three
  // readings goes out: each press asks once, for the permission pressed for.
  test("Allow pressed as a reading goes out: one request each time, never dropped", async () => {
    const d = desk();
    let gets = 0;
    const lab: unknown[] = [];
    const guides: unknown[] = [];
    const base = phoneHost({ brain: { chat_thread_id: "t-now" }, conversations: { "brain-host": [] } }, { "app.permissionGuide": (data: unknown) => void guides.push(data) });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: pairedTwo,
      host: { ...base, params: { ...base.params, devScript: { open: "computer" } } },
      network: {
        "GET http://127.0.0.1:1/agent-use": () => (gets += 1, json(d.status())),
        "POST http://127.0.0.1:1/agent-use": d.post,
        "GET http://127.0.0.1:2/agent-use": () => json({ enabled: false, browser: { state: "ready", summary: "" } }),
        "POST http://127.0.0.1:2/agent-use": (request: { body?: string | null }) => (lab.push(request.body), json({})),
      } as never,
    });
    await app.waitFor("text:Screen recording not allowed", { timeout: 15_000 });
    for (let press = 1; press <= 3; press += 1) {
      const g0 = gets;
      await app.waitUntil(() => gets > g0, { timeout: 7_000 });
      await app.press("id:fix-screen-button");
      await app.waitUntil(() => d.posts.length >= press, { timeout: 2_000 });
      expect(d.posts).toHaveLength(press);
    }
    expect(d.posts).toEqual([1, 2, 3].map(() => ({ fix: "open_settings", permission: "screen_recording" })));
    expect(lab).toEqual([]);
    expect(guides).toEqual([]);
  }, 40_000);
});

describe("Two permissions missing on another computer", () => {
  test("Screen recording given meanwhile: Allow opens its list, named; the answer's Accessibility row has no line about Screen recording, now or after the next reading", async () => {
    const d = desk();
    const lab: unknown[] = [];
    const guides: unknown[] = [];
    const app = await openDesk(d, lab, guides);
    await app.waitFor("text:Screen recording not allowed", { timeout: 15_000 });
    // The person turns it on at Desk before the press reaches it: the page has not read Desk since.
    d.grants.screen_recording = "granted";
    await app.press("id:fix-screen-button");
    await app.waitFor("text:Accessibility not allowed", { timeout: 5_000 });
    await app.wait(300);
    expect(d.posts).toEqual([{ fix: "open_settings", permission: "screen_recording" }]);
    expect(d.opened).toEqual(["screen_recording"]);
    expect(app.shows("id:fix-screen-note")).toBe(false);
    expect(app.texts()).not.toContain(LINE);
    // Past the page's next reading (every 5 s while a permission is missing): still no line, nothing asked for Accessibility.
    await app.wait(5_500);
    expect(app.texts()).toContain("Accessibility not allowed");
    expect(app.shows("id:fix-screen-note")).toBe(false);
    expect(d.posts).toHaveLength(1);
    expect(d.opened).toEqual(["screen_recording"]);
    expect(lab).toEqual([]);
    expect(guides).toEqual([]);
    expect(app.storage()["mewla:v1:current_server_id"]).toBe("s1");
  }, 40_000);

  test("Allow on Screen recording says what is left on Desk; given there later, the next reading shows Accessibility without it; its Allow names Accessibility", async () => {
    const d = desk();
    const lab: unknown[] = [];
    const guides: unknown[] = [];
    const app = await openDesk(d, lab, guides);
    await app.waitFor("text:Screen recording not allowed", { timeout: 15_000 });
    await app.press("id:fix-screen-button");
    await app.waitFor(`text:${LINE}`, { timeout: 5_000 });
    expect(d.posts).toEqual([{ fix: "open_settings", permission: "screen_recording" }]);
    // The person allows it at Desk; nothing here is pressed. The page's own reading brings the next row.
    d.grants.screen_recording = "granted";
    await app.waitFor("text:Accessibility not allowed", { timeout: 8_000 });
    expect(app.shows("id:fix-screen-note")).toBe(false);
    expect(d.posts).toHaveLength(1);
    await app.press("id:fix-screen-button");
    await app.waitUntil(() => d.posts.length === 2, { timeout: 5_000 });
    await app.waitFor(`text:${LINE}`, { timeout: 5_000 });
    expect(d.posts[1]).toEqual({ fix: "open_settings", permission: "accessibility" });
    expect(d.opened).toEqual(["screen_recording", "accessibility"]);
    await app.wait(500);
    expect(d.posts).toHaveLength(2);
    expect(lab).toEqual([]);
    expect(guides).toEqual([]);
    expect(app.storage()["mewla:v1:current_server_id"]).toBe("s1");
  }, 40_000);
});

function secure() {
  const kept = new Map<string, string>();
  return {
    "secure.get": ({ key }: { key: string }) => kept.get(key) ?? null,
    "secure.set": ({ key, value }: { key: string; value: string }) => void kept.set(key, value),
    "secure.remove": ({ key }: { key: string }) => void kept.delete(key),
  };
}

describe("Two permissions missing, Settings › Computer", () => {
  test("Screen recording given meanwhile: Allow opens its list, named, and the Accessibility row has no line about it", async () => {
    const d = desk();
    const app = await open("../more/testing/Harness.tsx", {
      host: {
        params: { page: { name: "settings-computer", id: "s1" } },
        handlers: { ...secure(), "app.daemon": () => ({ error: "unexpected" }) },
      },
      network: {
        "GET http://desk.test:9877/agent-use": () => json(d.status()),
        "POST http://desk.test:9877/agent-use": d.post,
        "GET http://desk.test:9877/daemon-update": { status: 404 },
      } as never,
    });
    await app.waitFor("text:Screen recording not allowed.", { timeout: 10_000 });
    d.grants.screen_recording = "granted";
    await app.press("text:Allow");
    await app.waitFor("text:Accessibility not allowed.", { timeout: 5_000 });
    await app.wait(300);
    expect(d.posts).toEqual([{ fix: "open_settings", permission: "screen_recording" }]);
    expect(d.opened).toEqual(["screen_recording"]);
    expect(app.texts().some((text) => text.includes("allow Mewla in macOS's prompt"))).toBe(false);
  }, 30_000);
});
