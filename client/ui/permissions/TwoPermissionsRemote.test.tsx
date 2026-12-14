import { describe, expect, open, test } from "nsh/test";
import { pairedTwo, phoneHost } from "../testing/fixtures";

// REVIEW-3fe96a989 1: Desk (another computer's Mac, not this one) lacks Screen recording and Accessibility; the daemon
// names the first one missing. Allow asks Desk's daemon to open the list of the permission pressed for, named in the
// request: a daemon reading its status at that moment would name the next one once the first was given meanwhile, and
// open a list the person never pressed for. What a row says after Allow is about that permission only: an answer that
// already names the next leaves the next row without the first one's line. Lab, paired beside it, is asked nothing.
// Settings › Permissions shows both rows at once; it is reached from the computer page or Settings › Computer.
const APP = "../FakeDaemonApp.tsx";
const LINE = "On Desk, allow Mewla in macOS's prompt or turn it on in System Settings.";
const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
const under = (id: string, line: string) => `id:permissions-${id} >> text:${line}`;

/** Desk's daemon, scripted: its grants, what the app posted, and which list it opened for each post (as the daemon:
 * the named permission, else its status's own first missing). */
function desk() {
  const grants: Record<string, string> = { screen_recording: "off", accessibility: "off" };
  const posts: Record<string, unknown>[] = [];
  const opened: string[] = [];
  const reads = { gets: 0 };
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
  return { grants, posts, opened, reads, status, post };
}

/** The app on a phone, Desk in use; Settings › Permissions opened from the computer page, or (`settings`) from
 * Settings › Computer's Permissions row. */
async function openDesk(d: ReturnType<typeof desk>, labPosts: unknown[], guides: unknown[], via: "computer" | "settings" = "computer") {
  // A phone has no host guide: Allow is Desk's daemon's, never a guide here.
  const host = phoneHost({ brain: { chat_thread_id: "t-now" }, conversations: { "brain-host": [] } }, { "app.permissionGuide": (data: unknown) => void guides.push(data) });
  const app = await open(APP, {
    width: 390, height: 844, storage: pairedTwo, host,
    network: {
      "GET http://127.0.0.1:1/agent-use": () => (d.reads.gets += 1, json(d.status())),
      "POST http://127.0.0.1:1/agent-use": d.post,
      "GET http://127.0.0.1:1/computers": () => json({ computers: [] }),
      "GET http://127.0.0.1:2/agent-use": () => json({ enabled: false, browser: { state: "ready", summary: "" } }),
      "POST http://127.0.0.1:2/agent-use": (request: { body?: string | null }) => (labPosts.push(request.body), json({})),
    } as never,
  });
  await app.waitFor("id:home-cat", { timeout: 15_000 });
  await app.press("id:home-cat");
  if (via === "settings") {
    await app.waitFor("id:computer-details", { timeout: 10_000 });
    await app.press("id:computer-details");
    await app.waitFor("id:computer >> id:computer-permissions", { timeout: 10_000 });
    await app.press("id:computer >> id:computer-permissions");
  } else {
    await app.waitFor("id:computer-permissions", { timeout: 10_000 });
    await app.press("id:computer-permissions");
  }
  await app.waitFor("id:permissions-page", { timeout: 10_000 });
  return app;
}

describe("A press as the page's own reading arrives", () => {
  // REVIEW-3fe96a989 2: the page reads the computer every few seconds while it is shown. A press that landed as a
  // reading came back went to the button that reading replaced, and nothing was asked. Pressed right as each of three
  // readings goes out: each press asks once, for the permission pressed for.
  test("Allow pressed as a reading goes out: one request each time, never dropped", async () => {
    const d = desk();
    const lab: unknown[] = [];
    const guides: unknown[] = [];
    const app = await openDesk(d, lab, guides);
    await app.waitFor("id:permissions-screen_recording-allow", { timeout: 15_000 });
    for (let press = 1; press <= 3; press += 1) {
      const g0 = d.reads.gets;
      await app.waitUntil(() => d.reads.gets > g0, { timeout: 7_000 });
      await app.press("id:permissions-screen_recording-allow");
      await app.waitUntil(() => d.posts.length >= press, { timeout: 2_000 });
      expect(d.posts).toHaveLength(press);
    }
    expect(d.posts).toEqual([1, 2, 3].map(() => ({ fix: "open_settings", permission: "screen_recording" })));
    expect(lab).toEqual([]);
    expect(guides).toEqual([]);
  }, 40_000);
});

describe("Two permissions missing on another computer", () => {
  test("Screen recording given meanwhile: Allow opens its list, named; the Accessibility row has no line about Screen recording, now or after the next reading", async () => {
    const d = desk();
    const lab: unknown[] = [];
    const guides: unknown[] = [];
    const app = await openDesk(d, lab, guides);
    await app.waitFor("id:permissions-screen_recording-allow", { timeout: 15_000 });
    // The person turns it on at Desk before the press reaches it: the page has not read Desk since (right after a reading).
    const g0 = d.reads.gets;
    await app.waitUntil(() => d.reads.gets > g0, { timeout: 5_000 });
    d.grants.screen_recording = "granted";
    await app.press("id:permissions-screen_recording-allow");
    await app.waitFor("id:permissions-screen_recording-state", { timeout: 5_000 });
    await app.wait(300);
    expect(d.posts).toEqual([{ fix: "open_settings", permission: "screen_recording" }]);
    expect(d.opened).toEqual(["screen_recording"]);
    expect(app.shows(under("accessibility", LINE))).toBe(false);
    expect(app.texts()).not.toContain(LINE);
    // Past the page's next reading (every 3 s): still no line, nothing asked for Accessibility.
    await app.wait(3_500);
    expect(app.shows("id:permissions-accessibility-allow")).toBe(true);
    expect(app.shows(under("accessibility", LINE))).toBe(false);
    expect(d.posts).toHaveLength(1);
    expect(d.opened).toEqual(["screen_recording"]);
    expect(lab).toEqual([]);
    expect(guides).toEqual([]);
    expect(app.storage()["mewla:v1:current_server_id"]).toBe("s1");
  }, 40_000);

  test("Allow on Screen recording says what is left on Desk; given there later, the next reading shows it Allowed and Accessibility without the line; its Allow names Accessibility", async () => {
    const d = desk();
    const lab: unknown[] = [];
    const guides: unknown[] = [];
    const app = await openDesk(d, lab, guides);
    await app.waitFor("id:permissions-screen_recording-allow", { timeout: 15_000 });
    await app.press("id:permissions-screen_recording-allow");
    await app.waitFor(under("screen_recording", LINE), { timeout: 5_000 });
    expect(app.shows(under("accessibility", LINE))).toBe(false);
    expect(d.posts).toEqual([{ fix: "open_settings", permission: "screen_recording" }]);
    // The person allows it at Desk; nothing here is pressed. The page's own reading brings it.
    d.grants.screen_recording = "granted";
    await app.waitFor("id:permissions-screen_recording-state", { timeout: 8_000 });
    expect(app.shows(under("accessibility", LINE))).toBe(false);
    expect(app.texts()).not.toContain(LINE);
    expect(d.posts).toHaveLength(1);
    await app.press("id:permissions-accessibility-allow");
    await app.waitUntil(() => d.posts.length === 2, { timeout: 5_000 });
    await app.waitFor(under("accessibility", LINE), { timeout: 5_000 });
    expect(d.posts[1]).toEqual({ fix: "open_settings", permission: "accessibility" });
    expect(d.opened).toEqual(["screen_recording", "accessibility"]);
    await app.wait(500);
    expect(d.posts).toHaveLength(2);
    expect(lab).toEqual([]);
    expect(guides).toEqual([]);
    expect(app.storage()["mewla:v1:current_server_id"]).toBe("s1");
  }, 40_000);
});

describe("Two permissions missing, from Settings › Computer", () => {
  test("Screen recording given meanwhile: Allow opens its list, named, and the Accessibility row has no line about it", async () => {
    const d = desk();
    const lab: unknown[] = [];
    const guides: unknown[] = [];
    const app = await openDesk(d, lab, guides, "settings");
    await app.waitFor("id:permissions-screen_recording-allow", { timeout: 15_000 });
    const g0 = d.reads.gets;
    await app.waitUntil(() => d.reads.gets > g0, { timeout: 5_000 });
    d.grants.screen_recording = "granted";
    await app.press("id:permissions-screen_recording-allow");
    await app.waitFor("id:permissions-screen_recording-state", { timeout: 5_000 });
    await app.wait(300);
    expect(d.posts).toEqual([{ fix: "open_settings", permission: "screen_recording" }]);
    expect(d.opened).toEqual(["screen_recording"]);
    expect(app.shows("id:permissions-accessibility-allow")).toBe(true);
    expect(app.texts().some((text) => text.includes("allow Mewla in macOS's prompt"))).toBe(false);
    expect(lab).toEqual([]);
  }, 30_000);
});
