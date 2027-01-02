import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../testing/fixtures";

// Mewla for Mac's zoom (client/DESIGN.md "Scale"): ⌘+, ⌘− and ⌘0 through the View menu, the whole app drawn at it.
const APP = "../FakeDaemonApp.tsx";
const KEY = "mewla:mac:window_zoom";
const brain = { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: "2026-11-11T07:00:00.000Z" } };
const pairing = { expires_at: "2099-01-01T00:00:00Z", daemon_id: "a".repeat(64), daemon_public_key: "b".repeat(64), local_link: "mewla://settings?p=local" };
const shell = { id: "w6", name: "shell", status: "running", cwd: "/home/me/mewla", command: "zsh", provider: "", updated_at: Date.now() };

function mac(devScript: Record<string, unknown> = {}) {
  const host = phoneHost({ brain, conversations: { "brain-host": [], w6: [] }, worker_sessions: [shell] }, { "app.pairing": () => pairing });
  return { ...host, params: { ...host.params, devScript } };
}

type App = Awaited<ReturnType<typeof open>>;
const start = async (storage: Record<string, string> = paired, width = 1440, devScript = {}) => {
  // The lights' room as mac.ts asks for it; headless draws no title bar of its own.
  const app = await open(APP, { platform: "macos", width, height: 900, storage, host: mac(devScript), modules: { "nsh/desktop": { titleBar: { height: 52, left: 79, right: 0 } } } });
  await app.waitFor("id:composer", { timeout: 15_000 });
  return app;
};
const press = async (app: App, ...keys: string[]) => {
  for (const key of keys) await app.keyboard.press(key);
};

describe("Mewla for Mac's zoom", () => {
  test("⌘+ and ⌘− step it, ⌘0 is the actual size, and the Mac remembers it", async () => {
    const app = await start();
    const shown = (zoom: number) => app.waitUntil(() => app.storage()[KEY] === String(zoom), { timeout: 5_000 });
    await press(app, "mod+plus", "mod+plus");
    await shown(1.25);
    await press(app, "mod+minus");
    await shown(1.1);
    await press(app, "mod+0", "mod+minus", "mod+minus");
    await shown(0.8);
    // The ends hold.
    await press(app, "mod+minus");
    await shown(0.8);
    await press(app, "mod+0");
    await shown(1);
    // "⌘+" as it is read, with Shift, from the message box too.
    await press(app, "mod+shift+plus");
    await shown(1.1);
    await app.type("id:composer", "hello");
    await press(app, "mod+shift+plus");
    await shown(1.25);
  }, 40_000);

  test("the next start is drawn at it from the first page; zoomed in far enough the window is the narrower layout", async () => {
    // 1440 at 2 is a 720 window: under the two-pane gate.
    const app = await start({ ...paired, [KEY]: "2" });
    expect(app.shows("id:left-pane")).toBe(false);
    await press(app, "mod+0");
    await app.waitFor("id:left-pane", { timeout: 5_000 });
  }, 40_000);

  test("what stands after the traffic lights follows them: they keep the system's size", async () => {
    const app = await start();
    const toggle = () => app.layout("id:pane-toggle-left")!;
    expect([toggle().x, toggle().width]).toEqual([92, 28]);
    await press(app, "mod+plus", "mod+plus");
    // On the screen, as `layout` reads: 28 drawn 35 wide, and 84 of the strip's own points in (core/mac/strip.ts).
    await app.waitUntil(() => toggle().width === 35, { timeout: 5_000 });
    expect(toggle().x).toBe(105);
  }, 40_000);

  test("Quick Chat opens as large on the screen as it is drawn, and follows the zoom while open", async () => {
    const app = await start({ ...paired, [KEY]: "1.25" }, 1440, { perch: true });
    await app.waitUntil(() => app.window("perch").state()?.visible === true, { timeout: 15_000 });
    const size = () => app.window("perch").state()!.bounds.size;
    expect([size().width, size().height]).toEqual([475, 724]);
    await press(app, "mod+0");
    await app.waitUntil(() => size().width === 380 && size().height === 579, { timeout: 5_000 });
  }, 40_000);

  test("the terminal is drawn at its own size times the zoom, and its own size stays as set", async () => {
    const app = await start({ ...paired, "mewla:terminal_font_size": "16" });
    await app.host.send("links.open", { url: "mewla://sessions/w6" });
    await app.waitFor("id:terminal-surface", { timeout: 10_000 });
    const size = () => (app.nativeProps("id:terminal-surface")?.props as { fontSize?: number } | undefined)?.fontSize;
    await app.waitUntil(() => size() === 16, { timeout: 5_000 });
    await press(app, "mod+plus", "mod+plus");
    await app.waitUntil(() => size() === 20, { timeout: 5_000 });
    expect(app.storage()["mewla:terminal_font_size"]).toBe("16");
  }, 40_000);
});
