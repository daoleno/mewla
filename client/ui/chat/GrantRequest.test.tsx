import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../testing/fixtures";

/**
 * A Worker needs a grant on this Mac that only the person gives (DESIGN-MAC.md §2.4, `m-perm`): Brain's thread carries one
 * card for it, the reason and two buttons, Not now and Open Permissions (Settings › Permissions at that grant, DESIGN
 * mewla-permissions-settings-1214), sealed once the grant counts or the person says Not now. Not now's signed request is
 * core/screen/grantRequest.test.ts's.
 */
const APP = "../FakeDaemonApp.tsx";
const host = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: "2026-11-11T07:00:00.000Z" };
const brain = { chat_thread_id: "t-now", host_worker: host };
const at = (i: number) => new Date(Date.UTC(2026, 10, 21, 2, 0, i)).toISOString();
const reason = "A Worker needs to see this Mac's screen to finish the release check.";
const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
/** The computer in use, a Mac whose Screen recording is off. */
const agentUse = { enabled: true, browser: { state: "ready", summary: "" }, computer: { state: "permission", summary: "", fix: "open_settings", permission: "screen_recording", permissions: [{ id: "screen_recording", name: "Screen Recording", state: "off" }, { id: "accessibility", name: "Accessibility", state: "granted" }], started: "p1" } };

function thread(status: string, permission = "screen_recording", after = 0) {
  const events: unknown[] = [
    { id: "m1", seq: 1, kind: "user_message", timestamp: at(1), body: "Check the release" },
    { id: `grant:${permission}:1`, seq: 2, kind: "status", role: "assistant", timestamp: at(2), body: reason, status, source: "grant_request", grant_permission: permission },
  ];
  for (let i = 0; i < after; i++) events.push({ id: `m${i + 3}`, seq: i + 3, kind: "user_message", timestamp: at(i + 3), body: `Line ${i + 3} of a long thread, long enough to wrap onto a second line on a phone screen.` });
  return events;
}

async function card(status: string, permission?: string) {
  const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: phoneHost({ brain, conversations: { "brain-host": thread(status, permission) } }, {}) });
  await app.waitFor("id:grant-request", { timeout: 15_000 });
  return app;
}

describe("a grant request in Brain's thread", () => {
  test("asked: the reason, Not now and Open Permissions, and nothing else", async () => {
    const app = await card("asked");
    expect(app.texts()).toContain(reason);
    expect(app.shows("id:grant-request >> id:grant-request-not_now")).toBe(true);
    expect(app.shows("id:grant-request >> id:grant-request-permissions")).toBe(true);
    expect(app.shows("id:grant-request >> text:Open Permissions")).toBe(true);
    expect(app.shows("id:grant-request >> text:Open System Settings")).toBe(false);
    expect(app.shows("id:grant-request >> id:grant-request-sealed")).toBe(false);
  }, 30_000);

  test("asked, on the Mac: m-perm's card (its title, the reason, Not now and Open Permissions) and it needs you", async () => {
    const app = await card("asked");
    expect(app.shows("id:grant-request >> text:Allow screen recording")).toBe(true);
    // The window's header counts it, as the menu bar cat does: one thing waits for the person.
    await app.waitFor("id:tray-needs >> text:Needs you", { timeout: 10_000 });
    expect(app.shows("id:tray-needs >> text:1")).toBe(true);
    expect(app.shows("text:All quiet")).toBe(false);
  }, 30_000);

  test("opened (an older app's System Settings) and restart (given, in effect once Mewla starts again): the same two buttons", async () => {
    for (const state of ["opened", "restart"]) {
      const app = await card(state, "accessibility");
      expect(app.shows("id:grant-request >> id:grant-request-permissions")).toBe(true);
      expect(app.shows("id:grant-request >> id:grant-request-not_now")).toBe(true);
      expect(app.shows("id:grant-request >> text:Restart Mewla")).toBe(false);
    }
  }, 40_000);

  test("granted: sealed, Allowed, no buttons", async () => {
    const app = await card("granted");
    expect(app.shows("id:grant-request >> id:grant-request-sealed")).toBe(true);
    expect(app.shows("id:grant-request >> text:Allowed")).toBe(true);
    expect(app.shows("id:grant-request >> id:grant-request-permissions")).toBe(false);
    expect(app.shows("id:grant-request >> id:grant-request-not_now")).toBe(false);
  }, 30_000);

  test("declined (Not now): sealed, with that word, no buttons", async () => {
    const app = await card("declined");
    expect(app.shows("id:grant-request >> text:Not now")).toBe(true);
    expect(app.shows("id:grant-request >> id:grant-request-permissions")).toBe(false);
  }, 30_000);

  test("Open Permissions on a phone: Settings › Permissions of the computer in use, at that grant; nothing is asked of the card", async () => {
    const actions: string[] = [];
    const app = await open(APP, {
      platform: "android", width: 390, height: 844, storage: paired,
      host: phoneHost({ brain, conversations: { "brain-host": thread("asked") } }),
      network: {
        "GET http://127.0.0.1:1/agent-use": () => json(agentUse),
        "GET http://127.0.0.1:1/computers": () => json({ computers: [] }),
        "POST http://127.0.0.1:1/brain/grant-request": (request: { body?: string | null }) => (actions.push(JSON.parse(request.body ?? "{}").action), json({ ...(thread("declined")[1] as object) })),
      } as never,
    });
    await app.waitFor("id:grant-request >> id:grant-request-permissions", { timeout: 15_000 });
    await app.press("id:grant-request >> id:grant-request-permissions");
    await app.waitFor("id:permissions-screen_recording", { timeout: 10_000 });
    expect(app.shows("id:permissions-screen_recording-allow")).toBe(true);
    expect(actions).toEqual([]);
  }, 30_000);

  test("Not now asks the card's computer once, with that one action", async () => {
    const actions: string[] = [];
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired,
      host: phoneHost({ brain, conversations: { "brain-host": thread("asked") } }),
      network: {
        "POST http://127.0.0.1:1/brain/grant-request": (request: { body?: string | null }) => (actions.push(JSON.parse(request.body ?? "{}").action), json({ ...(thread("declined")[1] as object) })),
      } as never,
    });
    await app.waitFor("id:grant-request >> id:grant-request-not_now", { timeout: 15_000 });
    await app.press("id:grant-request >> id:grant-request-not_now");
    await app.waitUntil(() => actions.length === 1, { timeout: 5_000 });
    expect(actions).toEqual(["not_now"]);
  }, 30_000);

  test("the computer's news of the card's new state replaces it: asked, then granted seals it in place", async () => {
    const app = await card("asked");
    expect(app.shows("id:grant-request >> id:grant-request-permissions")).toBe(true);
    await app.host.send("app.conversation", { worker: "brain-host", upserts: [thread("granted")[1]] });
    await app.waitFor("id:grant-request >> id:grant-request-sealed", { timeout: 10_000 });
    expect(app.shows("id:grant-request >> id:grant-request-permissions")).toBe(false);
    expect(app.shows("id:grant-request >> text:Allowed")).toBe(true);
    // One card, not two.
    expect(app.texts().filter((text) => text === reason).length).toBe(1);
  }, 30_000);

  // Item 9 (measured 12-14): a card far up a long thread was never brought into view by its tray row; the row opens
  // Settings › Permissions at that grant instead, on a phone and on the Mac.
  for (const platform of ["android", "macos"] as const) {
    test(`${platform}: the tray's row of a card far up a long thread opens Permissions at its grant`, async () => {
      const size = platform === "android" ? { width: 390, height: 844 } : { width: 1280, height: 800 };
      const app = await open(APP, {
        platform, ...size, storage: paired,
        host: phoneHost({ brain, conversations: { "brain-host": thread("asked", "screen_recording", 57) } }),
        network: { "GET http://127.0.0.1:1/agent-use": () => json(agentUse), "GET http://127.0.0.1:1/computers": () => json({ computers: [] }) } as never,
      });
      await app.waitFor("text:Line 59 of a long thread, long enough to wrap onto a second line on a phone screen.", { timeout: 15_000 });
      if (platform === "android") await app.press("id:state-control");
      await app.waitFor("id:tray-needs >> id:tray-request", { timeout: 10_000 });
      await app.press("id:tray-needs >> id:tray-request");
      await app.waitFor("id:permissions-screen_recording", { timeout: 10_000 });
      expect(app.shows("id:permissions-screen_recording-allow")).toBe(true);
    }, 40_000);
  }
});
