import { describe, expect, open, test } from "nsh/test";
import { pairedTwo, phoneHost } from "../testing/fixtures";

// Integration (REVIEW-b9c484632): the Mac lacks both Screen recording and Accessibility. The daemon names the first
// one missing (daemon/cmd/mewla/computer_use.go: the first permission not granted, in its list's order) and lists
// both (`computer.permissions`). Settings › Permissions shows both rows at once (the computer page's one row at a time
// is gone: its Needs fixing only opens this page). Each Allow asks for its own permission once per press; nothing is
// asked for a permission the person did not press for, and a line about one never shows under the other.
// (On Mewla for Mac with Desk as This Mac before, through the host's guide; here a phone and Desk's own daemon, whose
// Allow is `{fix: "open_settings", permission}`: the same press, the same rows.)
const APP = "../FakeDaemonApp.tsx";
const LINE = "On Desk, allow Mewla in macOS's prompt or turn it on in System Settings.";
const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
const under = (id: string, line: string) => `id:permissions-${id} >> text:${line}`;

function desk() {
  const d = { grants: { screen_recording: "off", accessibility: "off" } as Record<string, string>, posts: [] as Record<string, unknown>[], guides: [] as unknown[], gets: 0 };
  const status = () => {
    const missing = ["screen_recording", "accessibility"].find((id) => d.grants[id] !== "granted");
    return {
      enabled: true, browser: { state: "ready", summary: "" },
      computer: { state: missing ? "permission" : "ready", summary: "", ...(missing ? { fix: "open_settings", permission: missing } : {}),
        permissions: [{ id: "screen_recording", name: "Screen Recording", state: d.grants.screen_recording }, { id: "accessibility", name: "Accessibility", state: d.grants.accessibility }],
        started: "p1" },
    };
  };
  return { d, status };
}

async function openDesk(scripted: ReturnType<typeof desk>) {
  const { d, status } = scripted;
  // A phone has no host guide: any call of it is a failure (`guides` stays empty).
  const host = phoneHost({ brain: { chat_thread_id: "t-now" }, conversations: { "brain-host": [] } }, {
    "app.permissionGuide": (data: unknown) => (d.guides.push(data), null),
  });
  const app = await open(APP, {
    width: 390, height: 844, storage: pairedTwo, host,
    network: {
      "GET http://127.0.0.1:1/agent-use": () => (d.gets += 1, json(status())),
      "POST http://127.0.0.1:1/agent-use": (request: { body?: string | null }) => (d.posts.push(JSON.parse(request.body ?? "{}")), json(status())),
      "GET http://127.0.0.1:1/computers": () => json({ computers: [] }),
      "GET http://127.0.0.1:2/agent-use": () => json({ enabled: false, browser: { state: "ready", summary: "" } }),
    } as never,
  });
  await app.waitFor("id:home-cat", { timeout: 15_000 });
  await app.press("id:home-cat");
  await app.waitFor("id:computer-permissions", { timeout: 10_000 });
  await app.press("id:computer-permissions");
  await app.waitFor("id:permissions-page", { timeout: 10_000 });
  return app;
}

const named = (posts: unknown[], id: string) => posts.filter((p) => JSON.stringify(p).includes(id));

describe("Two permissions missing on a Mac", () => {
  test("both rows at once: Screen recording, then Accessibility; one request per press, nothing asked unpressed", async () => {
    const scripted = desk();
    const { d } = scripted;
    const app = await openDesk(scripted);
    await app.waitFor("id:permissions-screen_recording-allow", { timeout: 10_000 });
    // Both rows, each with its own Allow (by design now: no longer one actionable row at a time).
    expect(app.shows("id:permissions-accessibility-allow")).toBe(true);
    await app.press("id:permissions-screen_recording-allow");
    await app.waitUntil(() => d.posts.length === 1, { timeout: 5_000 });
    expect(d.posts).toEqual([{ fix: "open_settings", permission: "screen_recording" }]);
    await app.waitFor(under("screen_recording", LINE), { timeout: 5_000 });
    expect(app.shows(under("accessibility", LINE))).toBe(false);
    // The person turns Screen recording on in System Settings: the page's next reading says Allowed; Accessibility's
    // row stays as it was, with its Allow and no line.
    d.grants.screen_recording = "granted";
    await app.waitFor("id:permissions-screen_recording-state", { timeout: 8_000 });
    expect(app.shows("id:permissions-accessibility-allow")).toBe(true);
    // What was said under the row was about Screen recording: gone with it, never under Accessibility.
    expect(app.texts()).not.toContain(LINE);
    // No request for Accessibility the person did not press for.
    await app.wait(1_000);
    expect(named(d.posts, "accessibility")).toEqual([]);
    expect(d.posts).toHaveLength(1);
    // Pressed, Accessibility's: one.
    await app.press("id:permissions-accessibility-allow");
    await app.waitUntil(() => d.posts.length === 2, { timeout: 5_000 });
    await app.waitFor(under("accessibility", LINE), { timeout: 5_000 });
    expect(d.posts[1]).toEqual({ fix: "open_settings", permission: "accessibility" });
    // Given too: both rows Allowed.
    d.grants.accessibility = "granted";
    await app.waitFor("id:permissions-accessibility-state", { timeout: 8_000 });
    expect(app.texts()).not.toContain(LINE);
    expect(d.posts).toHaveLength(2);
    expect(d.guides).toEqual([]);
  }, 60_000);

  // REVIEW-3fe96a989 1: Screen recording given in System Settings before the press reaches the daemon. The answer
  // already names Accessibility: what was said for Screen recording never shows under the Accessibility row, at once or
  // after the next reading; Accessibility is asked for only once pressed.
  test("Screen recording given meanwhile: the line about it never shows under Accessibility; Accessibility only once pressed", async () => {
    const scripted = desk();
    const { d } = scripted;
    const app = await openDesk(scripted);
    await app.waitFor("id:permissions-screen_recording-allow", { timeout: 10_000 });
    // Right after one of the page's readings, so the press lands before the next one.
    const g0 = d.gets;
    await app.waitUntil(() => d.gets > g0, { timeout: 5_000 });
    d.grants.screen_recording = "granted";
    await app.press("id:permissions-screen_recording-allow");
    await app.waitFor("id:permissions-screen_recording-state", { timeout: 5_000 });
    await app.wait(300);
    expect(d.posts).toEqual([{ fix: "open_settings", permission: "screen_recording" }]);
    expect(app.shows(under("accessibility", LINE))).toBe(false);
    expect(app.shows("id:permissions-accessibility-allow")).toBe(true);
    // Past the page's next reading (every 3 s): still no line, nothing asked for Accessibility.
    await app.wait(3_500);
    expect(app.shows(under("accessibility", LINE))).toBe(false);
    expect(app.texts()).not.toContain(LINE);
    expect(named(d.posts, "accessibility")).toEqual([]);
    await app.press("id:permissions-accessibility-allow");
    await app.waitUntil(() => named(d.posts, "accessibility").length > 0, { timeout: 5_000 });
    await app.wait(500);
    expect(named(d.posts, "accessibility")).toEqual([{ fix: "open_settings", permission: "accessibility" }]);
    expect(d.guides).toEqual([]);
  }, 60_000);
});
