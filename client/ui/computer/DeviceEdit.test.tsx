import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, paired, phoneHost } from "../testing/fixtures";

// The device list is for the current computer on every platform, and a device is edited where it is listed (owner 12-20,
// Sylvan: three removed "Mewla Web" rows could not be cleared; the owner: "shouldn't there be a way to edit a device?").
const APP = "../FakeDaemonApp.tsx";
const BASE = "http://127.0.0.1:1";
const json = (body: unknown) => ({ status: 200, body: JSON.stringify(body), headers: { "content-type": "application/json" } });
const hoursAgo = (hours: number) => new Date(Date.now() - hours * 3_600_000).toISOString();

const state = {
  devices: [
    { id: "iphone", name: "iPhone", added_at: hoursAgo(30), last_seen_at: hoursAgo(2), app_platform: "ios", app_version: "0.4.95" },
    { id: "web-1", name: "Chrome on macOS", added_at: hoursAgo(5), last_seen_at: hoursAgo(1), app_platform: "web", app_version: "0.4.97", paired_from: { ip: "203.0.113.9", via: "remote access", user_agent: "Mozilla/5.0", browser: "Chrome on macOS" } },
  ] as Record<string, unknown>[],
  removed: [
    { id: "gone-1", name: "Mewla Web", removed_at: hoursAgo(1), removed_by: { session: "mh-1", name: "Brain" } },
    { id: "gone-2", name: "Mewla Web", removed_at: hoursAgo(1.1), removed_by: { session: "mh-1", name: "Brain" } },
    { id: "gone-3", name: "Mewla Web", removed_at: hoursAgo(1.2), removed_by: { session: "mh-1", name: "Brain" } },
  ] as Record<string, unknown>[],
};

async function phone(extra: Record<string, () => unknown> = {}) {
  const app = await open(APP, {
    platform: "android", storage: paired, host: phoneHost({ brain: {} }),
    network: { ...expoTokenService, [`GET ${BASE}/devices`]: () => json(state), ...extra } as never,
  });
  await app.waitFor("id:home-cat", { timeout: 10_000 });
  await app.press("id:home-cat");
  await app.waitFor("id:computer-page");
  await app.waitFor("id:this-mac-devices", { timeout: 10_000 });
  return app;
}
const sent = (app: Awaited<ReturnType<typeof phone>>, method: string) => app.requests().filter((r) => r.method === method && r.url === `${BASE}/devices`).map((r) => JSON.parse(String(r.body)));

describe("Phones and apps, on a phone", () => {
  test("lists the computer's devices with what each is, and clears removed rows with one tap", async () => {
    const app = await phone({ [`DELETE ${BASE}/devices`]: () => json({ ok: true }) });
    expect(app.shows("id:device-iphone")).toBe(true);
    // No Pair button: that is the Mac's. A removed row says who removed it.
    expect(app.count("id:this-mac-devices >> id:pair-phone-row")).toBe(0);
    expect(app.texts().filter((t) => t === "removed by Brain")).toHaveLength(3);
    // Opened, a browser says which, where it paired from and when it was last seen.
    await app.press("id:device-web-1");
    await app.waitFor("id:device-web-1-detail");
    expect(app.texts()).toContain("Browser · Mewla 0.4.97");
    expect(app.texts().some((t) => t.startsWith("Paired ") && t.endsWith("from 203.0.113.9 · remote access"))).toBe(true);
    expect(app.shows("id:device-web-1-last-seen")).toBe(true);
    // One Clear for the three: each one's record is forgotten (never revoked), and the rows go.
    expect(app.texts()).toContain("Clear 3 removed");
    state.removed = [];
    await app.press("id:devices-clear-removed");
    await app.waitUntil(() => !app.shows("id:devices-clear-removed"));
    await app.waitUntil(() => sent(app, "DELETE").length === 3);
    expect(sent(app, "DELETE").map((body) => [body.device_id, body.removed]).sort()).toEqual([["gone-1", true], ["gone-2", true], ["gone-3", true]]);
    expect(app.texts().some((t) => t.startsWith("removed by"))).toBe(false);
    state.removed = [
      { id: "gone-1", name: "Mewla Web", removed_at: hoursAgo(1), removed_by: { session: "mh-1", name: "Brain" } },
    ];
  }, 40_000);

  test("Rename is in place: the name as typed is sent for the device, the row shows it after", async () => {
    const app = await phone({ [`PUT ${BASE}/devices`]: () => json({ ok: true }) });
    await app.press("id:device-iphone");
    await app.press("id:device-iphone-rename");
    await app.waitFor("id:device-iphone-name");
    await app.type("id:device-iphone-name", "Mum's iPhone");
    state.devices[0] = { ...state.devices[0], name: "Mum's iPhone" };
    await app.press("id:device-iphone-name-save");
    await app.waitUntil(() => sent(app, "PUT").length === 1);
    expect(sent(app, "PUT")[0]).toEqual({ device_id: "iphone", name: "Mum's iPhone" });
    await app.waitUntil(() => app.texts().includes("Mum's iPhone"));
    expect(app.shows("id:device-iphone-name")).toBe(false);
  }, 40_000);

  test("Revoke asks first, takes effect at once, and says so with Undo, which restores it", async () => {
    const app = await phone({ [`DELETE ${BASE}/devices`]: () => json({ ok: true }), [`POST ${BASE}/devices`]: () => json({ ok: true }) });
    const web = state.devices[1];
    await app.press("id:device-web-1");
    // Declined: nothing is sent.
    app.onDialog((dialog) => (dialog.title === "Revoke Chrome on macOS?" ? "Cancel" : null));
    await app.press("id:device-web-1-revoke");
    expect(sent(app, "DELETE")).toHaveLength(0);
    app.onDialog((dialog) => (dialog.title === "Revoke Chrome on macOS?" ? "Revoke" : null));
    state.devices = state.devices.filter((device) => device.id !== "web-1");
    await app.press("id:device-web-1-revoke");
    await app.waitUntil(() => sent(app, "DELETE").length === 1);
    expect(sent(app, "DELETE")[0]).toEqual({ device_id: "web-1" });
    await app.waitFor("id:device-revoked");
    expect(app.texts()).toContain("Revoked Chrome on macOS");
    expect(app.shows("id:device-web-1")).toBe(false);
    state.devices = [state.devices[0], web];
    await app.press("id:device-revoked-undo");
    await app.waitUntil(() => sent(app, "POST").length === 1);
    expect(sent(app, "POST")[0]).toEqual({ device_id: "web-1" });
    await app.waitFor("id:device-web-1");
    expect(app.shows("id:device-revoked")).toBe(false);
  }, 40_000);
});
