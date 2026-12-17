import { describe, expect, open, test } from "nsh/test";
import { desktopArtifact } from "../../core/update/desktopUpdate";
import { paired, pairedTwo, phoneHost } from "../testing/fixtures";

// Mewla for Mac's own update, as the owner met it on 12-17 (v0.4.86 → v0.4.87): the button is the app's, whatever
// computer is current; a click is seen to work; Settings' version row checks and says where the update stands.
const APP = "../FakeDaemonApp.tsx";
const update = desktopArtifact("0.4.18");
const brain = { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: "2026-11-11T07:00:00.000Z" } };
// This Mac's daemon is Desk (its key "b…"): Lab is another computer.
const pairing = { expires_at: "2099-01-01T00:00:00Z", daemon_id: "a".repeat(64), daemon_public_key: "b".repeat(64), phone_address: "http://192.168.1.20:9876" };

function setup(appUpdate: unknown, extra: { storage?: Record<string, string>; settings?: boolean } = {}) {
  const base = phoneHost({ brain, conversations: { "brain-host": [] } }, { "app.pairing": () => pairing, "app.appUpdatePressed": () => undefined });
  const devScript = extra.settings ? { settings: "general" } : undefined;
  return { platform: "macos" as const, width: 1280, height: 800, storage: extra.storage ?? paired, host: { ...base, params: { ...base.params, appUpdate, ...(devScript ? { devScript } : {}) } } };
}

const pressed = (app: { host: { posts(): Array<{ name: string }> } }) => app.host.posts().filter((post) => post.name === "app.appUpdatePressed").length;

describe("Mewla for Mac's own update", () => {
  test("the Update button shows while another computer (Lab, not This Mac) is current: it is this app's update", async () => {
    const app = await open(APP, setup({ kind: "ready", update, fileName: "" }, { storage: pairedTwo }));
    await app.waitFor("id:left-pane >> id:update-button", { timeout: 15_000 });
    // The Mac's window opens on This Mac (Desk); the owner then picks Manjaro (here Lab).
    await app.host.send("links.open", { url: "mewla://sessions?serverId=s2" });
    await app.waitUntil(() => app.storage()["mewla:v1:current_server_id"] === "s2", { timeout: 10_000 });
    await app.waitFor("text:Lab", { timeout: 10_000 });
    await app.wait(300);
    expect(app.shows("id:left-pane >> id:update-button")).toBe(true);
  }, 30_000);

  test("a click is seen: the button stays, busy, with the download's share, and a second click does nothing", async () => {
    const app = await open(APP, setup({ kind: "ready", update, fileName: "" }));
    await app.waitFor("id:left-pane >> id:update-button", { timeout: 15_000 });
    await app.press("id:update-button");
    await app.waitUntil(() => pressed(app) === 1, { timeout: 5_000 });
    await app.host.send("app.appUpdate", { kind: "installing", update });
    await app.waitFor("id:update-button-busy", { timeout: 5_000 });
    expect(app.shows("id:update-button >> text:Updating")).toBe(true);
    await app.host.send("app.appUpdate", { kind: "installing", update, progress: 0.4 });
    await app.waitFor("id:update-button >> text:Updating 40%", { timeout: 5_000 });
    const second = await app.press("id:update-button").then(() => "pressed", (error: Error) => error.message);
    expect(second).toContain("disabled");
    expect(pressed(app)).toBe(1);
    // It failed: Update again, and Settings says why.
    await app.host.send("app.appUpdate", { kind: "failed", update, message: "download update: unexpected EOF" });
    await app.waitFor("id:update-button >> text:Update", { timeout: 5_000 });
    expect(app.shows("id:update-button-busy")).toBe(false);
  }, 30_000);

  test("Settings › version: Check for updates, busy while it looks, Up to date, the download, Restart to update, Try again with why", async () => {
    const app = await open(APP, setup({ kind: "current" }, { settings: true }));
    await app.waitUntil(() => app.window("mewla-settings").state()?.visible === true, { timeout: 15_000 });
    const row = "id:mac-settings >> id:mac-settings-version";
    await app.waitFor(`${row} >> id:mac-settings-update`, { timeout: 10_000 });
    expect(app.shows(`${row} >> text:Check for updates`)).toBe(true);
    expect(app.shows(`${row} >> text:Up to date`)).toBe(true);
    await app.press("id:mac-settings >> id:mac-settings-update");
    await app.waitUntil(() => pressed(app) === 1, { timeout: 5_000 });

    await app.host.send("app.appUpdate", { kind: "checking" });
    await app.waitUntil(() => !app.shows(`${row} >> text:Up to date`), { timeout: 5_000 });
    await app.waitFor(`${row} >> id:mac-settings-update-ring`, { timeout: 5_000 });

    await app.host.send("app.appUpdate", { kind: "downloading", update, progress: 0.42 });
    await app.waitFor(`${row} >> text:Downloading 42%`, { timeout: 5_000 });
    expect(app.shows(`${row} >> id:mac-settings-update`)).toBe(false);

    await app.host.send("app.appUpdate", { kind: "ready", update, fileName: "" });
    await app.waitFor(`${row} >> text:Restart to update`, { timeout: 5_000 });
    expect(app.shows(`${row} >> text:0.4.18 ready`)).toBe(true);
    await app.press("id:mac-settings >> id:mac-settings-update");
    await app.waitUntil(() => pressed(app) === 2, { timeout: 5_000 });

    await app.host.send("app.appUpdate", { kind: "failed", update, message: "Mewla 0.4.18 did not start; still on 0.4.17" });
    await app.waitFor(`${row} >> text:Try again`, { timeout: 5_000 });
    expect(app.shows(`${row} >> text:Mewla 0.4.18 did not start; still on 0.4.17`)).toBe(true);

    await app.host.send("app.appUpdate", { kind: "checkFailed" });
    await app.waitFor(`${row} >> text:Couldn't check for updates`, { timeout: 5_000 });
  }, 40_000);
});
