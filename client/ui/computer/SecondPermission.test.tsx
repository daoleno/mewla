import { describe, expect, open, test } from "nsh/test";
import { pairedTwo, phoneHost } from "../testing/fixtures";

// Integration (REVIEW-b9c484632): This Mac lacks both Screen recording and Accessibility. The daemon names the first
// one missing (daemon/cmd/mewla/computer_use.go: the first permission not granted, in its list's order), so the
// computer page has one actionable row at a time; the full list is Privacy & access's. Once the first is given, the
// next reading shows the second: never all clear in between, and no second system request the person did not press for.
const APP = "../FakeDaemonApp.tsx";
const pairing = {
  expires_at: "2099-01-01T00:00:00Z", daemon_id: "a".repeat(64), daemon_public_key: "b".repeat(64),
  phone_address: "Mewla Relay", phone_link: "mewla://settings?p=phone", phone_relay: true, phone_qr: { size: 1, rows: ["1"] },
};
const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });

describe("Two permissions missing on This Mac", () => {
  test("one row at a time: Screen recording, then once it is given, Accessibility; one guide per press, nothing asked unpressed", async () => {
    const grants: Record<string, string> = { screen_recording: "off", accessibility: "off" };
    const posts: Record<string, unknown>[] = [];
    const guides: unknown[] = [];
    const status = () => {
      const missing = ["screen_recording", "accessibility"].find((id) => grants[id] !== "granted");
      return {
        enabled: true, browser: { state: "ready", summary: "" },
        computer: { state: missing ? "permission" : "ready", summary: "", ...(missing ? { fix: "open_settings", permission: missing } : {}),
          permissions: [{ id: "screen_recording", name: "Screen Recording", state: grants.screen_recording }, { id: "accessibility", name: "Accessibility", state: grants.accessibility }],
          started: "p1" },
      };
    };
    const host = phoneHost({ brain: { chat_thread_id: "t-now" }, conversations: { "brain-host": [] } }, {
      "app.pairing": () => pairing,
      "app.permissionGuide": (data: unknown) => (guides.push(data), data && typeof data === "object" && "permission" in data ? { step: "asked", listed: "off" } : null),
    });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: pairedTwo, host,
      network: {
        "GET http://127.0.0.1:1/agent-use": () => json(status()),
        "POST http://127.0.0.1:1/agent-use": (request: { body?: string | null }) => (posts.push(JSON.parse(request.body ?? "{}")), json(status())),
        "GET http://127.0.0.1:2/agent-use": () => json({ enabled: false, browser: { state: "ready", summary: "" } }),
      } as never,
    });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.press("id:home-cat");
    await app.waitFor("text:Screen recording not allowed", { timeout: 10_000 });
    // One actionable row: Screen recording's, not Accessibility's beside it.
    expect(app.texts()).not.toContain("Accessibility not allowed");
    expect(app.texts()).toContain("Allow");
    await app.press("id:fix-screen-button");
    await app.waitUntil(() => guides.some((g) => JSON.stringify(g) === JSON.stringify({ permission: "screen_recording" })), { timeout: 5_000 });
    // The person turns Screen recording on in System Settings. Until the next reading, Screen recording's row stays;
    // after it, Accessibility's: Needs fixing never empty in between.
    grants.screen_recording = "granted";
    const deadline = Date.now() + 20_000;
    let gap = false;
    while (Date.now() < deadline && !app.texts().includes("Accessibility not allowed")) {
      if (!app.shows("id:fix-screen")) gap = true;
      await app.wait(100);
    }
    expect(app.texts()).toContain("Accessibility not allowed");
    expect(app.texts()).toContain("Agents can't click or type on this computer");
    expect(gap).toBe(false);
    expect(app.texts()).not.toContain("Screen recording not allowed");
    // What was said under the row was about Screen recording: gone with it.
    expect(app.shows("id:fix-screen-note")).toBe(false);
    // No request for Accessibility the person did not press for: only Screen recording's guide (and its own end).
    await app.wait(1_000);
    expect(guides.filter((g) => JSON.stringify(g).includes("accessibility"))).toEqual([]);
    expect(posts.filter((p) => "fix" in p)).toEqual([]);
    // Pressed, Accessibility's guide: one.
    await app.press("id:fix-screen-button");
    await app.waitUntil(() => guides.some((g) => JSON.stringify(g) === JSON.stringify({ permission: "accessibility" })), { timeout: 5_000 });
    expect(guides.filter((g) => JSON.stringify(g) === JSON.stringify({ permission: "accessibility" })).length).toBe(1);
    // Given too: the row goes; only now is nothing to fix.
    grants.accessibility = "granted";
    await app.waitUntil(() => !app.shows("id:fix-screen"), { timeout: 20_000 });
    console.log("GUIDES " + JSON.stringify(guides) + " POSTS " + JSON.stringify(posts));
  }, 90_000);

  // REVIEW-3fe96a989 1, this Mac: Screen recording given in System Settings before the press reaches the daemon. The
  // guide's answer already names Accessibility: what the guide said was about Screen recording, never shown under the
  // Accessibility row, at once or after the next reading; Accessibility is asked for only once pressed.
  test("Screen recording given meanwhile: the guide's line about it never shows under Accessibility; Accessibility only once pressed", async () => {
    const grants: Record<string, string> = { screen_recording: "off", accessibility: "off" };
    const posts: Record<string, unknown>[] = [];
    const guides: unknown[] = [];
    const status = () => {
      const missing = ["screen_recording", "accessibility"].find((id) => grants[id] !== "granted");
      return {
        enabled: true, browser: { state: "ready", summary: "" },
        computer: { state: missing ? "permission" : "ready", summary: "", ...(missing ? { fix: "open_settings", permission: missing } : {}),
          permissions: [{ id: "screen_recording", name: "Screen Recording", state: grants.screen_recording }, { id: "accessibility", name: "Accessibility", state: grants.accessibility }],
          started: "p1" },
      };
    };
    const host = phoneHost({ brain: { chat_thread_id: "t-now" }, conversations: { "brain-host": [] } }, {
      "app.pairing": () => pairing,
      // macOS's own request, answered at once: the panel says Mewla is off in the list.
      "app.permissionGuide": (data: unknown) => (guides.push(data), data && typeof data === "object" && "permission" in data ? { step: "asked", listed: "off" } : null),
    });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: pairedTwo, host,
      network: {
        "GET http://127.0.0.1:1/agent-use": () => json(status()),
        "POST http://127.0.0.1:1/agent-use": (request: { body?: string | null }) => (posts.push(JSON.parse(request.body ?? "{}")), json(status())),
        "GET http://127.0.0.1:2/agent-use": () => json({ enabled: false, browser: { state: "ready", summary: "" } }),
      } as never,
    });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.press("id:home-cat");
    await app.waitFor("text:Screen recording not allowed", { timeout: 10_000 });
    grants.screen_recording = "granted";
    await app.press("id:fix-screen-button");
    await app.waitFor("text:Accessibility not allowed", { timeout: 5_000 });
    await app.wait(300);
    expect(guides[0]).toEqual({ permission: "screen_recording" });
    expect(posts[0]).toEqual({ follow: "screen_recording" });
    expect(app.shows("id:fix-screen-note")).toBe(false);
    await app.wait(5_500);
    expect(app.texts()).toContain("Accessibility not allowed");
    expect(app.shows("id:fix-screen-note")).toBe(false);
    expect(guides.filter((g) => JSON.stringify(g).includes("accessibility"))).toEqual([]);
    expect(posts.filter((p) => JSON.stringify(p).includes("accessibility"))).toEqual([]);
    await app.press("id:fix-screen-button");
    await app.waitUntil(() => guides.some((g) => JSON.stringify(g) === JSON.stringify({ permission: "accessibility" })), { timeout: 5_000 });
    await app.wait(500);
    expect(guides.filter((g) => JSON.stringify(g) === JSON.stringify({ permission: "accessibility" })).length).toBe(1);
    console.log("GUIDES " + JSON.stringify(guides) + " POSTS " + JSON.stringify(posts));
  }, 60_000);
});
