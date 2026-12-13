import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../testing/fixtures";
import { MINI_A, minisAgentUse, minisDaemon, minisDevices, minisUpdate } from "../fixture/minisScene";

// Mewla for Mac's This Mac page (platform macos): what connects to it, then the computers it can use. Owner 12-14:
// Pair a phone sat under a long list, two phones and two browsers had one name each, a fixed update still showed,
// and Screen recording's button said only "Fix".
const APP = "../FakeDaemonApp.tsx";
const pairing = { expires_at: "2099-01-01T00:00:00Z", daemon_id: "a".repeat(64), daemon_public_key: "b".repeat(64), phone_address: "Mewla Relay", phone_link: "mewla://settings?p=phone", phone_relay: true, phone_qr: { size: 3, rows: ["101", "010", "101"] } };
const json = (body: unknown) => ({ status: 200, body: JSON.stringify(body), headers: { "content-type": "application/json" } });

describe("This Mac", () => {
  test("Pair first, recent phones and browsers told apart, older ones folded not dropped, then the computers it can use", async () => {
    const host = phoneHost(minisDaemon(), { "app.pairing": () => pairing });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired, host,
      network: {
        "GET http://127.0.0.1:1/devices": () => json(minisDevices()),
        "GET http://127.0.0.1:1/daemon-update": () => json(minisUpdate),
        "GET http://127.0.0.1:1/agent-use": () => json(minisAgentUse),
      },
    });
    await app.waitFor("id:composer", { timeout: 15_000 });
    await app.keyboard.press("mod+5");
    await app.waitFor("id:this-mac-devices", { timeout: 10_000 });
    await app.waitFor("id:device-phone-new", { timeout: 10_000 });
    expect(app.texts()).toContain("Phones and browsers on this Mac");
    expect(app.texts()).toContain("Pair a phone or browser");
    // Two of one name: each says what it is and when it was paired.
    expect(app.texts().filter((t) => t === "测试手机")).toHaveLength(2);
    expect(app.texts().some((t) => t.startsWith("Android · Mewla 0.4.76 · paired"))).toBe(true);
    expect(app.texts().some((t) => t.startsWith("Android · Mewla 0.4.60 · paired"))).toBe(true);
    expect(app.texts()).toContain("Just now");
    // Not seen in two weeks: under Earlier, one tap away.
    expect(app.texts()).toContain("Earlier · 3");
    expect(app.shows("id:device-web-old")).toBe(false);
    await app.press("id:devices-earlier");
    await app.waitFor("id:device-web-old");
    // The computers it can use are their own group, each one row to its page.
    expect(app.texts()).toContain("Computers this Mac can use");
    expect(app.shows(`id:peer-${MINI_A}`)).toBe(true);
    // Its failed 0.4.74 is behind it: no row. Screen recording says what it stops and what the button does.
    await app.waitFor("id:fix-screen", { timeout: 10_000 });
    expect(app.texts().some((t) => t.includes("0.4.74"))).toBe(false);
    expect(app.texts()).toContain("Agents can't see this computer's screen");
    expect(app.texts()).toContain("Allow");
    expect(app.texts()).not.toContain("Fix");
  }, 40_000);
});
