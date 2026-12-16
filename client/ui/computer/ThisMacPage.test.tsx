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
  test("Phones and apps with Pair beside the title, told apart, older ones folded not dropped, then Computers, each saying how it works with this Mac", async () => {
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
    expect(app.texts()).toContain("Phones and apps");
    expect(app.count("id:this-mac-devices >> id:pair-phone-row")).toBe(1);
    // Two of one name: each says what it is and when it was paired.
    expect(app.texts().filter((t) => t === "测试手机")).toHaveLength(2);
    expect(app.texts().some((t) => t.startsWith("Android · Mewla 0.4.76 · paired"))).toBe(true);
    expect(app.texts().some((t) => t.startsWith("Android · Mewla 0.4.60 · paired"))).toBe(true);
    expect(app.texts()).toContain("Just now");
    // A phone a Session paired, and one a Session removed, say which Session; the others say nothing of it.
    expect(app.texts().some((t) => t.startsWith("Android · Mewla 0.4.86 · paired by Mac screenshots"))).toBe(true);
    expect(app.texts()).toContain("removed by Mac screenshots");
    expect(app.texts().filter((t) => t.includes(" by ")).length).toBe(2);
    // Not seen in two weeks: under Earlier, one tap away.
    expect(app.texts()).toContain("Earlier · 3");
    expect(app.shows("id:device-web-old")).toBe(false);
    await app.press("id:devices-earlier");
    await app.waitFor("id:device-web-old");
    // The computers are their own group, Pair beside its title, each one row to its page, saying which way it works
    // with this Mac (an older Mewla names no direction: what it lists, this Mac uses).
    expect(app.texts()).toContain("Computers");
    expect(app.count("id:computers >> id:pair-another")).toBe(1);
    expect(app.shows(`id:peer-${MINI_A}`)).toBe(true);
    expect(app.texts().some((t) => t.includes("This Mac uses it · Online"))).toBe(true);
    // Its failed 0.4.74 is behind it: no row. What is off is one row with Open (Permissions), never a bare "Fix".
    await app.waitFor("id:fix-permissions", { timeout: 10_000 });
    expect(app.texts().some((t) => t.includes("0.4.74"))).toBe(false);
    expect(app.texts()).toContain("Screen recording off");
    expect(app.texts()).toContain("Open");
    expect(app.texts()).not.toContain("Fix");
  }, 40_000);
});
