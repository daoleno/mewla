import { describe, expect, open, test } from "nsh/test";
import manifest from "../nsh.json";
import { expoTokenService, paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";
const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
const DAEMON_UPDATE = "GET http://127.0.0.1:1/daemon-update";
const apk = { version: "0.4.4", versionCode: 40400, fileName: "mewla-android-arm64-v0.4.4.apk", url: "https://github.com/daoleno/mewla/releases/download/v0.4.4/mewla-android-arm64-v0.4.4.apk", sha256: "c".repeat(64), size: 1000 };

/** The app on Desk; `appUpdate` is this app's update state, `computer` what Desk says of its Mewla. */
function setup(options: { appUpdate?: unknown; computer?: unknown } = {}) {
  const h = phoneHost({ brain: {} }, { "app.appUpdatePressed": () => undefined });
  return {
    platform: "android" as const,
    storage: paired,
    network: { ...expoTokenService, ...(options.computer ? { [DAEMON_UPDATE]: json(options.computer) } : {}) },
    host: { ...h, params: { ...h.params, ...(options.appUpdate ? { appUpdate: options.appUpdate } : {}) } },
  };
}

// This app's update (owner, 12-01: 「头像上提示点击引导去更新」): an ink dot on home's cat that leads straight to Settings,
// whose first row is the update; the red "needs you" dot wins over it, and a computer's update stays on its page.
describe("where a phone finds an update", () => {
  test("this app's update: the cat's dot leads straight to Settings and its Update; the dot goes once seen, the rows once installed", async () => {
    const app = await open(APP, setup({ appUpdate: { kind: "available", update: apk } }));
    await app.waitFor("id:home-cat-update", { timeout: 10_000 });
    await app.press("id:home-cat");
    // The update is About's, under this app's version (owner 12-17), never a card of its own.
    await app.waitFor("id:settings-about >> id:app-update");
    expect(app.shows(`text:${manifest.version} → 0.4.4`)).toBe(true);
    expect(app.count("id:app-update")).toBe(1);
    expect(app.texts().indexOf("About")).toBeLessThan(app.texts().indexOf(`${manifest.version} → 0.4.4`));
    await app.press("id:app-update-action");
    await app.waitUntil(() => app.host.posts().some((post) => post.name === "app.appUpdatePressed"));
    // Back is the computer page (the cat's own page), its Settings row still dotted; home's cat lets it go, seen.
    await app.press("id:page-back");
    await app.waitFor("id:computer-settings-update");
    await app.press("id:page-back");
    await app.waitFor("id:home-cat");
    await app.waitUntil(() => !app.shows("id:home-cat-update"));
    // Seen: the cat opens its computer page again.
    await app.press("id:home-cat");
    await app.waitFor("id:computer-settings-update");
    // Installed (the new build is current): the row's dot goes, and Settings' row is About's again.
    await app.host.send("app.appUpdate", { kind: "current" });
    await app.waitUntil(() => !app.shows("id:computer-settings-update"));
  }, 40_000);

  test("the version held down is copied with what runs, for support, and the row says so for a moment", async () => {
    const app = await open(APP, setup({ appUpdate: { kind: "current" } }));
    await app.waitFor("id:home-cat", { timeout: 10_000 });
    await app.press("id:home-cat");
    await app.press("id:computer-settings");
    await app.waitFor("text:Up to date");
    await app.longPress("id:settings-version");
    await app.waitUntil(() => app.clipboard()?.startsWith(`Mewla ${manifest.version}`) === true);
    expect(app.shows("text:Copied")).toBe(true);
    await app.waitFor(`text:${manifest.version}`, { timeout: 4_000 });
    // It only copied: nothing was looked for.
    expect(app.host.posts().some((post) => post.name === "app.appUpdatePressed")).toBe(false);
    await app.press("id:settings-version");
    await app.waitUntil(() => app.host.posts().some((post) => post.name === "app.appUpdatePressed"));
  }, 30_000);

  test("a newer release lights the cat again; none, or one installed, leaves it plain", async () => {
    const app = await open(APP, setup({ appUpdate: { kind: "current" } }));
    await app.waitFor("id:home-cat", { timeout: 10_000 });
    await app.wait(300);
    expect(app.shows("id:home-cat-update")).toBe(false);
    await app.host.send("app.appUpdate", { kind: "available", update: apk });
    await app.waitFor("id:home-cat-update");
    await app.host.send("app.appUpdate", { kind: "current" });
    await app.waitUntil(() => !app.shows("id:home-cat-update"));
    // Without a dot the cat is the computer page, as ever.
    await app.press("id:home-cat");
    await app.waitFor("id:computer-settings");
  }, 30_000);

  test("an update found after the page is open lights Settings' row, and a newer one lights it again", async () => {
    const app = await open(APP, setup({ appUpdate: { kind: "current" } }));
    await app.waitFor("id:home-cat", { timeout: 10_000 });
    await app.press("id:home-cat");
    await app.waitFor("id:computer-settings");
    expect(app.shows("id:computer-settings-update")).toBe(false);
    await app.host.send("app.appUpdate", { kind: "available", update: apk });
    await app.waitFor("id:computer-settings-update");
    await app.host.send("app.appUpdate", { kind: "current" });
    await app.waitUntil(() => !app.shows("id:computer-settings-update"));
    await app.host.send("app.appUpdate", { kind: "available", update: { ...apk, version: "0.4.5" } });
    await app.waitFor("id:computer-settings-update");
  }, 30_000);

  test("the app's code that waits, over the air: the same dot, its version and Restart; never up to date", async () => {
    const app = await open(APP, setup({ appUpdate: { kind: "packageReady", update: { version: "0.4.5" } } }));
    await app.waitFor("id:home-cat-update", { timeout: 10_000 });
    await app.press("id:home-cat");
    await app.waitFor("id:settings-about >> id:app-update");
    expect(app.shows(`text:${manifest.version} → 0.4.5`)).toBe(true);
    expect(app.shows("text:Restart")).toBe(true);
    expect(app.shows("text:Up to date")).toBe(false);
    await app.press("id:app-update-action");
    await app.waitUntil(() => app.host.posts().some((post) => post.name === "app.appUpdatePressed"));
    await app.host.send("app.appUpdate", { kind: "packageRestarting", version: "0.4.5" });
    await app.waitUntil(() => !app.shows("id:app-update-action"));
  }, 40_000);

  test("Restart with a file attached asks first, and Cancel keeps it; typed text alone, which is kept, does not ask", async () => {
    const pressed = (app: Awaited<ReturnType<typeof open>>) => app.host.posts().filter((post) => post.name === "app.appUpdatePressed").length;
    const brain = { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: 1_762_840_800_000, process_id: 4242 } };
    for (const attached of [true, false]) {
      const made = setup({ appUpdate: { kind: "packageReady", update: { version: "0.4.5" } } });
      const shared = [{ id: "b1", text: "", problem: null, assets: [{ uri: "file:///cache/share-in/b1/a.pdf", name: "a.pdf", mimeType: "application/pdf", size: 4096 }] }];
      const host = phoneHost({ brain }, {
        "app.appUpdatePressed": () => undefined, "share.take": () => (attached ? shared : []), "share.ack": () => undefined, "share.release": () => undefined,
        "files.upload": () => ({ status: 200, body: JSON.stringify({ path: "/state/uploads/a.pdf", name: "a.pdf" }) }), "files.thumbnail": () => null, "files.cancel": () => null,
      });
      const app = await open(APP, { ...made, host: { ...host, params: { ...host.params, appUpdate: { kind: "packageReady", update: { version: "0.4.5" } } } } });
      await app.waitFor("id:composer", { timeout: 15_000 });
      if (attached) await app.waitFor("id:attachment-upload-1", { timeout: 10_000 });
      else await app.type("id:composer", "half a thought");
      const asked: string[] = [];
      let answer = "Cancel";
      app.onDialog((dialog) => { asked.push(dialog.title ?? ""); return answer; });
      await app.press("id:home-cat");
      await app.waitFor("id:app-update-action", { timeout: 10_000 });
      await app.press("id:app-update-action");
      if (!attached) {
        await app.waitUntil(() => pressed(app) === 1);
        expect(asked).toEqual([]);
        continue;
      }
      await app.waitUntil(() => asked.length === 1);
      await app.wait(200);
      expect(pressed(app)).toBe(0);
      answer = "Restart";
      await app.press("id:app-update-action");
      await app.waitUntil(() => pressed(app) === 1);
      expect(asked).toEqual(["Restart Mewla now?", "Restart Mewla now?"]);
    }
  }, 60_000);

  test("the computer's update: its page has the update row; the cat has no dot and Settings' row none", async () => {
    const app = await open(APP, setup({ computer: { version: "0.4.3", supported: true, latest: "0.4.4" } }));
    await app.waitFor("id:home-cat", { timeout: 10_000 });
    await app.wait(500);
    expect(app.shows("id:home-cat-update")).toBe(false);
    await app.press("id:home-cat");
    await app.waitFor("text:Update available · 0.4.4");
    expect(app.shows("id:fix-update-optional-button")).toBe(true);
    expect(app.shows("id:computer-settings-update")).toBe(false);
  }, 30_000);

  test("Early updates: a switch in Labs where the host names the feed, kept on the phone; none on another build or an iPhone", async () => {
    const feed = "https://example.invalid/ota-android-0-early/latest.json";
    const phone = (platform: "android" | "ios", earlyFeed?: string) => {
      const made = setup({ appUpdate: { kind: "current" } });
      return { ...made, platform, host: { ...made.host, params: { ...made.host.params, ...(earlyFeed ? { earlyFeed } : {}) } } };
    };
    const settings = async (options: ReturnType<typeof phone>) => {
      const app = await open(APP, options);
      await app.waitFor("id:home-cat", { timeout: 10_000 });
      await app.press("id:home-cat");
      await app.press("id:computer-settings");
      await app.waitFor("id:settings-about");
      return app;
    };
    const app = await settings(phone("android", feed));
    expect(app.shows("text:Early updates")).toBe(true);
    expect(app.storage()["mewla:v1:early_updates"]).toBeUndefined();
    await app.press("id:labs-early");
    await app.waitUntil(() => app.storage()["mewla:v1:early_updates"] === "on");
    await app.press("id:labs-early");
    await app.waitUntil(() => app.storage()["mewla:v1:early_updates"] === undefined);
    expect((await settings(phone("android"))).shows("text:Early updates")).toBe(false);
    expect((await settings(phone("ios", feed))).shows("text:Early updates")).toBe(false);
  }, 60_000);

  test("a required update is the red dot alone", async () => {
    const app = await open(APP, setup({ appUpdate: { kind: "available", update: apk }, computer: { version: "0.0.1", supported: true, latest: "0.4.4" } }));
    await app.waitFor("id:home-cat-dot", { timeout: 10_000 });
    expect(app.shows("id:home-cat-update")).toBe(false);
  }, 20_000);
});
