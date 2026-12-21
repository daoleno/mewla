import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, paired, pairedTwo, phoneHost } from "../testing/fixtures";

// Phones and apps (owner 12-20; 12-21 redesign, "这个编辑功能咋能做的如此粗糙": five grey lines, four black pills and a
// "Show apart" opened inside the row). The list is one row a device; a device is a page of its own: one fact a row,
// Rename in the platform's text field, Revoke access asked first and undone from a toast. Removed devices are their own
// group with a word to clear them, and no agent's name.
const APP = "../FakeDaemonApp.tsx";
const BASE = "http://127.0.0.1:1";
const json = (body: unknown) => ({ status: 200, body: JSON.stringify(body), headers: { "content-type": "application/json" } });
const hoursAgo = (hours: number) => new Date(Date.now() - hours * 3_600_000).toISOString();

const IPHONE = { id: "iphone", name: "iPhone", added_at: hoursAgo(30), last_seen_at: hoursAgo(2), app_platform: "ios", app_version: "0.4.95" };
const WEB = { id: "web-1", name: "Mewla Web", added_at: hoursAgo(5), last_seen_at: hoursAgo(1), app_platform: "web", app_version: "0.4.97", paired_from: { ip: "203.0.113.9", via: "remote access", user_agent: "Mozilla/5.0", browser: "Chrome on macOS" } };
const removedThree = () => [1, 2, 3].map((n) => ({ id: `gone-${n}`, name: "Mewla Web", removed_at: hoursAgo(1 + n / 10), removed_by: { session: "mh-1", name: "claude" } }));
const state = { devices: [IPHONE, WEB] as Record<string, unknown>[], removed: removedThree() as Record<string, unknown>[] };

async function phone(extra: Record<string, () => unknown> = {}) {
  state.devices = [IPHONE, WEB];
  state.removed = removedThree();
  const app = await open(APP, {
    platform: "android", storage: paired, host: phoneHost({ brain: {} }),
    network: { ...expoTokenService, [`GET ${BASE}/devices`]: () => json(state), ...extra } as never,
  });
  await app.waitFor("id:home-cat", { timeout: 10_000 });
  await app.press("id:home-cat");
  await app.waitFor("id:computer-page");
  await app.waitFor("id:device-web-1", { timeout: 10_000 });
  return app;
}
const sent = (app: Awaited<ReturnType<typeof phone>>, method: string) => app.requests().filter((r) => r.method === method && r.url === `${BASE}/devices`).map((r) => JSON.parse(String(r.body)));

describe("Phones and apps, on a phone", () => {
  test("one row a device: its name and when it was last active, a chevron, nothing opened inside it", async () => {
    const app = await phone();
    // No Pair button: that is the Mac's.
    expect(app.count("id:this-mac-devices >> id:pair-phone-row")).toBe(0);
    expect(app.shows("id:device-web-1-chevron")).toBe(true);
    expect(app.shows("id:device-iphone-chevron")).toBe(true);
    expect(app.texts()).toContain("1 h ago");
    // What it is, its version and its pairing are its page's, never lines under its name.
    expect(app.texts().some((t) => t.includes("Mewla 0.4.97") || t.includes("Chrome on macOS") || t.startsWith("Paired"))).toBe(false);
    expect(app.texts()).not.toContain("Show apart");
  }, 40_000);

  test("removed devices are a group of their own with a plain Clear, and never name the agent", async () => {
    const app = await phone({ [`DELETE ${BASE}/devices`]: () => json({ ok: true }) });
    await app.waitFor("id:devices-removed");
    expect(app.texts()).toContain("Removed");
    expect(app.count("id:devices-removed >> id:devices-clear-removed")).toBe(1);
    expect(app.texts()).toContain("Clear");
    expect(app.texts().some((t) => /claude|removed by/.test(t))).toBe(false);
    // One Clear for the three: each one's record is forgotten (never revoked), and the group goes.
    state.removed = [];
    await app.press("id:devices-clear-removed");
    await app.waitUntil(() => !app.shows("id:devices-removed"));
    await app.waitUntil(() => sent(app, "DELETE").length === 3);
    expect(sent(app, "DELETE").map((body) => [body.device_id, body.removed]).sort()).toEqual([["gone-1", true], ["gone-2", true], ["gone-3", true]]);
  }, 40_000);

  test("a device's page: its name, one fact a row, each once; Rename and Revoke access", async () => {
    const app = await phone();
    await app.press("id:device-web-1");
    await app.waitFor("id:device-page");
    expect(app.shows("id:device-header >> id:device-name")).toBe(true);
    const fact = (key: string) => app.accessibility(`id:device-fact-${key}`)?.label;
    expect(fact("kind")).toBe("Kind, Chrome on macOS");
    expect(fact("version")).toBe("Version, Mewla 0.4.97");
    expect(fact("from")).toBe("From, 203.0.113.9 · remote access");
    expect(fact("paired")?.startsWith("Paired, ")).toBe(true);
    expect(fact("seen")?.startsWith("Last seen, ")).toBe(true);
    // "Paired Nov 18" was said twice in the old detail: here each fact is said once.
    expect(app.texts().filter((t) => t === "Paired")).toHaveLength(1);
    expect(app.shows("id:device-rename")).toBe(true);
    expect(app.shows("id:device-revoke")).toBe(true);
    expect(app.texts()).toContain("Revoke access");
    await app.back();
    await app.waitFor("id:computer-page");
  }, 40_000);

  test("Rename is the platform's text field in an alert, the name in it; Cancel sends nothing", async () => {
    const app = await phone({ [`PUT ${BASE}/devices`]: () => json({ ok: true }) });
    await app.press("id:device-iphone");
    await app.waitFor("id:device-page");
    app.onDialog((dialog) => (dialog.title === "Rename" ? "Cancel" : null));
    await app.press("id:device-rename");
    await app.waitUntil(() => app.dialogs().some((dialog) => dialog.title === "Rename"));
    expect(app.dialogs().find((dialog) => dialog.title === "Rename")!.buttons).toEqual(["Cancel", "Save"]);
    // The name itself opens it too.
    await app.press("id:device-name");
    await app.waitUntil(() => app.dialogs().filter((dialog) => dialog.title === "Rename").length === 2);
    expect(sent(app, "PUT")).toHaveLength(0);
  }, 40_000);

  test("Revoke access asks first, takes effect at once, goes back to the list, and its toast's Undo restores it", async () => {
    const app = await phone({ [`DELETE ${BASE}/devices`]: () => json({ ok: true }), [`POST ${BASE}/devices`]: () => json({ ok: true }) });
    await app.press("id:device-web-1");
    await app.waitFor("id:device-page");
    // Declined: nothing is sent, the page stays.
    app.onDialog((dialog) => (dialog.title === "Revoke access for Mewla Web?" ? "Cancel" : null));
    await app.press("id:device-revoke");
    expect(sent(app, "DELETE")).toHaveLength(0);
    expect(app.shows("id:device-page")).toBe(true);
    app.onDialog((dialog) => (dialog.title === "Revoke access for Mewla Web?" ? "Revoke" : null));
    state.devices = [IPHONE];
    await app.press("id:device-revoke");
    await app.waitUntil(() => sent(app, "DELETE").length === 1);
    expect(sent(app, "DELETE")[0]).toEqual({ device_id: "web-1" });
    await app.waitFor("id:device-revoked");
    expect(app.shows("id:device-page")).toBe(false);
    expect(app.texts()).toContain("Revoked Mewla Web");
    expect(app.shows("id:device-web-1")).toBe(false);
    state.devices = [IPHONE, WEB];
    await app.press("id:device-revoked-undo");
    await app.waitUntil(() => sent(app, "POST").length === 1);
    expect(sent(app, "POST")[0]).toEqual({ device_id: "web-1" });
    await app.waitFor("id:device-web-1");
    expect(app.shows("id:device-revoked")).toBe(false);
  }, 40_000);

  // One current computer (AGENTS.md): another computer in use never shows this one's devices, nor its revoke's Undo.
  test("another computer in use shows its own devices only; the last computer's Undo does not follow", async () => {
    const LAB = "http://127.0.0.1:2";
    const app = await open(APP, {
      platform: "android", storage: pairedTwo, host: phoneHost({ brain: {} }),
      network: {
        ...expoTokenService,
        [`GET ${BASE}/devices`]: () => json({ devices: state.devices, removed: [] }),
        [`DELETE ${BASE}/devices`]: () => json({ ok: true }),
        [`GET ${LAB}/devices`]: () => json({ devices: [{ id: "lab-tablet", name: "Lab tablet", added_at: hoursAgo(40), last_seen_at: hoursAgo(3), app_platform: "android" }], removed: [] }),
      } as never,
    });
    state.devices = [IPHONE, WEB];
    await app.waitFor("id:home-cat", { timeout: 10_000 });
    await app.press("id:home-cat");
    await app.waitFor("id:device-web-1", { timeout: 10_000 });
    await app.press("id:device-web-1");
    await app.waitFor("id:device-page");
    app.onDialog((dialog) => (dialog.title === "Revoke access for Mewla Web?" ? "Revoke" : null));
    state.devices = [IPHONE];
    await app.press("id:device-revoke");
    await app.waitFor("id:device-revoked");
    // Lab becomes the computer in use (its page's Use), while Desk's Undo still stands.
    await app.press("id:computer-s2");
    await app.press("id:computer-detail-switch");
    await app.waitFor("id:home-cat", { timeout: 10_000 });
    await app.press("id:home-cat");
    await app.waitFor("id:device-lab-tablet", { timeout: 15_000 });
    expect(app.shows("id:device-iphone")).toBe(false);
    expect(app.shows("id:device-revoked")).toBe(false);
    state.devices = [IPHONE, WEB];
  }, 60_000);
});
