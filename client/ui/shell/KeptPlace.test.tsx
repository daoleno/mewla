import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";

/** The app started with a place kept `agoMs` ago: Settings over the computer page, on computer `serverId`. */
function start(agoMs: number, serverId = "s1") {
  const kept = { serverId, at: Date.now() - agoMs, routes: [{ name: "home" }, { name: "computer" }, { name: "settings" }], beside: [], tray: false, cat: false };
  return open(APP, { platform: "android", storage: { ...paired, "mewla:v1:kept_place": JSON.stringify(kept) }, network: expoTokenService, host: phoneHost({ brain: {} }) });
}

// An update over the air starts the app's code again in place (update/packageUpdate.ts): the person is where they were.
describe("the place kept over a restart of the app's code", () => {
  test("the page open before is open after, Back leads where it did, and it is used once", async () => {
    const app = await start(1_500);
    await app.waitFor("id:settings-about", { timeout: 10_000 });
    expect(app.storage()["mewla:v1:kept_place"]).toBeFalsy();
    await app.press("id:page-back");
    await app.waitFor("id:computer-settings");
    await app.press("id:page-back");
    await app.waitFor("id:home-cat");
  }, 30_000);

  test("an earlier Brain thread open for reading is open after, and Current chat leads back", async () => {
    const kept = { serverId: "s1", at: Date.now() - 1_500, routes: [{ name: "home" }], beside: [], tray: false, cat: false, thread: "t-old" };
    const brain = { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: "2026-11-11T07:00:00.000Z" } };
    const app = await open(APP, { platform: "android", storage: { ...paired, "mewla:v1:kept_place": JSON.stringify(kept) }, network: expoTokenService, host: phoneHost({ brain }) });
    await app.waitFor("id:brain-past-thread", { timeout: 10_000 });
    expect(app.shows("id:composer")).toBe(false);
    await app.press("id:brain-current-thread");
    await app.waitFor("id:composer");
    expect(app.shows("id:brain-past-thread")).toBe(false);
  }, 30_000);

  test("one kept longer ago, or on another computer, is not: Brain opens", async () => {
    for (const app of [await start(60_000), await start(1_500, "s2")]) {
      await app.waitFor("id:home-cat", { timeout: 10_000 });
      await app.wait(300);
      expect(app.shows("id:settings-about")).toBe(false);
    }
  }, 30_000);
});
