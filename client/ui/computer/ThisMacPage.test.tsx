import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../testing/fixtures";
import { MINI_A, minisAgentUse, minisDaemon, minisDevices, minisUpdate } from "../fixture/minisScene";

// Mewla for Mac's This Mac page (platform macos): what connects to it, then the computers (DESIGN
// mewla-permissions-settings-1214 2.6). It was: Pair a phone sat under a long list, two phones and two browsers had one
// name each, a fixed update still showed, and Screen recording's button said only "Fix".
const APP = "../FakeDaemonApp.tsx";
const pairing = { expires_at: "2099-01-01T00:00:00Z", daemon_id: "a".repeat(64), daemon_public_key: "b".repeat(64), phone_address: "Mewla Relay", phone_link: "mewla://settings?p=phone", phone_relay: true, phone_qr: { size: 3, rows: ["101", "010", "101"] } };
const json = (body: unknown) => ({ status: 200, body: JSON.stringify(body), headers: { "content-type": "application/json" } });

describe("This Mac", () => {
  test("Phones and apps: one row a device (a reinstall folded in, its undo kept), last active in quiet words, Pair a button beside the title, last week's ones under Earlier; then Computers, each with its system's mark", async () => {
    const host = phoneHost(minisDaemon(), { "app.pairing": () => pairing });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired, host,
      network: {
        "GET http://127.0.0.1:1/devices": () => json(minisDevices()),
        "GET http://127.0.0.1:1/daemon-update": () => json(minisUpdate),
        "GET http://127.0.0.1:1/agent-use": () => json(minisAgentUse),
        "DELETE http://127.0.0.1:1/devices": () => json({}),
      },
    });
    await app.waitFor("id:composer", { timeout: 15_000 });
    await app.keyboard.press("mod+5");
    await app.waitFor("id:this-mac-devices", { timeout: 10_000 });
    await app.waitFor("id:device-phone-new", { timeout: 10_000 });
    expect(app.texts()).toContain("Phones and apps");
    expect(app.count("id:this-mac-devices >> id:pair-phone-row")).toBe(1);
    // The reinstalled phone is one row, nothing under its name; its time says last active, quietly.
    expect(app.texts().filter((t) => t === "测试手机")).toHaveLength(1);
    expect(app.shows("id:device-phone-old")).toBe(false);
    expect(app.texts()).toContain("Just now");
    expect(app.texts().some((t) => t.startsWith("Android"))).toBe(false);
    // A Mac app is drawn as a Mac; a Session's pairing and removal say which Session.
    expect(app.count("id:device-mac-old >> id:system-mark-apple")).toBe(1);
    expect(app.texts().some((t) => t.startsWith("Paired by Mac screenshots"))).toBe(true);
    expect(app.texts()).toContain("removed by Mac screenshots");
    // Opened, the row says what it is, its earlier pairing (Remove) and the fold's undo.
    await app.press("id:device-phone-new");
    await app.waitFor("id:device-phone-new-detail");
    expect(app.texts()).toContain("Android · Mewla 0.4.76");
    expect(app.texts().some((t) => t.startsWith("Paired "))).toBe(true);
    expect(app.texts().some((t) => t.startsWith("Last seen "))).toBe(true);
    expect(app.texts().some((t) => t.startsWith("Earlier pairing · Mewla 0.4.60"))).toBe(true);
    await app.press("id:device-phone-new-apart");
    await app.waitFor("id:device-phone-old");
    await app.press("id:device-phone-old");
    await app.press("id:device-phone-old-together");
    await app.waitUntil(() => !app.shows("id:device-phone-old"));
    // Remove an earlier pairing: asked first, then forgotten on this Mac.
    app.onDialog((dialog) => (dialog.title?.startsWith("Remove the earlier pairing") ? "Remove" : null));
    await app.press("id:device-phone-old-remove");
    await app.waitUntil(() => app.requests().some((r) => r.method === "DELETE" && r.url === "http://127.0.0.1:1/devices"));
    // Not active this week: under Earlier (the old browser folded into its newer pairing), one tap away.
    expect(app.texts()).toContain("Earlier");
    expect(app.shows("id:device-web-new")).toBe(false);
    await app.press("id:devices-earlier");
    await app.waitFor("id:device-web-new");
    expect(app.shows("id:device-web-old")).toBe(false);
    // Computers: Pair beside the title; each row one way in (its page), no Use; a mini that said it runs macOS has the
    // Mac's mark, the older one its glyph; no explanatory line.
    expect(app.texts()).toContain("Computers");
    expect(app.count("id:computers >> id:pair-another")).toBe(1);
    expect(app.count(`id:peer-${MINI_A} >> id:system-mark-apple`)).toBe(1);
    expect(app.texts().some((t) => t.includes("This Mac uses it") || t.includes("Runs Workers here"))).toBe(false);
    // Its failed 0.4.74 is behind it: no row. What is off is one row with Open (Permissions), never a bare "Fix".
    await app.waitFor("id:fix-permissions", { timeout: 10_000 });
    expect(app.texts().some((t) => t.includes("0.4.74"))).toBe(false);
    expect(app.texts()).toContain("Screen recording off");
    expect(app.texts()).toContain("Open");
    expect(app.texts()).not.toContain("Fix");
  }, 40_000);

  test("the dock's Settings opens the cat's page, the one with Computers, and is lit there (owner 12-17)", async () => {
    const host = phoneHost(minisDaemon(), { "app.pairing": () => pairing });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired, host,
      network: { "GET http://127.0.0.1:1/devices": () => json(minisDevices()), "GET http://127.0.0.1:1/daemon-update": () => json(minisUpdate), "GET http://127.0.0.1:1/agent-use": () => json(minisAgentUse) },
    });
    await app.waitFor("id:composer", { timeout: 15_000 });
    await app.press("id:mac-dock >> id:mac-place-settings");
    await app.waitFor("id:computers", { timeout: 10_000 });
    expect(app.shows("id:computer-page")).toBe(true);
    expect(app.count("id:mac-place-settings >> id:selected-well")).toBe(1);
  }, 30_000);
});
