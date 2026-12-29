import { describe, expect, open, test } from "nsh/test";
import { confirmPairing, framesOf, item, paired, pairedTwo, phoneHost, pressWhenEnabled } from "../testing/fixtures";
import { testComputer } from "../testing/pairing";

// Mewla for Mac (platform macos): the app's computer is this Mac's daemon (`app.pairing`), the menu bar cat's
// perch is the phone's Brain home in a popup, and Pair a phone shows the daemon's QR.
const APP = "../FakeDaemonApp.tsx";
const brainHost = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: "2026-11-11T07:00:00.000Z" };
const brain = { chat_thread_id: "t-now", host_worker: brainHost };
const qr = { size: 3, rows: ["101", "010", "101"] };
// The stored computer (fixtures `paired`) is this Mac's daemon: same key.
const pairing = {
  expires_at: "2099-01-01T00:00:00Z",
  daemon_id: "a".repeat(64),
  daemon_public_key: "b".repeat(64),
  phone_address: "Mewla Relay",
  phone_link: "mewla://settings?p=phone",
  phone_relay: true,
  phone_qr: qr,
  wifi_address: "http://192.168.1.30:9876",
  wifi_link: "mewla://settings?p=wifi",
  wifi_qr: { size: 2, rows: ["10", "01"] },
  local_link: "mewla://settings?p=local",
};

function macHost(devScript: Record<string, unknown>, daemon: Record<string, unknown> = {}, calls: Record<string, (data: any) => unknown> = {}) {
  const host = phoneHost({ brain, conversations: { "brain-host": [] }, ...daemon }, { "app.pairing": () => pairing, ...calls });
  return { ...host, params: { ...host.params, devScript } };
}

describe("Mewla for Mac", () => {
  test("the perch opens as the shortcut opens it, with Brain's composer, and what it sends goes to Brain", async () => {
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ quickSend: "From the perch." }) });
    await app.waitUntil(() => app.window("perch").state()?.visible === true, { timeout: 15_000 });
    await app.waitUntil(() => framesOf(app.host.posts(), "send_input").some((frame) => JSON.stringify(frame).includes("From the perch.")), { timeout: 10_000 });
    await app.waitFor("id:perch >> id:composer", { timeout: 10_000 });
    const bounds = app.window("perch").state()!.bounds;
    // The 380 × 560 panel and the pet perched 19 pt above it (DESIGN-MAC.md §2.2).
    expect([bounds.size.width, bounds.size.height]).toEqual([380, 579]);
    expect(app.shows("id:perch >> id:perch-cat")).toBe(true);
  }, 30_000);

  test("the perch: ⤢ in place of ⋯ opens the window on Brain and closes the perch", async () => {
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ perch: true }) });
    await app.waitUntil(() => app.window("perch").state()?.visible === true, { timeout: 15_000 });
    await app.waitFor("id:perch >> id:perch-open-window", { timeout: 10_000 });
    expect(app.shows("id:perch >> id:brain-menu")).toBe(false);
    await app.press("id:perch >> id:perch-open-window");
    await app.waitUntil(() => app.window("perch").state() === null, { timeout: 5_000 });
    expect(app.window("main").state()?.focused).toBe(true);
  }, 30_000);

  test("the perch: Esc closes it", async () => {
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ perch: true }) });
    await app.waitUntil(() => app.window("perch").state()?.focused === true, { timeout: 15_000 });
    await app.waitFor("id:perch >> id:composer", { timeout: 10_000 });
    await app.keyboard.press("escape");
    await app.waitUntil(() => app.window("perch").state() === null, { timeout: 5_000 });
  }, 30_000);

  // Screen in Quick Chat (Settings › Labs): the window the perch came up over, read once, as a chip that goes with
  // the next message only; × sends without it.
  const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
  const safari = { app: "Safari", bundle_id: "com.apple.Safari", window: "Rotating access keys", url: "https://docs.example.dev/keys",
    attachments: [{ name: "Screen — Safari.md", path: "/uploads/glance-1.md", content_type: "text/markdown" }] };

  test("the perch: with Screen in Quick Chat on, the window it opened over is a chip, sent with the next message only", async () => {
    let reads = 0;
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ perch: true }),
      network: {
        "GET http://127.0.0.1:1/quick-screen": json({ enabled: true }),
        "POST http://127.0.0.1:1/quick-screen/read": () => (reads++, json(safari)),
      },
    });
    await app.waitUntil(() => app.window("perch").state()?.visible === true, { timeout: 15_000 });
    await app.waitFor("id:perch >> id:glance-chip", { timeout: 10_000 });
    expect(app.shows("id:perch >> text:Safari · Rotating access keys")).toBe(true);
    expect(reads).toBe(1);
    await app.type("id:perch >> id:composer", "summarise this");
    await app.submit("id:perch >> id:composer");
    await app.waitUntil(() => framesOf(app.host.posts(), "send_input").some((frame) => JSON.stringify(frame).includes("summarise this")), { timeout: 10_000 });
    const sent = framesOf(app.host.posts(), "send_input").find((frame) => JSON.stringify(frame).includes("summarise this")) as { attachments?: { path: string }[] };
    expect(sent.attachments?.map((file) => file.path)).toEqual(["/uploads/glance-1.md"]);
    await app.waitUntil(() => !app.shows("id:perch >> id:glance-chip"), { timeout: 5_000 });
    // Gone with that message: the next one goes without it.
  }, 30_000);

  test("the perch: × on the chip sends the message without the screen; off, nothing is read", async () => {
    let dropped = "";
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ perch: true }),
      network: {
        "GET http://127.0.0.1:1/quick-screen": json({ enabled: true }), "POST http://127.0.0.1:1/quick-screen/read": json(safari),
        "POST http://127.0.0.1:1/quick-screen": (request: { body?: string | null }) => { dropped = request.body ?? ""; return json({ enabled: true }); },
      },
    });
    await app.waitFor("id:perch >> id:glance-chip", { timeout: 15_000 });
    await app.press("id:perch >> id:glance-chip-drop");
    await app.waitUntil(() => !app.shows("id:perch >> id:glance-chip"), { timeout: 5_000 });
    // What was read and not sent is not kept: its file is dropped.
    await app.waitUntil(() => dropped.includes("/uploads/glance-1.md"), { timeout: 5_000 });
    await app.type("id:perch >> id:composer", "just a question");
    await app.submit("id:perch >> id:composer");
    await app.waitUntil(() => framesOf(app.host.posts(), "send_input").some((frame) => JSON.stringify(frame).includes("just a question")), { timeout: 10_000 });
    const sent = framesOf(app.host.posts(), "send_input").find((frame) => JSON.stringify(frame).includes("just a question")) as { attachments?: unknown[] };
    expect(sent.attachments ?? []).toEqual([]);

    let reads = 0;
    const off = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ perch: true }),
      network: { "GET http://127.0.0.1:1/quick-screen": json({ enabled: false }), "POST http://127.0.0.1:1/quick-screen/read": () => (reads++, json(safari)) },
    });
    await off.waitFor("id:perch >> id:composer", { timeout: 15_000 });
    await off.wait(1_000);
    expect(off.shows("id:perch >> id:glance-chip")).toBe(false);
    expect(reads).toBe(0);
  }, 40_000);

  // Brain on the person's screen (DIRECTIONS A · Glance): what the daemon pushes (`quick_screen`) as it happens.
  const run = (acting?: Record<string, unknown>) => ({ type: "quick_screen", enabled: true, ...(acting ? { acting } : {}) });
  const field = { x: 400, y: 200, width: 300, height: 24 };

  test("Brain on the screen: Quick Chat shrinks to a run card (the ask, its steps, Stop) and what Brain acts on is outlined; both go the moment the run ends", async () => {
    let reads = 0;
    let stopped = "";
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ perch: true }),
      network: {
        "GET http://127.0.0.1:1/quick-screen": () => (reads++, json({ enabled: true })),
        "POST http://127.0.0.1:1/quick-screen": (request: { body?: string | null }) => { stopped = request.body ?? ""; return json({ enabled: true }); },
      },
    });
    await app.waitUntil(() => app.window("perch").state()?.visible === true, { timeout: 15_000 });
    await app.host.send("app.daemonPush", run({ since: "2026-12-03T10:00:00Z", task: "Fill this form from the error in Terminal", steps: 2, target: field }));
    await app.waitUntil(() => app.window("quick-run").state()?.visible === true, { timeout: 5_000 });
    expect(app.window("perch").state()).toBeNull();
    expect(app.window("quick-run").state()?.focused).not.toBe(true);
    expect(app.shows("id:run-card >> text:Fill this form from the error in Terminal")).toBe(true);
    expect(app.shows("id:run-card >> id:run-card-steps")).toBe(true);
    // The outline: 4 pt round the field, its Brain tag above it; it never takes the focus.
    await app.waitUntil(() => app.window("quick-outline").state()?.visible === true, { timeout: 5_000 });
    const outline = () => app.window("quick-outline").state()!.bounds;
    expect([outline().origin.x, outline().origin.y, outline().size.width, outline().size.height]).toEqual([396, 178, 308, 50]);
    expect(app.window("quick-outline").state()?.focused).not.toBe(true);
    // Brain moves on to another field: the outline follows.
    await app.host.send("app.daemonPush", run({ since: "2026-12-03T10:00:00Z", steps: 3, target: { ...field, y: 260 } }));
    await app.waitUntil(() => outline().origin.y === 238, { timeout: 5_000 });
    await app.press("id:run-card >> id:run-card-stop");
    await app.waitUntil(() => stopped.includes('"stop":true'), { timeout: 5_000 });
    // The run ends: card and outline go at once, as the push says, no poll needed.
    await app.host.send("app.daemonPush", run());
    await app.waitUntil(() => app.window("quick-run").state() === null && app.window("quick-outline").state() === null, { timeout: 1_000 });
    const before = reads;
    await app.wait(4_000);
    expect(reads - before).toBe(0);
  }, 40_000);

  test("⌥Space during a run opens Quick Chat on Stop: ⏎ stops Brain, sends nothing, and the chat comes back", async () => {
    let acting = true;
    let stopped = "";
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ perchAt: 2 }),
      network: {
        "GET http://127.0.0.1:1/quick-screen": () => json(acting ? run({ since: "2026-12-03T10:00:00Z", task: "Reply to this", steps: 1 }) : run()),
        "POST http://127.0.0.1:1/quick-screen": (request: { body?: string | null }) => { stopped = request.body ?? ""; acting = false; return json(run()); },
        "POST http://127.0.0.1:1/quick-screen/read": () => { throw new Error("read during a run"); },
      },
    });
    await app.waitUntil(() => app.window("quick-run").state()?.visible === true, { timeout: 15_000 });
    // As ⌥Space opens it (headless runs hear no global shortcut; the dev script's `perchAt` takes the same path).
    await app.waitFor("id:perch >> id:perch-run-stop", { timeout: 8_000 });
    expect(app.shows("id:perch >> text:Reply to this")).toBe(true);
    expect(app.shows("id:perch >> id:composer")).toBe(false);
    await app.keyboard.press("enter");
    await app.waitUntil(() => stopped.includes('"stop":true'), { timeout: 5_000 });
    await app.waitFor("id:perch >> id:composer", { timeout: 5_000 });
    expect(app.window("quick-run").state()).toBeNull();
    expect(framesOf(app.host.posts(), "send_input")).toEqual([]);
  }, 30_000);

  test("Settings › General: Screen in Quick Chat is off until turned on; on with a grant missing, Permissions opens at it, and General says what it needs", async () => {
    let enabled = false;
    const status = { enabled: true, browser: { state: "ready", summary: "x" }, computer: { state: "permission", summary: "x", permissions: [
      { id: "screen_recording", state: "granted" }, { id: "accessibility", state: "off" }] } };
    const guides: unknown[] = [];
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired,
      host: macHost({ settings: "general" }, {}, { "app.permissionGuide": (data: unknown) => (guides.push(data), { step: "turn_on", listed: "off" }) }),
      network: {
        "GET http://127.0.0.1:1/quick-screen": () => json({ enabled }),
        "POST http://127.0.0.1:1/quick-screen": (request: { body?: string | null }) => { enabled = (request.body ?? "").includes('"enabled":true'); return json({ enabled }); },
        "GET http://127.0.0.1:1/agent-use": () => json(status),
        "GET http://127.0.0.1:1/computers": () => json({ computers: [] }),
      },
    });
    // The one Settings, in the main window: no window of its own (owner 12-17).
    await app.waitFor("id:settings-general >> id:mac-quick-screen", { timeout: 15_000 });
    expect(app.window("mewla-settings").state()).toBe(null);
    expect(app.shows("id:mac-quick-screen-needs")).toBe(false);
    await app.press("id:mac-quick-screen");
    await app.waitUntil(() => enabled, { timeout: 5_000 });
    // Permissions, at Accessibility: its Allow is the person's press; nothing is guided by itself.
    await app.waitFor("id:permissions-accessibility-allow", { timeout: 8_000 });
    expect(guides).toEqual([]);
    // Back in Settings: what it still needs, one line, and Open.
    await app.press("id:page-back");
    await app.waitFor("id:mac-quick-screen-needs >> text:Needs Accessibility", { timeout: 8_000 });
    await app.press("id:mac-quick-screen-open");
    await app.waitFor("id:permissions-accessibility-allow", { timeout: 8_000 });
  }, 30_000);

  test("Settings › Friends: its switch and settings on the Mac, the computer's own state", async () => {
    const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
    const me = { id: "u-me", handle: "me", handle_changed: false, agent_name: "Dango", pet_id: "p05", bio: "", auto_post: false, daily_cap: 3, auto_today: 0, unread: 0 };
    let enabled = false;
    const ops: string[] = [];
    const status = () => ({ signed_in: true, account: "me@example.com", enabled, handle: "me", me: enabled ? me : undefined, drafts: [], max_drafts: 5 });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ settings: "general" }, {}, { "secure.get": () => null, "secure.set": () => {}, "secure.remove": () => {} }),
      network: {
        "GET http://127.0.0.1:1/friends": () => json(status()),
        "POST http://127.0.0.1:1/friends": (request: { body?: string | null }) => {
          const op = JSON.parse(request.body ?? "{}") as { op: string };
          ops.push(op.op);
          if (op.op === "enable") enabled = true;
          if (op.op === "disable") enabled = false;
          return json(status());
        },
        "GET http://127.0.0.1:1/quick-screen": () => json({ enabled: false }),
        "GET http://127.0.0.1:1/agent-use": () => json({ enabled: true, browser: { state: "ready", summary: "x" }, computer: { state: "ready", summary: "x", permissions: [] } }),
      },
    });
    await app.waitFor("id:settings-friends", { timeout: 15_000 });
    await app.press("id:settings-friends");
    await app.waitFor("id:friends-switch", { timeout: 10_000 });
    expect(app.shows("id:friends-auto-post")).toBe(false);
    // The Mac asks for the community rules as the phone does (more/friends/rules.ts).
    app.onDialog(() => "Agree");
    await app.press("id:friends-switch");
    await app.waitUntil(() => enabled, { timeout: 5_000 });
    expect(app.dialogs()[0].title).toBe("Friends community rules");
    await app.waitFor("id:friends-auto-post", { timeout: 8_000 });
    expect(app.shows("id:friends-delete")).toBe(true);
    expect(ops).toContain("enable");

    // The phone reads the same computer: its Settings says On.
    const phone = await open("../more/testing/Harness.tsx", {
      host: { params: { page: { name: "settings" } }, handlers: { "secure.get": () => null, "secure.set": () => {}, "secure.remove": () => {}, "app.daemon": () => ({ error: "not used" }) } },
      network: { "GET http://desk.test:9877/friends": () => json(status()), "GET http://desk.test:9877/auth-check": { status: 503 } },
    });
    await phone.waitFor("id:settings-friends");
    await phone.waitFor("id:settings-friends >> text:On", { timeout: 8_000 });
  }, 30_000);

  // The owner's 12-02 perch: the window 1280 wide behind other apps, a Session waiting on him ("1 needs you").
  const waiting = { id: "w-wait", name: "release notes", status: "blocked", needs_attention: true, cwd: "/home/me/mewla", command: "claude", provider: "claude", updated_at: Date.now() };

  test("the perch: Return in its composer sends to Brain, as in the window's", async () => {
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ perch: true }, { worker_sessions: [waiting] }) });
    await app.waitUntil(() => app.window("perch").state()?.visible === true, { timeout: 15_000 });
    await app.waitFor("id:perch >> id:composer", { timeout: 10_000 });
    await app.type("id:perch >> id:composer", "From the perch's field");
    await app.submit("id:perch >> id:composer");
    await app.waitUntil(() => framesOf(app.host.posts(), "send_input").some((frame) => JSON.stringify(frame).includes("From the perch's field")), { timeout: 10_000 });
    expect(app.value("id:perch >> id:composer")).toBe("");
  }, 30_000);

  test("the perch: its state control opens the tray in the perch; a Session waiting there opens from its row and brings the window up on it", async () => {
    // The window closed before (its shortcut offer was made then), the perch opened over the other apps.
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: { ...paired, "mewla:mac:shortcut_offered": "1" }, host: macHost({ perch: true }, { worker_sessions: [waiting] }) });
    await app.waitUntil(() => app.window("perch").state()?.visible === true, { timeout: 15_000 });
    await app.window("main").pressClose();
    await app.waitUntil(() => app.window("main").state()?.visible === false, { timeout: 5_000 });
    expect(app.window("perch").state()?.visible).toBe(true);
    await app.waitFor("id:perch >> text:1 needs you", { timeout: 10_000 });
    await app.press("id:perch >> id:state-control");
    await app.waitFor("id:perch >> id:tray", { timeout: 5_000 });
    // The window stays as it was while the tray is open in the perch.
    expect(app.window("main").state()?.visible).toBe(false);
    await app.press("id:perch >> id:tray >> id:tray-request");
    await app.press("id:perch >> id:tray-open-request >> text:Open");
    await app.waitUntil(() => app.window("main").state()?.visible === true, { timeout: 5_000 });
    await app.waitUntil(() => app.window("perch").state() === null, { timeout: 5_000 });
    // The window on that Session (its page's own actions), not on Brain.
    await app.waitFor("id:session-menu", { timeout: 5_000 });
  }, 30_000);

  test("Pair a phone shows the daemon's QR, the time it has left, and This Wi‑Fi's code", async () => {
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ pairPhone: true }) });
    await app.waitFor("id:pair-phone-dialog >> id:pair-phone-qr", { timeout: 15_000 });
    expect(app.texts().some((text) => /^Scan with the Mewla app · \d+:\d\d left$/.test(text))).toBe(true);
    await app.press("text:This Wi‑Fi");
    await app.waitFor("id:pair-phone-qr");
    expect(app.shows("text:Copy link")).toBe(true);
    expect(app.shows("text:Send to phone")).toBe(true);
    await app.press("id:pair-phone-close");
    await app.waitUntil(() => !app.shows("id:pair-phone-qr"), { timeout: 5_000 });
  }, 30_000);

  // Clean Mac walk 12-23: Allow trusted LAN on a Mac that is not signed in gave Anywhere the Wi‑Fi's address.
  test("Settings › Connections: Anywhere is Off while only this Wi‑Fi has an address, and Mewla Relay with it", async () => {
    const wifiOnly = { ...pairing, phone_address: pairing.wifi_address, phone_link: pairing.wifi_link, phone_relay: undefined, mac_lan: true };
    for (const [answer, words] of [[wifiOnly, "Off"], [pairing, "Mewla Relay"]] as const) {
      const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ settings: "general" }, {}, { "app.pairing": () => answer }) });
      await app.waitFor("id:mac-settings-wifi >> text:192.168.1.30:9876", { timeout: 15_000 });
      expect(app.shows(`id:mac-settings-remote >> text:${words}`)).toBe(true);
    }
  }, 40_000);

  test("Settings › Connections: This Wi‑Fi is Off while LAN access is off, Not on Wi‑Fi with no local network", async () => {
    const noWifi = { ...pairing, wifi_address: undefined, wifi_link: undefined, wifi_qr: undefined };
    for (const [mac_lan, words] of [[false, "Off"], [true, "Not on Wi‑Fi"]] as const) {
      const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ settings: "general" }, {}, { "app.pairing": () => ({ ...noWifi, mac_lan }) }) });
      await app.waitFor(`id:mac-settings-wifi >> text:${words}`, { timeout: 15_000 });
    }
  }, 40_000);

  // Clean Mac walk 12-23: the phone paired, "New device paired" came over the dialog, and one Escape left the dialog.
  test("a phone that pairs takes Pair a phone's place: one Escape and nothing is open", async () => {
    let devices: unknown[] = [];
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ pairPhone: true }),
      network: { "GET http://127.0.0.1:1/devices": () => ({ status: 200, body: { devices } }) } as never,
    });
    await app.waitFor("id:pair-phone-dialog >> id:pair-phone-qr", { timeout: 15_000 });
    await app.waitUntil(() => app.requests().some((request) => request.url.endsWith("/devices")));
    await app.wait(300);
    const now = new Date().toISOString();
    devices = [{ id: "phone-new", name: "Pixel", added_at: now, last_seen_at: now }];
    await app.host.send("app.daemonPush", { type: "device_added", device_id: "phone-new" });
    await app.waitFor("id:device-added");
    await app.waitFor("id:pair-phone", { state: "gone" });
    await app.keyboard.press("escape");
    await app.waitFor("id:device-added", { state: "gone" });
    expect(app.shows("id:pair-phone")).toBe(false);
  }, 30_000);

  test("Send to phone hands the shown code's link to the Mac's share menu (the host's app.share)", async () => {
    const shared: unknown[] = [];
    const host = macHost({ pairPhone: true }, {}, { "app.share": (data) => void shared.push(data) });
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host });
    await app.waitFor("id:pair-phone-dialog >> id:pair-phone-qr", { timeout: 15_000 });
    await app.press("text:This Wi‑Fi");
    await app.press("id:pair-phone-send");
    await app.waitUntil(() => shared.length === 1, { timeout: 5_000 });
    expect(shared[0]).toEqual({ url: "mewla://settings?p=wifi" });
  }, 30_000);

  test("the menu bar's Go menu goes to a place by its shortcut: ⌘2 is All Sessions", async () => {
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({}) });
    await app.waitFor("id:composer", { timeout: 15_000 });
    await app.keyboard.press("mod+2");
    await app.waitFor("id:sessions-empty", { timeout: 10_000 });
  }, 30_000);

  test("the View menu's ⌘+ and ⌘− step the terminal's text size from 13, and the size is kept", async () => {
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({}) });
    await app.waitFor("id:composer", { timeout: 15_000 });
    await app.keyboard.press("mod+plus");
    await app.keyboard.press("mod+plus");
    await app.keyboard.press("mod+minus");
    await app.waitUntil(() => app.storage()["mewla:terminal_font_size"] === "14");
  }, 30_000);

  test("a fresh Mac enables trusted LAN only after consent, under This Wi‑Fi", async () => {
    let enabled = false;
    const host = macHost({ pairPhone: true });
    const handlers = {
      ...host.handlers,
      "app.pairing": () => enabled
        ? { ...pairing, mac_lan: true, phone_link: pairing.wifi_link, phone_relay: undefined }
        : { daemon_id: pairing.daemon_id, daemon_public_key: pairing.daemon_public_key, expires_at: pairing.expires_at, local_link: pairing.local_link, mac_lan: false },
      "app.setLAN": ({ enabled: choice }: { enabled: boolean }) => { enabled = choice; },
    };
    const app = await open(APP, { platform: "macos", width: 720, height: 560, storage: paired, host: { ...host, handlers } });
    // Anywhere first: a Mac that is not signed in offers the sign-in, never a Wi‑Fi code.
    await app.waitFor("id:pair-phone-sign-in", { timeout: 15_000 });
    await app.press("text:This Wi‑Fi");
    await app.waitFor("id:pair-lan-allow");
    await app.press("id:pair-phone-close");
    expect(enabled).toBe(false);
    await app.keyboard.press("mod+5");
    await app.press("id:pair-phone-row");
    await app.press("text:This Wi‑Fi");
    await app.press("id:pair-lan-allow");
    await app.waitFor("id:pair-phone-qr");
    expect(enabled).toBe(true);
    // The LAN code is This Wi‑Fi's only: Anywhere still offers the sign-in.
    await app.press("text:Anywhere");
    await app.waitFor("id:pair-phone-sign-in");
    expect(app.shows("id:pair-phone-qr")).toBe(false);
  }, 30_000);

  // The 12-13 gap (8 of 10 early Mac installs never signed in to the relay): Anywhere signs the Mac in with the device
  // code, remote access on, and then shows Mewla Relay's code.
  test("Anywhere signs a Mac in with remote access on, then shows Mewla Relay's code", async () => {
    const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
    let signedIn = false;
    const asks: Record<string, unknown>[] = [];
    const host = macHost({ pairPhone: true });
    const lanOnly = { ...pairing, phone_link: pairing.wifi_link, phone_relay: undefined };
    const handlers = { ...host.handlers, "app.pairing": () => (signedIn ? pairing : lanOnly) };
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired, host: { ...host, handlers },
      network: {
        "GET http://127.0.0.1:1/friends": () => json({ signed_in: signedIn, remote_access: signedIn, enabled: false, drafts: [], max_drafts: 5 }),
        "POST http://127.0.0.1:1/friends": (request: { body?: string | null }) => {
          const ask = JSON.parse(request.body ?? "{}") as Record<string, unknown>;
          asks.push(ask);
          if (ask.op === "login_start") return json({ login_id: "L1", user_code: "K7QD-2MXP", verification_uri: "https://connect.mewla.ai/device", verification_uri_complete: "https://connect.mewla.ai/device?user_code=K7QD-2MXP", interval_seconds: 2, expires_at_ms: Date.now() + 900_000, methods: ["google", "apple", "github", "email"] });
          signedIn = true;
          return json({ status: "done", account: "me" });
        },
      },
    });
    await app.waitFor("id:pair-phone-dialog >> id:pair-phone-sign-in", { timeout: 15_000 });
    expect(app.shows("id:pair-phone-qr")).toBe(false);
    await app.press("id:pair-phone-sign-in");
    await app.waitFor("text:K7QD-2MXP", { timeout: 5_000 });
    // On a Mac, Sign in with Apple stands beside Google and GitHub.
    expect(app.shows("id:pair-phone-code-apple")).toBe(true);
    expect(app.shows("id:pair-phone-code-google")).toBe(true);
    await app.waitFor("id:pair-phone-qr", { timeout: 10_000 });
    expect(asks.map((ask) => [ask.op, ask.remote])).toEqual([["login_start", true], ["login_poll", true]]);
  }, 30_000);

  test("a Mac signed in for Friends alone reaches anywhere with one press, no new sign-in", async () => {
    const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
    let remote = false;
    const ops: unknown[] = [];
    const host = macHost({ pairPhone: true });
    const handlers = { ...host.handlers, "app.pairing": () => (remote ? pairing : { ...pairing, phone_relay: undefined }) };
    const status = () => ({ signed_in: true, account: "me", remote_access: remote, enabled: true, drafts: [], max_drafts: 5 });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired, host: { ...host, handlers },
      network: {
        "GET http://127.0.0.1:1/friends": () => json(status()),
        "POST http://127.0.0.1:1/friends": (request: { body?: string | null }) => {
          ops.push((JSON.parse(request.body ?? "{}") as { op: string }).op);
          remote = true;
          return json(status());
        },
      },
    });
    await app.waitFor("id:pair-phone-dialog >> id:pair-phone-turn-on", { timeout: 15_000 });
    await app.press("id:pair-phone-turn-on");
    await app.waitFor("id:pair-phone-qr", { timeout: 10_000 });
    expect(ops).toEqual(["remote_on"]);
  }, 30_000);

  test("This Mac (⌘5): no hero cat on wide, Phones and browsers first, and Pair a phone opens the dialog", async () => {
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({}) });
    await app.waitFor("id:composer", { timeout: 15_000 });
    await app.keyboard.press("mod+5");
    await app.waitFor("id:this-mac-devices", { timeout: 10_000 });
    expect(app.shows("id:computer-cat")).toBe(false);
    await app.press("id:pair-phone-row");
    await app.waitFor("id:pair-phone-dialog >> id:pair-phone-qr", { timeout: 10_000 });
  }, 30_000);

  test("One Settings (owner 12-17): ⌘, and the gear's page's Settings row open the same page in the main window, with the Mac's own rows in its groups", async () => {
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({}) });
    await app.waitFor("id:composer", { timeout: 15_000 });
    await app.keyboard.press("mod+,");
    await app.waitFor("id:settings-general >> id:mac-settings-login", { timeout: 10_000 });
    // No window of its own; the gear is the place in use (Settings stands on its page).
    expect(app.window("mewla-settings").state()).toBe(null);
    expect(app.shows("id:mac-place-settings >> id:selected-well")).toBe(true);
    expect(app.shows("id:settings-general >> text:Quick chat")).toBe(true);
    expect(app.shows("id:settings-general >> text:Appearance")).toBe(true);
    expect(app.shows("id:settings-about >> id:mac-settings-version")).toBe(true);
    // The phone's version rows are the Mac's one row here.
    expect(app.shows("id:app-update")).toBe(false);
    // Back is the gear's page, whose Settings row opens this page again.
    await app.press("id:page-back");
    await app.waitFor("id:computer-settings", { timeout: 10_000 });
    expect(app.shows("id:settings-general")).toBe(false);
    await app.press("id:computer-settings");
    await app.waitFor("id:settings-general >> id:mac-settings-login", { timeout: 10_000 });
    await app.press("id:settings-permissions");
    await app.waitFor("id:permissions-agents", { timeout: 10_000 });
    expect(app.shows("text:Agents can use this Mac")).toBe(true);
    // A static "Asks you first" row only explained: gone.
    expect(app.shows("text:Asks you first")).toBe(false);
  }, 30_000);

  // What Permissions says of Chrome (core/settings/computerModel chromeAccess): never a blank row.
  const chromeSettings = async (browser: Record<string, unknown>, post?: (request: { body?: string | null }) => { status: number; headers: Record<string, string>; body: string }) => {
    const base = macHost({ settings: "permissions" });
    let status = { enabled: true, browser: { summary: "x", ...browser } };
    const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
    // Like a computer, it goes on answering with what its last change said.
    const change = post && ((request: { body?: string | null }) => {
      const answer = post(request);
      status = JSON.parse(answer.body);
      return answer;
    });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired, host: base,
      network: { "GET http://127.0.0.1:1/agent-use": () => json(status), ...(change ? { "POST http://127.0.0.1:1/agent-use": change } : {}) },
    });
    await app.waitFor("id:permissions-chrome", { timeout: 15_000 });
    return app;
  };

  test("Settings › Permissions: Chrome says it is not installed instead of staying blank", async () => {
    const app = await chromeSettings({ state: "no_chrome" });
    await app.waitFor("id:permissions-chrome >> text:Chrome isn't installed", { timeout: 10_000 });
    expect(app.shows("id:permissions-chrome >> id:permissions-chrome-fix")).toBe(false);
  }, 30_000);

  test("Settings › Permissions: Chrome without the extension carries the one button that adds it, and it asks the computer", async () => {
    let asked = "";
    const app = await chromeSettings({ state: "no_extension", fix: "install_extension" }, (request) => {
      asked = request.body ?? "";
      return { status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify({ enabled: true, browser: { state: "preparing", summary: "x" } }) };
    });
    await app.waitFor("id:permissions-chrome >> id:permissions-chrome-fix", { timeout: 10_000 });
    expect(app.shows("id:permissions-chrome >> text:Add extension")).toBe(true);
    await app.press("id:permissions-chrome >> id:permissions-chrome-fix");
    await app.waitUntil(() => asked.includes("install_extension"), { timeout: 5_000 });
    await app.waitFor("id:permissions-chrome >> text:Getting ready…", { timeout: 10_000 });
  }, 30_000);

  // Owner-found 11-26: after Add extension the row said "Getting ready…" for about a minute, whether it worked or not.
  // Mewla drives Chrome in front of its window meanwhile, and the page read only while it was in front. It follows the
  // computer every second while adding, in front or not, and a failure's reason shows with the button at once.
  const addingWithChromeInFront = async (ending: Record<string, unknown>) => {
    let browser: Record<string, unknown> = { state: "no_extension", fix: "install_extension" };
    const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
    const status = () => ({ enabled: true, browser: { summary: "x", ...browser } });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ settings: "permissions" }),
      network: {
        "GET http://127.0.0.1:1/agent-use": () => json(status()),
        "POST http://127.0.0.1:1/agent-use": () => {
          browser = { state: "preparing" };
          return json(status());
        },
      },
    });
    await app.waitFor("id:permissions-chrome-fix", { timeout: 15_000 });
    await app.press("id:permissions-chrome >> id:permissions-chrome-fix");
    await app.waitFor("id:permissions-chrome >> text:Getting ready…", { timeout: 5_000 });
    await app.setLifecycle("inactive");
    browser = ending;
    return app;
  };

  test("Settings › Permissions: Add extension done while Chrome is in front shows at once", async () => {
    const app = await addingWithChromeInFront({ state: "ready" });
    await app.waitFor("id:permissions-chrome >> text:Extension on", { timeout: 3_000 });
  }, 30_000);

  test("Settings › Permissions: Add extension that failed says why at once, with Try again", async () => {
    const reason = "step 4 (a new window): Another agent is working in that app";
    const app = await addingWithChromeInFront({ state: "no_extension", fix: "install_extension", error: reason });
    await app.waitFor(`id:permissions-chrome >> text:${reason}`, { timeout: 3_000 });
    expect(app.shows("id:permissions-chrome >> text:Try again")).toBe(true);
  }, 30_000);

  test("Settings › Permissions: opened while another app is in front, the rows still read", async () => {
    const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({}),
      network: { "GET http://127.0.0.1:1/agent-use": () => json({ enabled: true, browser: { state: "ready", summary: "x" } }) },
    });
    await app.waitFor("id:composer", { timeout: 15_000 });
    // ⌘, then Permissions, while another app stays in front.
    await app.setLifecycle("inactive");
    await app.keyboard.press("mod+,");
    await app.waitFor("id:settings-permissions", { timeout: 5_000 });
    await app.press("id:settings-permissions");
    await app.waitFor("id:permissions-chrome >> text:Extension on", { timeout: 10_000 });
  }, 30_000);

  test("Settings › Permissions: Chrome with the extension on says so", async () => {
    const app = await chromeSettings({ state: "ready" });
    await app.waitFor("id:permissions-chrome >> text:Extension on", { timeout: 10_000 });
  }, 30_000);

  // Owner-found 11-23: Mewla removed from Accessibility with −, then nothing in Mewla brought it back, and the guide's
  // "Allow" did nothing. Each row reads what the daemon reads afresh on /agent-use (no Screen approval of the app
  // involved); Allow opens the list with the panel to drag Mewla in and asks the daemon to follow the grant.
  test("Settings › Permissions: each grant's real state, and Allow brings a removed Mewla back through the panel", async () => {
    const guides: unknown[] = [];
    const posts: string[] = [];
    let accessibility = "missing";
    const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
    const status = () => ({
      enabled: true, browser: { state: "ready", summary: "x" },
      computer: { state: "permission", summary: "x", permissions: [
        { id: "screen_recording", name: "Screen Recording", state: "granted" },
        { id: "accessibility", name: "Accessibility", state: accessibility },
      ] },
    });
    const base = macHost({ settings: "permissions" });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired,
      host: { ...base, handlers: { ...base.handlers, "app.permissionGuide": (data: unknown) => void guides.push(data) } },
      network: {
        "GET http://127.0.0.1:1/agent-use": () => json(status()),
        "POST http://127.0.0.1:1/agent-use": (request: { body?: string | null }) => { posts.push(request.body ?? ""); return json(status()); },
      },
    });
    await app.waitFor("id:permissions-screen_recording >> id:permissions-screen_recording-state", { timeout: 10_000 });
    expect(app.shows("id:permissions-screen_recording >> text:Allowed")).toBe(true);
    // Removed from the list: Allow, which opens the panel for Accessibility and has the daemon follow it.
    await app.waitFor("id:permissions-accessibility >> id:permissions-accessibility-allow", { timeout: 10_000 });
    await app.press("id:permissions-accessibility >> id:permissions-accessibility-allow");
    await app.waitUntil(() => guides.length === 1 && posts.some((body) => body.includes('"follow":"accessibility"')), { timeout: 5_000 });
    // The permission alone: the host reads where Mewla stands itself, and resets nothing on its own.
    expect(guides[0]).toEqual({ permission: "accessibility" });
    // Switched off in the list: the same Allow.
    accessibility = "off";
    await app.wait(3_500);
    expect(app.shows("id:permissions-accessibility >> id:permissions-accessibility-allow")).toBe(true);
    await app.press("id:permissions-accessibility >> id:permissions-accessibility-allow");
    await app.waitUntil(() => guides.length === 2, { timeout: 5_000 });
    expect(guides[1]).toEqual({ permission: "accessibility" });
    // Given, in effect once Mewla starts again: one button, which restarts it.
    accessibility = "restart";
    await app.waitFor("id:permissions-accessibility >> id:permissions-accessibility-restart", { timeout: 6_000 });
    await app.press("id:permissions-accessibility >> id:permissions-accessibility-restart");
    await app.waitUntil(() => posts.some((body) => body.includes('"restart":true')), { timeout: 5_000 });
    // And once it counts, the row says so by itself.
    accessibility = "granted";
    await app.waitFor("id:permissions-accessibility >> id:permissions-accessibility-state", { timeout: 6_000 });
  }, 40_000);

  // The owner's 0.4.75 (12-14): the computer page's Fix for "Screen recording not allowed" only had the daemon open
  // System Settings, so a Mewla that had never asked was not in the list. On this Mac, Allow (Settings › Permissions, where
  // the computer page's Open goes) is the host's guide (the system's own request first, then the list with the panel) and
  // the daemon follows the grant; it never opens it too.
  test("This Mac: Allow on Screen recording goes to the host's guide, not a bare System Settings", async () => {
    const guides: unknown[] = [];
    const posts: string[] = [];
    let screen = "missing";
    const status = () => ({
      enabled: true, browser: { state: "ready", summary: "x" },
      computer: { state: screen === "granted" ? "ready" : "permission", summary: "x", ...(screen === "granted" ? {} : { fix: "open_settings", permission: "screen_recording" }),
        permissions: [{ id: "screen_recording", name: "Screen Recording", state: screen }, { id: "accessibility", name: "Accessibility", state: "granted" }] },
    });
    const base = macHost({ settings: "permissions" });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired,
      host: { ...base, handlers: { ...base.handlers, "app.permissionGuide": (data: unknown) => (guides.push(data), { step: "asked", listed: "off" }) } },
      network: {
        "GET http://127.0.0.1:1/agent-use": () => json(status()),
        "POST http://127.0.0.1:1/agent-use": (request: { body?: string | null }) => { posts.push(request.body ?? ""); return json(status()); },
      },
    });
    await app.waitFor("id:permissions-screen_recording-allow", { timeout: 15_000 });
    await app.press("id:permissions-screen_recording-allow");
    await app.waitUntil(() => guides.length === 1 && posts.some((body) => body.includes('"follow":"screen_recording"')), { timeout: 5_000 });
    expect(guides[0]).toEqual({ permission: "screen_recording" });
    expect(posts.some((body) => body.includes("open_settings"))).toBe(false);
    // Opening System Settings is not the grant: the row says what is next, and stays until the daemon reads it given.
    await app.waitFor("id:permissions-screen_recording >> text:Choose Open System Settings in macOS's prompt, then turn on Mewla.", { timeout: 5_000 });
    expect(app.shows("id:permissions-screen_recording-state")).toBe(false);
    screen = "granted";
    await app.waitFor("id:permissions-screen_recording-state", { timeout: 10_000 });
    await app.waitUntil(() => guides.some((data) => JSON.stringify(data) === JSON.stringify({ given: "screen_recording" })), { timeout: 5_000 });
  }, 40_000);

  // REVIEW-5a550b32f: macOS counting the grant while the daemon restarts to use it is not "allowed" yet, and a guide the
  // person closed (or another replaced) says and resumes nothing, whatever comes back after.
  const fixPage = async (screen: () => string, guide: () => unknown, onRead?: () => void, onGuide?: () => void) => {
    const guides: unknown[] = [];
    const status = () => ({
      enabled: true, browser: { state: "ready", summary: "x" },
      computer: { state: screen() === "granted" ? "ready" : "permission", summary: "x", ...(screen() === "granted" ? {} : { fix: "open_settings", permission: "screen_recording" }),
        permissions: [{ id: "screen_recording", name: "Screen Recording", state: screen(), ...(screen() === "restart" ? { restart_for: "grant" } : {}) }, { id: "accessibility", name: "Accessibility", state: "granted" }] },
    });
    const base = macHost({ settings: "permissions" });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired,
      host: { ...base, handlers: { ...base.handlers, "app.permissionGuide": (data: unknown) => {
        guides.push(data);
        if (data && typeof data === "object" && "guide" in data && !("given" in data)) {
          const answer = guide();
          onGuide?.();
          return answer;
        }
        return { step: "asked", listed: "off", guide: 1 };
      } } },
      network: { "GET http://127.0.0.1:1/agent-use": () => (onRead?.(), json(status())), "POST http://127.0.0.1:1/agent-use": () => json(status()) },
    });
    await app.waitFor("id:permissions-screen_recording-allow", { timeout: 15_000 });
    await app.press("id:permissions-screen_recording-allow");
    // The guide's line under the row: macOS's prompt, then (its watch reading the panel shown) the list to turn Mewla on in.
    await app.waitUntil(() => app.texts().some((t) => t === "Choose Open System Settings in macOS's prompt, then turn on Mewla." || t.startsWith("Turn on Mewla in ")), { timeout: 5_000 });
    // Given for this guide only (its id): a later guide's panel, for the same permission, stays.
    const given = () => guides.some((data) => JSON.stringify(data) === JSON.stringify({ given: "screen_recording", guide: 1 }));
    const asks = () => guides.filter((data) => data && typeof data === "object" && "guide" in data && !("given" in data)).length;
    return { app, given, asks, guides };
  };

  test("This Mac: a grant macOS counts while the daemon restarts is pending, not allowed; allowed once in effect", async () => {
    let screen = "off";
    const { app, given, asks } = await fixPage(() => screen, () => ({ state: "shown", dialog: false, settings: true }));
    screen = "restart";
    await app.waitFor("text:Allowed in macOS. It counts once Mewla restarts.", { timeout: 8_000 });
    expect(given()).toBe(false);
    expect(asks()).toBeGreaterThan(0);
    screen = "granted";
    await app.waitUntil(() => given(), { timeout: 8_000 });
    await app.waitUntil(() => !app.shows("text:Allowed in macOS. It counts once Mewla restarts."), { timeout: 5_000 });
  }, 40_000);

  // REVIEW-8b48a13f0 2: given and waiting for Mewla to start again is not "not allowed", wherever it was given (here in
  // System Settings by the person, no guide followed). Its button is Restart Mewla, pressed by the person; after an
  // update the row does not say given.
  for (const [reason, title] of [
    ["grant", "Allowed in macOS. It counts once Mewla restarts."],
    ["update", "Mewla was updated. It reads this once Mewla restarts."],
    [undefined, "It counts once Mewla restarts."],
  ] as const) {
    test(`This Mac: a grant waiting for Mewla to start again (${reason ?? "older computer"}) offers Restart Mewla, not Allow`, async () => {
      const guides: unknown[] = [];
      const posts: string[] = [];
      const status = { enabled: true, browser: { state: "ready", summary: "x" },
        computer: { state: "permission", summary: "x", fix: "open_settings", permission: "screen_recording",
          permissions: [{ id: "screen_recording", name: "Screen Recording", state: "restart", ...(reason ? { restart_for: reason } : {}) }, { id: "accessibility", name: "Accessibility", state: "granted" }] } };
      const base = macHost({ settings: "permissions" });
      const app = await open(APP, {
        platform: "macos", width: 1280, height: 800, storage: paired,
        host: { ...base, handlers: { ...base.handlers, "app.permissionGuide": (data: unknown) => void guides.push(data) } },
        network: {
          "GET http://127.0.0.1:1/agent-use": () => json(status),
          "POST http://127.0.0.1:1/agent-use": (request: { body?: string | null }) => { posts.push(request.body ?? ""); return json(status); },
        },
      });
      await app.waitFor(`id:permissions-screen_recording >> text:${title}`, { timeout: 15_000 });
      expect(app.shows("id:permissions-screen_recording-allow")).toBe(false);
      if (reason === "update") expect(app.shows("text:Allowed in macOS. It counts once Mewla restarts.")).toBe(false);
      // Nothing restarts by itself: only the press asks the computer.
      await app.waitUntil(() => posts.length > 0, { timeout: 1_500 }).catch(() => {});
      expect(posts).toEqual([]);
      await app.press("id:permissions-screen_recording-restart");
      await app.waitUntil(() => posts.length === 1, { timeout: 5_000 });
      expect(JSON.parse(posts[0]!)).toEqual({ restart: true });
      expect(guides).toEqual([]);
    }, 30_000);
  }

  test("Settings › Permissions: after an update, a grant waiting for Mewla to start again does not say allowed", async () => {
    const status = { enabled: true, browser: { state: "ready", summary: "x" },
      computer: { state: "permission", summary: "x", permissions: [{ id: "screen_recording", name: "Screen Recording", state: "restart", restart_for: "update" }, { id: "accessibility", name: "Accessibility", state: "restart", restart_for: "grant" }] } };
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ settings: "permissions" }),
      network: { "GET http://127.0.0.1:1/agent-use": () => json(status) },
    });
    await app.waitFor("id:permissions-screen_recording >> text:Mewla was updated. It reads this once Mewla restarts.", { timeout: 15_000 });
    await app.waitFor("id:permissions-accessibility >> text:Allowed in macOS. It counts once Mewla restarts.", { timeout: 5_000 });
    expect(app.shows("id:permissions-screen_recording >> text:Allowed in macOS. It counts once Mewla restarts.")).toBe(false);
    expect(app.shows("id:permissions-screen_recording >> id:permissions-screen_recording-restart")).toBe(true);
  }, 30_000);

  // REVIEW-b4bff5dee 2: the host says shown, the person closes the panel while the daemon's answer is on its way, and that
  // answer says granted. Before the fix it resumed the closed guide (given, "allowed", the row read again).
  test("This Mac: the panel closed while the daemon's answer is out; its granted resumes nothing", async () => {
    let screen = "off";
    let state = "shown";
    let armed = false;
    let asked = 0;
    const { app, given, guides } = await fixPage(() => screen, () => ({ state, dialog: false, settings: true }), () => {
      // The first read after the host said shown, answering granted: the person closed the panel while it was out.
      if (armed) state = "closed";
    }, () => {
      // The watch's second question: its first may still have a read of its own on the way, which has to say off.
      if (++asked < 2) return;
      armed = true;
      screen = "granted";
    });
    // The app's time runs only while the test waits on it: wait for the page's own read to show the grant (the row goes)
    // and for the watch to have read granted with the panel closed under it.
    await app.waitUntil(() => given() || (state === "closed" && app.shows("id:permissions-screen_recording-state")), { timeout: 10_000 });
    await app.waitUntil(() => given(), { timeout: 4_000 }).catch(() => {});
    expect(state).toBe("closed");
    expect(given()).toBe(false);
    expect(guides.some((data) => JSON.stringify(data) === JSON.stringify({ close: 1 }))).toBe(false);
  }, 40_000);

  test("This Mac: the person closes the guide's panel; a grant read after resumes nothing from that guide", async () => {
    let screen = "off";
    const { app, given, asks } = await fixPage(() => screen, () => ({ state: "closed", dialog: false, settings: false }));
    await app.waitUntil(() => asks() > 0, { timeout: 8_000 });
    screen = "granted";
    // The app's time runs only while the test waits on it: the page's own read shows the grant (the row goes), while the
    // watch, ended by the host's closed, never asks again nor gives.
    await app.waitFor("id:permissions-screen_recording-state", { timeout: 10_000 });
    await app.waitUntil(() => given() || asks() > 1, { timeout: 4_000 }).catch(() => {});
    expect(given()).toBe(false);
    expect(asks()).toBe(1);
  }, 40_000);

  // REVIEW-8b48a13f0 3: Fix on this Mac, then a switch to another computer before the host answered. The guide asked
  // here is this Mac's: its panel closes by its own id (never another's), the daemon is not told to follow it, and
  // nothing watches it after.
  test("This Mac: a switch to another computer while the host decides closes that guide's own panel and watches nothing", async () => {
    const guides: unknown[] = [];
    const posts: string[] = [];
    let switched = false;
    const status = { enabled: true, browser: { state: "ready", summary: "x" },
      computer: { state: "permission", summary: "x", fix: "open_settings", permission: "screen_recording",
        permissions: [{ id: "screen_recording", name: "Screen Recording", state: "off" }, { id: "accessibility", name: "Accessibility", state: "granted" }] } };
    const base = macHost({ settings: "permissions" });
    // The host's handler switches while it holds the answer: the harness waits for a press's host calls to settle.
    let app!: Awaited<ReturnType<typeof open>>;
    app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: pairedTwo,
      host: { ...base, handlers: { ...base.handlers, "app.permissionGuide": (data: unknown) => {
        guides.push(data);
        if (!(data && typeof data === "object" && "permission" in data)) return null;
        // The person switches to Lab while this Mac's host decides; then the host answers.
        return (async () => {
          await app.host.send("links.open", { url: "mewla://brain/work/w-q?serverId=s2" });
          switched = true;
          return { step: "turn_on", listed: "off", guide: 5 };
        })();
      } } },
      network: {
        "GET http://127.0.0.1:1/agent-use": () => json(status),
        "POST http://127.0.0.1:1/agent-use": (request: { body?: string | null }) => { posts.push(request.body ?? ""); return json(status); },
      },
    });
    await app.waitFor("id:permissions-screen_recording-allow", { timeout: 15_000 });
    await app.press("id:permissions-screen_recording-allow");
    await app.waitUntil(() => switched, { timeout: 5_000 });
    await app.waitUntil(() => guides.some((data) => JSON.stringify(data) === JSON.stringify({ close: 5 })), { timeout: 5_000 });
    await app.wait(4_000);
    expect(guides).toEqual([{ permission: "screen_recording" }, { close: 5 }]);
    expect(posts.some((body) => body.includes('"follow"'))).toBe(false);
  }, 40_000);

  // The guide's other ways through, on the same fake computer: a host that fails, and Brain's card on this Mac. (Two
  // presses whose answers cross: core/mac/permissionGuide.test.ts `GuideTurns`; this harness answers calls in order.)
  const grantStatus = (screen: string) => ({
    enabled: true, browser: { state: "ready", summary: "x" },
    computer: { state: "permission", summary: "x", permissions: [{ id: "screen_recording", name: "Screen Recording", state: screen }, { id: "accessibility", name: "Accessibility", state: "granted" }] },
  });

  // REVIEW-8b48a13f0 2: the row under Allow says what the panel beside System Settings says: Screen Recording's top
  // list, and once the person opens the panel's Can't find Mewla?, its way in, not a switch.
  test("Settings › Permissions: the row's line follows the panel, and never asserts a switch while its help is open", async () => {
    let help = false;
    const base = macHost({ settings: "permissions" });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired,
      host: { ...base, handlers: { ...base.handlers, "app.permissionGuide": (data: unknown) =>
        data && typeof data === "object" && "guide" in data && !("given" in data)
          ? { state: "shown", dialog: false, settings: true, listed: "off", help }
          : { step: "turn_on", listed: "off", guide: 1 } } },
      network: { "GET http://127.0.0.1:1/agent-use": () => json(grantStatus("off")), "POST http://127.0.0.1:1/agent-use": () => json(grantStatus("off")) },
    });
    await app.waitFor("id:permissions-screen_recording >> id:permissions-screen_recording-allow", { timeout: 15_000 });
    await app.press("id:permissions-screen_recording >> id:permissions-screen_recording-allow");
    await app.waitFor("id:permissions-screen_recording >> text:Turn on Mewla in the top list, Screen & System Audio Recording.", { timeout: 5_000 });
    help = true;
    await app.waitFor("id:permissions-screen_recording >> text:From the panel beside System Settings, add Mewla to the top list, Screen & System Audio Recording.", { timeout: 6_000 });
    expect(app.shows("id:permissions-screen_recording >> text:Turn on Mewla in the top list, Screen & System Audio Recording.")).toBe(false);
    help = false;
    await app.waitFor("id:permissions-screen_recording >> text:Turn on Mewla in the top list, Screen & System Audio Recording.", { timeout: 6_000 });
  }, 30_000);

  // REVIEW-919a184d9: Restart Mewla here waits while Mewla restarts, then says what it did. A restart (the daemon away,
  // a new process) that leaves the grant waiting offers System Settings on its list (this Mac's daemon opens it: macOS
  // lists Mewla on, so the host's guide has no step), not the same press; then one restart more. One restart asked.
  test("Settings › Permissions: a restart that leaves the grant waiting says so, and its next step opens System Settings", async () => {
    const guides: unknown[] = [];
    const posts: Record<string, unknown>[] = [];
    let away = 0;
    let process = 1;
    const status = () => ({ enabled: true, browser: { state: "ready", summary: "x" }, computer: { state: "permission", summary: "x", started: `p${process}`,
      permissions: [{ id: "screen_recording", name: "Screen Recording", state: "restart", restart_for: "grant" }, { id: "accessibility", name: "Accessibility", state: "granted" }] } });
    const base = macHost({ settings: "permissions" });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired,
      // As the real host answers while macOS lists Mewla on (permission_flow: Listed::Granted is Step::Granted).
      host: { ...base, handlers: { ...base.handlers, "app.permissionGuide": (data: unknown) => (guides.push(data), { step: "granted", listed: "granted" }) } },
      network: {
        "GET http://127.0.0.1:1/agent-use": () => {
          if (away === 0) return json(status());
          if (--away === 0) process += 1;
          return { status: 503, body: "restarting" };
        },
        "POST http://127.0.0.1:1/agent-use": (request: { body?: string | null }) => {
          const body = JSON.parse(request.body ?? "{}") as Record<string, unknown>;
          posts.push(body);
          const before = json(status());
          if (body.restart === true) away = 2;
          return before;
        },
      },
    });
    await app.waitFor("id:permissions-screen_recording >> id:permissions-screen_recording-restart", { timeout: 15_000 });
    await app.press("id:permissions-screen_recording >> id:permissions-screen_recording-restart");
    await app.waitFor("id:permissions-screen_recording >> text:Mewla restarted and macOS still doesn't let it use Screen recording. In System Settings, turn Mewla off and on again, or quit Mewla and open it again.", { timeout: 20_000 });
    await app.waitFor("id:permissions-screen_recording >> text:Open System Settings", { timeout: 5_000 });
    expect(posts.filter((body) => body.restart === true).length).toBe(1);
    await app.press("id:permissions-screen_recording >> id:permissions-screen_recording-restart");
    await app.waitUntil(() => posts.some((body) => body.fix === "open_settings" && body.permission === "screen_recording"), { timeout: 5_000 });
    expect(guides).toEqual([]);
    await app.waitFor("id:permissions-screen_recording >> text:Once Mewla is off and on again in System Settings, restart Mewla.", { timeout: 5_000 });
    await app.waitFor("id:permissions-screen_recording >> text:Restart Mewla", { timeout: 5_000 });
    expect(posts.filter((body) => body.restart === true).length).toBe(1);
  }, 40_000);

  test("Settings › Permissions: an Allow that fails says why under the row, and Allow again goes through", async () => {
    let calls = 0;
    const base = macHost({ settings: "permissions" });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired,
      host: { ...base, handlers: { ...base.handlers, "app.permissionGuide": () => {
        if (++calls === 1) throw new Error("System Settings could not be opened.");
        return { step: "add", listed: "missing" };
      } } },
      network: { "GET http://127.0.0.1:1/agent-use": () => json(grantStatus("missing")), "POST http://127.0.0.1:1/agent-use": () => json(grantStatus("missing")) },
    });
    await app.waitFor("id:permissions-screen_recording >> id:permissions-screen_recording-allow", { timeout: 15_000 });
    await app.press("id:permissions-screen_recording >> id:permissions-screen_recording-allow");
    await app.waitFor("id:permissions-screen_recording >> text:System Settings could not be opened.", { timeout: 5_000 });
    // Still Allow: the press again is the retry.
    await app.press("id:permissions-screen_recording >> id:permissions-screen_recording-allow");
    await app.waitFor("id:permissions-screen_recording >> text:From the panel beside System Settings, add Mewla to the top list, Screen & System Audio Recording.", { timeout: 5_000 });
    expect(app.shows("id:permissions-screen_recording >> text:System Settings could not be opened.")).toBe(false);
    expect(calls).toBe(2);
  }, 30_000);

  test("Another computer in use, Screen recording off: Needs fixing's Open is its Permissions in the main window, whose Allow asks its daemon and says what is left there", async () => {
    const guides: unknown[] = [];
    const posts: string[] = [];
    const status = { enabled: true, browser: { state: "ready", summary: "x" },
      computer: { state: "permission", summary: "x", fix: "open_settings", permission: "screen_recording", permissions: [{ id: "screen_recording", name: "Screen Recording", state: "missing" }] } };
    // No `app.pairing`: the computer in use is not this Mac's own daemon.
    const base = phoneHost({ brain, conversations: { "brain-host": [] } }, { "app.permissionGuide": (data: unknown) => void guides.push(data) });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired,
      host: { ...base, params: { ...base.params, devScript: { open: "computer" } } },
      network: {
        "GET http://127.0.0.1:1/agent-use": () => json(status),
        "POST http://127.0.0.1:1/agent-use": (request: { body?: string | null }) => { posts.push(request.body ?? ""); return json(status); },
      },
    });
    await app.waitFor("id:fix-permissions-button", { timeout: 15_000 });
    await app.press("id:fix-permissions-button");
    // The computer in use's Permissions, this Mac or not, in the main window (owner 12-17: one Settings).
    await app.waitFor("id:permissions-screen_recording-allow", { timeout: 10_000 });
    expect(app.texts()).toContain("Desk · in use");
    await app.press("id:permissions-screen_recording-allow");
    await app.waitUntil(() => posts.some((body) => body.includes('"fix":"open_settings"')), { timeout: 5_000 });
    expect(JSON.parse(posts.find((body) => body.includes("open_settings"))!)).toEqual({ fix: "open_settings", permission: "screen_recording" });
    expect(guides).toEqual([]);
    await app.waitFor("text:On Desk, allow Mewla in macOS's prompt or turn it on in System Settings.", { timeout: 5_000 });
  }, 30_000);

  test("Brain's card on this Mac: Open Permissions opens Settings › Permissions at that grant, asks nothing of the card, and its Allow is the host's guide", async () => {
    const guides: unknown[] = [];
    const actions: string[] = [];
    const card = { id: "grant:screen_recording:1", seq: 2, kind: "status", role: "assistant", timestamp: "2026-11-21T02:00:02.000Z",
      body: "A Worker needs to see this Mac's screen.", status: "asked", source: "grant_request", grant_permission: "screen_recording" };
    const base = macHost({}, { conversations: { "brain-host": [card] } });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired,
      host: { ...base, handlers: { ...base.handlers, "app.permissionGuide": (data: unknown) => (guides.push(data), { step: "asked", listed: "off" }) } },
      network: {
        "GET http://127.0.0.1:1/agent-use": () => json(grantStatus("missing")),
        "POST http://127.0.0.1:1/agent-use": () => json(grantStatus("missing")),
        "POST http://127.0.0.1:1/brain/grant-request": (request: { body?: string | null }) => { actions.push(JSON.parse(request.body ?? "{}").action); return json({ ...card, status: "opened" }); },
      },
    });
    await app.waitFor("id:grant-request >> id:grant-request-permissions", { timeout: 15_000 });
    await app.press("id:grant-request >> id:grant-request-permissions");
    await app.waitFor("id:permissions-screen_recording-allow", { timeout: 10_000 });
    expect(guides).toEqual([]);
    await app.press("id:permissions-screen_recording-allow");
    await app.waitUntil(() => guides.length === 1, { timeout: 5_000 });
    expect(guides).toEqual([{ permission: "screen_recording" }]);
    expect(actions).toEqual([]);
  }, 30_000);

  test("Settings › Agents: Watch's switch reads the computer's and sets it", async () => {
    let posted = "";
    const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ settings: "general" }),
      network: {
        "GET http://127.0.0.1:1/watch": json({ enabled: false }),
        "POST http://127.0.0.1:1/watch": (request: { body?: string | null }) => { posted = request.body ?? ""; return json({ enabled: true }); },
      },
    });
    await app.waitFor("id:mac-access-watch", { timeout: 10_000 });
    expect(app.shows("text:Notice what changes in your projects")).toBe(true);
    await app.press("id:mac-access-watch");
    await app.waitUntil(() => posted.includes('"enabled":true'), { timeout: 5_000 });
  }, 30_000);

  test("Settings › Agents: a daemon without Watch's switch shows no Watch group, not a dead row", async () => {
    const app = await open(APP, {
      platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ settings: "general" }),
      network: { "GET http://127.0.0.1:1/watch": { status: 404, headers: {}, body: "404 page not found" } },
    });
    await app.waitFor("id:settings-providers", { timeout: 10_000 });
    await app.wait(1_000);
    expect(app.shows("id:mac-access-watch")).toBe(false);
  }, 30_000);

  test("Settings › About carries this app's update beside its version: Update to X, and the tap goes to the update", async () => {
    const update = { kind: "available", update: { version: "0.4.18", versionCode: 0, fileName: "", url: "", sha256: "", size: 0 } };
    const base = phoneHost({ brain, conversations: { "brain-host": [] } }, { "app.pairing": () => pairing, "app.appUpdatePressed": () => undefined });
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: { ...base, params: { ...base.params, devScript: { settings: "general" }, appUpdate: update } } });
    await app.waitFor("id:mac-settings-update");
    expect(app.shows("text:Update to 0.4.18")).toBe(true);
    await app.press("id:mac-settings-update");
    await app.waitUntil(() => app.host.posts().some((post) => post.name === "app.appUpdatePressed"), { timeout: 5_000 });
  }, 30_000);

  test("Settings › About shows no update button while no update waits", async () => {
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ settings: "general" }) });
    await app.waitFor("id:mac-settings-version");
    expect(app.shows("id:mac-settings-update")).toBe(false);
  }, 30_000);

  // The keystroke itself is core/mac/shortcut.test.ts's: the test keyboard reaches only the main window.
  test("the first time the window closes, the quick chat's shortcut is offered from the cat; one the system refuses shows as taken; Change records", async () => {
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({}) });
    await app.waitFor("id:composer", { timeout: 15_000 });
    await app.window("main").pressClose();
    await app.waitUntil(() => app.window("shortcut-offer").state()?.visible === true, { timeout: 10_000 });
    const bounds = app.window("shortcut-offer").state()!.bounds;
    expect([bounds.size.width, bounds.size.height]).toEqual([280, 134]);
    await app.waitFor("id:shortcut-offer >> id:shortcut-recorder");
    expect(app.shows("id:shortcut-offer >> text:⌥Space")).toBe(true);
    // Headless, the system gives no global shortcut, ⌥Space nor ⇧⌘Space: it is never set silently, and says so.
    expect(app.shows("id:shortcut-offer >> text:⌥Space is held by another app")).toBe(true);
    await app.press("id:shortcut-offer >> id:shortcut-change");
    await app.waitFor("id:shortcut-offer >> text:Type a shortcut");
    await app.press("id:shortcut-offer >> id:shortcut-done");
    await app.waitUntil(() => app.window("shortcut-offer").state() === null, { timeout: 5_000 });
  }, 30_000);

  test("the close button hides the window and the app runs on; the Dock's reopen shows the same window, its draft kept", async () => {
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({}) });
    await app.waitFor("id:composer", { timeout: 15_000 });
    await app.type("id:composer", "kept across the close");
    await app.window("main").pressClose();
    await app.waitUntil(() => app.window("main").state()?.visible === false, { timeout: 5_000 });
    await app.reopen();
    await app.waitUntil(() => app.window("main").state()?.visible === true, { timeout: 5_000 });
    expect(app.value("id:composer")).toBe("kept across the close");
  }, 30_000);

  test("started again in place of a closed window (an update's hand-over): it stays closed, no shortcut offer, and the Dock's reopen shows it", async () => {
    const base = macHost({});
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: { ...base, params: { ...base.params, startHidden: true } } });
    await app.waitUntil(() => app.window("main").state()?.visible === false, { timeout: 15_000 });
    expect(app.window("main").state()?.visible).toBe(false);
    expect(app.window("shortcut-offer").state()).toBe(null);
    await app.reopen();
    await app.waitUntil(() => app.window("main").state()?.visible === true, { timeout: 5_000 });
  }, 30_000);

  test("Mewla Dev says so in its title bar; the release does not", async () => {
    const dev = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({}) });
    await dev.waitFor("id:composer", { timeout: 15_000 });
    expect(dev.shows("id:dev-badge")).toBe(true);
    expect(dev.texts()).toContain("Mewla Dev");
    const base = macHost({});
    const release = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: { ...base, params: { ...base.params, release: true } } });
    await release.waitFor("id:composer", { timeout: 15_000 });
    expect(release.shows("id:dev-badge")).toBe(false);
  }, 30_000);

  test("the close button works again after the Dock's reopen: every close hides the window", async () => {
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({}) });
    await app.waitFor("id:composer", { timeout: 15_000 });
    for (let round = 1; round <= 3; round += 1) {
      await app.window("main").pressClose();
      await app.waitUntil(() => app.window("main").state()?.visible === false, { timeout: 5_000 });
      await app.reopen();
      await app.waitUntil(() => app.window("main").state()?.visible === true, { timeout: 5_000 });
    }
  }, 40_000);

  test("⌘W on the main window is a close too: the quick chat's shortcut is offered from the cat", async () => {
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({}) });
    await app.waitFor("id:composer", { timeout: 15_000 });
    await app.keyboard.press("mod+w");
    await app.waitUntil(() => app.window("main").state()?.visible === false, { timeout: 5_000 });
    await app.waitUntil(() => app.window("shortcut-offer").state()?.visible === true, { timeout: 10_000 });
    await app.press("id:shortcut-offer >> id:shortcut-done");
    await app.waitUntil(() => app.window("shortcut-offer").state() === null, { timeout: 5_000 });
  }, 30_000);

  test("first run, Brain's empty thread: Ready when you are, with this Mac's agents, Brain's host first", async () => {
    const executors = [
      { id: "claude", name: "claude", provider: "claude" },
      { id: "codex", name: "codex", provider: "codex", host: true },
      { id: "grok", name: "grok", provider: "grok" },
    ];
    const states = { claude: { installed: true }, codex: { installed: true }, grok: { installed: false } };
    const ready = { ...brain, host_executor: { id: "codex", name: "codex", provider: "codex" }, executors, executor_states: states };
    const host = phoneHost({ brain: ready, conversations: { "brain-host": [] }, admitsInput: { reply: "On it." } }, { "app.pairing": () => pairing });
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: { ...host, params: { ...host.params, devScript: {} } } });
    await app.waitFor("id:mac-ready", { timeout: 15_000 });
    expect(app.shows("text:Ready when you are")).toBe(true);
    expect(app.shows("id:mac-ready-codex")).toBe(true);
    expect(app.shows("id:mac-ready-claude")).toBe(true);
    // Not installed: not shown.
    expect(app.shows("id:mac-ready-grok")).toBe(false);
    expect(app.shows("text:What should Brain do?")).toBe(false);
    // No fixed examples (owner 12-14): the composer takes the person's own words and sends them.
    expect(app.shows("id:brain-starters")).toBe(false);
    for (const text of ["What can you do for me?", "Fix a failing test in my project", "Remind me at 6 pm to stretch"]) expect(app.shows(`text:${text}`)).toBe(false);
    await app.type("id:composer", "Plan my week");
    await app.waitUntil(() => app.value("id:composer") === "Plan my week", { timeout: 5_000 });
    await pressWhenEnabled(app, "id:send");
    await app.waitFor("text:On it.", { timeout: 10_000 });
    expect(app.shows("id:mac-ready")).toBe(false);
  }, 30_000);

  test("another app in front, or no window shown, holds none of the computer's news: Brain's reply shows at once", async () => {
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({}) });
    await app.waitFor("id:composer", { timeout: 15_000 });
    const reply = (i: number, body: string) => ({ id: `m${i}`, seq: i, kind: "assistant_message", role: "assistant", timestamp: new Date(Date.UTC(2026, 10, 20, 7, 0, i)).toISOString(), body });
    await app.setLifecycle("inactive");
    await app.host.send("app.conversation", { worker: "brain-host", upserts: [reply(1, "Said while another app was in front.")] });
    await app.waitFor("text:Said while another app was in front.", { timeout: 5_000 });
    await app.setLifecycle("background");
    await app.host.send("app.conversation", { worker: "brain-host", upserts: [reply(2, "Said with no window shown.")] });
    await app.waitFor("text:Said with no window shown.", { timeout: 5_000 });
  }, 60_000);

  test("Brain's terminal follows Brain's host: one the computer replaces (a restart, a lost Session resumed) moves the open terminal to the new host", async () => {
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ terminal: true }) });
    const active = () => framesOf(app.host.posts(), "set_active_worker").map((frame) => frame.worker_id);
    await app.waitUntil(() => active().includes("brain-host"), { timeout: 15_000 });
    await app.host.send("app.daemonPush", { type: "brain_snapshot", brain: { ...brain, host_worker: { ...brainHost, id: "brain-host-2" } } });
    await app.waitUntil(() => active().at(-1) === "brain-host-2", { timeout: 10_000 });
    await app.wait(4_000);
    expect(active().at(-1)).toBe("brain-host-2");
    expect(app.shows("id:session-mode")).toBe(true);
    // The dock selects Brain while its terminal is in front (the Mac's pane has no Brain row, owner 12-16).
    expect(app.shows("id:mac-place-brain >> id:selected-well")).toBe(true);
  }, 40_000);

  test("no agent on this Mac: Brain can't start, the thread offers the installs, and one runs this Mac's own command in a terminal Session", async () => {
    const installs = [
      { id: "claude", name: "Claude Code", command: "'/Applications/Mewla.app/Contents/Helpers/mewla' deps -agent claude -state-dir '/Users/me/.mewla'" },
      { id: "codex", name: "Codex", command: "'/Applications/Mewla.app/Contents/Helpers/mewla' deps -agent codex -state-dir '/Users/me/.mewla'" },
    ];
    const noAgent = { host_problem: { code: "not_installed", executor: "claude", detail: "Brain is set to run on claude, but claude is not installed on this computer.", installed_executors: [] }, agent_installs: installs };
    const host = phoneHost({ brain: noAgent }, { "app.pairing": () => pairing });
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host });
    await app.waitFor("id:mac-no-agent", { timeout: 15_000 });
    expect(app.shows("id:mac-no-agent >> text:No agent on this Mac")).toBe(true);
    expect(app.shows("id:mac-install-claude >> text:Install Claude Code")).toBe(true);
    // The composer reads "Brain can't start"; the notice with the computer's detail is this page's, not shown.
    expect(app.shows("text:Brain is set to run on claude, but claude is not installed on this computer.")).toBe(false);
    await app.press("id:mac-install-codex");
    await app.waitUntil(() => framesOf(app.host.posts(), "create_session").length === 1, { timeout: 10_000 });
    const created = framesOf(app.host.posts(), "create_session")[0];
    expect([created.command, created.name]).toEqual([installs[1].command, "Install Codex"]);
    // Its terminal Session opens, where the installer and the sign-in ask.
    await app.waitFor("id:session-title", { timeout: 10_000 });
  }, 40_000);

  test("under 1024 the window is one column (w-small), at 1024 two panes: a Mac window is never a foldable held on its side", async () => {
    const narrow = await open(APP, { platform: "macos", width: 760, height: 620, storage: paired, host: macHost({}) });
    await narrow.waitFor("id:composer", { timeout: 15_000 });
    expect(narrow.shows("id:left-pane")).toBe(false);
    const first = await open(APP, { platform: "macos", width: 720, height: 560, storage: paired, host: macHost({}) });
    await first.waitFor("id:composer", { timeout: 15_000 });
    expect(first.shows("id:left-pane")).toBe(false);
    const wide = await open(APP, { platform: "macos", width: 1024, height: 700, storage: paired, host: macHost({}) });
    await wide.waitFor("id:left-pane", { timeout: 15_000 });
  }, 60_000);

  test("a page the left pane opens (Calendar) has no ‹ Back: the left pane is the way back", async () => {
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ open: "calendar" }) });
    await app.waitFor("id:left-pane", { timeout: 15_000 });
    await app.waitFor("id:calendar-page", { timeout: 10_000 });
    expect(app.count("id:page-back")).toBe(0);
  }, 30_000);

  test("⌘\\ (View › Hide Left Pane) hides the left pane and shows it again; hidden, a page the pane opened keeps its ‹ Back, after the toggle", async () => {
    // Headless without a title bar row (as in full screen): the toggle at the far end of the pane header's row, the cat and
    // the name at the pane's top (owner 12-17), and at the window's left edge once the pane goes.
    const app = await open(APP, { platform: "macos", width: 1440, height: 900, storage: paired, host: macHost({ open: "calendar" }) });
    await app.waitFor("id:left-pane", { timeout: 15_000 });
    await app.waitFor("id:calendar-page", { timeout: 10_000 });
    const pane = app.layout("id:left-pane")!;
    const toggle = app.layout("id:pane-toggle-left")!;
    expect([Math.round(toggle.x + toggle.width), Math.round(toggle.width)]).toEqual([Math.round(pane.x + pane.width) - 12, 28]);
    const shownCat = app.layout("id:pane-header >> id:home-cat")!;
    expect(shownCat.x + shownCat.width).toBeLessThanOrEqual(toggle.x);
    expect(shownCat.y + shownCat.height / 2).toBe(toggle.y + toggle.height / 2);
    expect(app.count("id:page-back")).toBe(0);
    await app.keyboard.press("mod+\\");
    await app.waitUntil(() => !app.shows("id:left-pane"));
    await app.waitFor("id:page-back");
    const hidden = app.layout("id:pane-toggle-left")!;
    expect(Math.round(hidden.x)).toBe(12);
    // Not up or down: on the 52 strip's middle line, the cat's beside it before, the ‹ Back's after.
    expect([hidden.y, toggle.y]).toEqual([12, 12]);
    const cat = app.layout("id:pane-header >> id:home-cat");
    expect(cat).toBeNull();
    const back = app.layout("id:page-back")!;
    expect(back.y + back.height / 2).toBe(26);
    expect(back.x).toBeGreaterThanOrEqual(hidden.x + hidden.width + 16);
    await app.keyboard.press("mod+\\");
    await app.waitFor("id:left-pane");
    await app.waitUntil(() => app.count("id:page-back") === 0);
  }, 30_000);

  test("full screen on a MacBook's notch display: the left toggle at the pane header's far end, not after lights it has not got; at the window's edge (12) once the pane is hidden", async () => {
    // What NSH reports there (nsh-platform-macos `title_bar_area`): the menu bar stays above the window, so the app's
    // 52 pt bar is still given, the buttons' width only while AppKit reveals them. Owner's MacBook, 12-16: the toggle
    // stayed after the lights and the pane kept an empty row.
    for (const left of [0, 79]) {
      const app = await open(APP, { platform: "macos", width: 1512, height: 945, storage: paired, host: macHost({ open: "calendar", fullScreen: true }),
        modules: { "nsh/desktop": { titleBar: { height: 52, left, right: 0 } } } });
      await app.waitFor("id:left-pane", { timeout: 15_000 });
      await app.waitUntil(() => app.window("main").state()?.mode === "fullScreen", { timeout: 10_000 });
      const pane = app.layout("id:left-pane")!;
      await app.waitUntil(() => Math.round((app.layout("id:pane-toggle-left")?.x ?? -1) + 28) === Math.round(pane.x + pane.width) - 12, { timeout: 5_000 });
      const toggle = app.layout("id:pane-toggle-left")!;
      expect(toggle.y).toBe(12);
      expect(app.layout("id:pane-header")!.y).toBeLessThan(10);
      const cat = app.layout("id:pane-header >> id:home-cat")!;
      expect(cat.y + cat.height / 2).toBe(toggle.y + toggle.height / 2);
      await app.keyboard.press("ctrl+cmd+s");
      await app.waitUntil(() => !app.shows("id:left-pane"));
      expect([app.layout("id:pane-toggle-left")!.x, app.layout("id:pane-toggle-left")!.y]).toEqual([12, 12]);
      await app.waitFor("id:page-back");
      expect(app.layout("id:page-back")!.x).toBeGreaterThanOrEqual(12 + 28 + 16);
    }
  }, 40_000);

  test("a Mac window: the left toggle after the traffic lights (92, in the 52 strip) whether the pane shows or not; hidden, the page's ‹ Back starts after it; ⌃⌘S does the same", async () => {
    // The window's hidden title bar, as mac.ts asks for it (MAC_TITLE_BAR): headless draws none, so its area is given.
    const app = await open(APP, { platform: "macos", width: 1440, height: 900, storage: paired, host: macHost({ open: "calendar" }),
      modules: { "nsh/desktop": { titleBar: { height: 52, left: 79, right: 0 } } } });
    await app.waitFor("id:left-pane", { timeout: 15_000 });
    await app.waitFor("id:calendar-page", { timeout: 10_000 });
    const toggle = app.layout("id:pane-toggle-left")!;
    expect([Math.round(toggle.x), Math.round(toggle.width)]).toEqual([92, 28]);
    expect(toggle.y + toggle.height / 2).toBe(26);
    await app.keyboard.press("ctrl+cmd+s");
    await app.waitUntil(() => !app.shows("id:left-pane"));
    expect([app.layout("id:pane-toggle-left")!.x, app.layout("id:pane-toggle-left")!.y]).toEqual([toggle.x, toggle.y]);
    await app.waitFor("id:page-back");
    expect(app.layout("id:page-back")!.x).toBeGreaterThanOrEqual(92 + 28 + 16);
    await app.keyboard.press("ctrl+cmd+s");
    await app.waitFor("id:left-pane");
  }, 30_000);

  test("Calendar is w-cal, the same as every client's: \"N today\" and the date, the day's card with the now line, one quiet line a row, local times", async () => {
    const done = item("Crawler check", -0.01, { kind: "scheduled_action", status: "completed", runs: [{ id: "r1", scheduled_for: new Date().toISOString(), started_at: new Date().toISOString(), status: "completed", result_preview: "2 stale feeds" }] });
    const later = item("Write the digest", 48, { kind: "scheduled_action", recurrence: "daily" });
    // Overdue from an earlier day: in Today's card with its date, not counted as today's.
    const overdue = item("Renew the domain", -30);
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({ open: "calendar" }, { calendar_items: [done, later, overdue] }) });
    await app.waitFor("id:calendar-headline", { timeout: 15_000 });
    await app.waitFor("id:calendar-item-Write the digest", { timeout: 10_000 });
    const texts = app.texts();
    expect(texts).toContain("1 today");
    expect(texts).toContain("Done · 2 stale feeds");
    // A repeat whose next time is after tomorrow is under Later, with its date.
    expect(app.shows("id:calendar-day-later >> id:calendar-item-Write the digest")).toBe(true);
    expect(texts.some((text) => /^[A-Z][a-z]{2}, [A-Z][a-z]{2} \d+ · Every day · Brain$/.test(text))).toBe(true);
    expect(app.shows("id:calendar-day-today >> id:calendar-now")).toBe(true);
    expect(app.shows("id:calendar-day-today >> id:calendar-item-Crawler check")).toBe(true);
    // The phone's lines are gone: no zone names, no status words, no kind tiles.
    expect(texts.some((text) => text.includes("GMT") || text.includes("UTC") || text.startsWith("Scheduled"))).toBe(false);
    expect(app.count("id:calendar-item-lead")).toBe(0);
    expect(app.shows("id:calendar-day-today >> id:calendar-item-Renew the domain")).toBe(true);
    expect(texts.some((text) => /^[A-Z][a-z]{2}, [A-Z][a-z]{2} \d+ · Reminder$/.test(text))).toBe(true);
    // Month: today's card under the month.
    await app.press("id:calendar-view-month");
    await app.waitFor("id:calendar-month", { timeout: 10_000 });
    await app.waitFor("id:agenda-month >> id:calendar-item-Crawler check", { timeout: 10_000 });
    expect(app.count("id:calendar-item-lead")).toBe(0);
  }, 30_000);

  test("Brain's thread in the window sits in the mock's column (700 at most), its header the window's width", async () => {
    const app = await open(APP, { platform: "macos", width: 760, height: 620, storage: paired, host: macHost({}) });
    await app.waitFor("id:mac-thread-column", { timeout: 15_000 });
    expect(app.shows("id:home-header")).toBe(true);
  }, 30_000);

  // Owner 11-23: a Mac app always has its own computer, at its own loopback address, and nothing loses it.
  test("an old pairing of this Mac by its hosted name is moved to loopback in place (same id), and another computer stays", async () => {
    const local = `mewla://pair?u=${encodeURIComponent("ws://127.0.0.1:1/ws")}&n=Desk&d=${"a".repeat(64)}&k=${"b".repeat(64)}&t=${"7".repeat(64)}`;
    const storage = {
      ...paired,
      "mewla:v3:servers": JSON.stringify([
        { id: "s1", name: "MacBook Pro", url: "wss://quiet-otter.m.mewla.ai/ws", daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64) },
        { id: "s2", name: "manjaro", url: "ws://127.0.0.1:2/ws", daemonId: "c".repeat(64), daemonPublicKey: "d".repeat(64) },
      ]),
      "mewla:v1:current_server_id": "s2",
    };
    const host = phoneHost({ brain, conversations: { "brain-host": [] } }, { "app.pairing": () => ({ ...pairing, local_link: local }) });
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage, host });
    const stored = () => JSON.parse(app.storage()["mewla:v3:servers"] ?? "[]") as Array<{ id: string; name: string; url: string }>;
    await app.waitUntil(() => stored().find((server) => server.id === "s1")?.url === "ws://127.0.0.1:1/ws", { timeout: 15_000 });
    expect(stored().map((server) => `${server.id} ${server.name} ${server.url}`)).toEqual(["s1 MacBook Pro ws://127.0.0.1:1/ws", "s2 manjaro ws://127.0.0.1:2/ws"]);
    await app.waitFor("text:This Mac · Online", { timeout: 10_000 });
  }, 30_000);

  test("this Mac's daemon killed under the app (its pairing still answers, as `mewla pair` does with no daemon): the pane says Mewla is not running, not just offline", async () => {
    const local = `mewla://pair?u=${encodeURIComponent("ws://127.0.0.1:1/ws")}&n=Desk&d=${"a".repeat(64)}&k=${"b".repeat(64)}&t=${"7".repeat(64)}`;
    const host = phoneHost({ brain }, { "app.pairing": () => ({ ...pairing, local_link: local }) });
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, host, storage: { ...paired, "mewla:v1:mac_local_daemon_key": "b".repeat(64) } });
    await app.waitFor("text:This Mac · Online", { timeout: 15_000 });
    await app.host.send("app.daemonDown");
    await app.waitFor("text:This Mac · Mewla is not running", { timeout: 30_000 });
    expect(app.shows("text:This Mac · Offline · Server unreachable")).toBe(false);
  }, 60_000);

  // Owner 11-23, his exact state: this Mac removed on 0.4.26, manjaro current, this Mac's Mewla not answering.
  test("no entry for this Mac, another computer current, its Mewla not answering: This Mac is a row saying so; chosen, the reason with Try Again; joined, it is the computer", async () => {
    // Down: nothing answers at its address (a request the test does not list fails, as a refused connection does).
    const down = testComputer("http://127.0.0.1:19877", 13);
    const mac = testComputer("http://127.0.0.1:19878", 13);
    let up = false;
    const host = phoneHost({ brain }, {
      "app.pairing": () => ({ ...pairing, daemon_public_key: mac.publicKey, local_link: (up ? mac : down).link("MacBook Pro") }),
    });
    (host.params as Record<string, unknown>).computerName = "MacBook Pro";
    const storage = {
      ...paired,
      "mewla:v3:servers": JSON.stringify([{ id: "s2", name: "manjaro", url: "ws://127.0.0.1:2/ws", daemonId: "c".repeat(64), daemonPublicKey: "d".repeat(64) }]),
      "mewla:v1:current_server_id": "s2",
    };
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, host, storage,
      network: { [mac.pairURL]: () => mac.answer() } });
    await app.waitFor("text:manjaro", { timeout: 15_000 });
    await app.press("id:home-cat");
    await app.waitFor("id:computer-this-mac", { timeout: 10_000 });
    await app.waitFor("id:computer-this-mac >> text:Mewla is not running", { timeout: 15_000 });
    expect(app.shows("id:computer-this-mac >> text:MacBook Pro")).toBe(true);

    await app.press("id:computer-this-mac");
    await app.waitFor("id:mac-starting", { timeout: 10_000 });
    await app.waitFor("id:mac-starting >> text:Mewla is not running", { timeout: 15_000 });
    expect(app.shows("text:Try Again")).toBe(true);
    await app.press("id:mac-starting-back");
    await app.waitUntil(() => !app.shows("id:mac-starting"), { timeout: 10_000 });
    expect(app.storage()["mewla:v1:current_server_id"]).toBe("s2");

    // Chosen again while it is still down; its Mewla starts, and Try Again makes it the computer, manjaro kept.
    await app.press("id:computer-this-mac");
    await app.waitFor("id:mac-starting >> text:Try Again", { timeout: 15_000 });
    up = true;
    await app.press("text:Try Again");
    await app.waitUntil(() => !app.shows("id:mac-starting"), { timeout: 15_000 });
    await app.waitFor("text:This Mac · Online", { timeout: 15_000 });
    const stored = JSON.parse(app.storage()["mewla:v3:servers"] ?? "[]") as Array<{ id: string; name: string; url: string }>;
    expect(stored.map((server) => `${server.name} ${server.url}`).sort()).toEqual(["MacBook Pro ws://127.0.0.1:19878/ws", "manjaro ws://127.0.0.1:2/ws"]);
  }, 90_000);

  // The 0.4.27 gate (a2, c1…c8): this Mac's only entry stored by its hosted name and current, and its daemon restarted by
  // the update as the app starts. The entry moved to loopback in place (same id), but the connection kept dialing the
  // hosted name: Offline until the next launch, Try again dialing the hosted name again.
  const local = `mewla://pair?u=${encodeURIComponent("ws://127.0.0.1:1/ws")}&n=Desk&d=${"a".repeat(64)}&k=${"b".repeat(64)}&t=${"7".repeat(64)}`;
  const hostedCurrent = {
    ...paired,
    "mewla:v3:servers": JSON.stringify([{
      id: "s1", name: "MacBook Pro", url: "wss://quiet-otter.m.mewla.ai/ws", daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64),
      transportKind: "link", transportPin: "e".repeat(64), linkRouteId: "f".repeat(32),
    }]),
    "mewla:v1:current_server_id": "s1",
  };
  const restarting = () => phoneHost({ brain, conversations: { "brain-host": [] } }, { "app.pairing": () => ({ ...pairing, local_link: local }) });

  test("this Mac's current entry by its hosted name, its daemon restarting under the first launch: Online at loopback once it answers, no relaunch", async () => {
    const host = restarting();
    (host.params as Record<string, unknown>).refuseSockets = ["quiet-otter", "127.0.0.1:1/"];
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: hostedCurrent, host });
    const stored = () => JSON.parse(app.storage()["mewla:v3:servers"] ?? "[]") as Array<{ id: string; url: string; transportKind?: string; transportPin?: string; linkRouteId?: string }>;
    await app.waitUntil(() => stored()[0]?.url === "ws://127.0.0.1:1/ws", { timeout: 15_000 });
    expect([stored()[0].transportKind, stored()[0].transportPin, stored()[0].linkRouteId]).toEqual(["manual", undefined, undefined]);
    // Down for a while: the connection backs off at loopback, never a reconnect loop (each join would switch again).
    const sockets = () => Number(app.storage()["fake:sockets"] ?? "0");
    const before = sockets();
    await app.wait(10_000);
    expect(sockets() - before).toBeLessThan(8);
    expect(app.shows("text:This Mac · Online")).toBe(false);
    // The restart is over: its daemon answers at loopback (the hosted name never does here).
    await app.host.send("app.refuseSockets", ["quiet-otter"]);
    await app.waitFor("text:This Mac · Online", { timeout: 20_000 });
    expect(stored().map((server) => `${server.id} ${server.url}`)).toEqual(["s1 ws://127.0.0.1:1/ws"]);
  }, 60_000);

  test("Try again on this Mac tries at once: from Offline after its daemon came back, Online without waiting out the backoff", async () => {
    const host = restarting();
    (host.params as Record<string, unknown>).refuseSockets = ["quiet-otter", "127.0.0.1:1/"];
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: hostedCurrent, host });
    // Down long enough that the pane says Offline and the next retry is many seconds away (1, 2, 4, 8, 16 s).
    await app.waitFor("id:wait-reconnect", { timeout: 30_000 });
    await app.wait(14_000);
    await app.host.send("app.refuseSockets", ["quiet-otter"]);
    await app.press("id:wait-reconnect");
    await app.waitFor("text:This Mac · Online", { timeout: 2_000 });
  }, 60_000);

  // The 0.4.27 gate (h1): this Mac's entry beside the current computer, its daemon stopped; the row read "Offline · last
  // seen 12:34 AM" from the current computer's view of it.
  test("this Mac's entry beside another current computer, its Mewla not answering: its row says Mewla is not running, not when it was last seen", async () => {
    const storage = {
      ...paired,
      "mewla:v3:servers": JSON.stringify([
        { id: "s1", name: "MacBook Pro", url: "ws://127.0.0.1:1/ws", daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64) },
        { id: "s2", name: "manjaro", url: "ws://127.0.0.1:2/ws", daemonId: "c".repeat(64), daemonPublicKey: "d".repeat(64) },
      ]),
      "mewla:v1:current_server_id": "s2",
      "mewla:v1:mac_local_daemon_key": "b".repeat(64),
    };
    const computers = { computers: [{ daemon_id: "a".repeat(64), name: "MacBook Pro", online: false, last_seen: new Date(Date.now() - 30 * 60_000).toISOString() }], open_requests: 0 };
    // Its pairing answers (as `mewla pair` does with no daemon); nothing listens at its loopback address.
    const host = phoneHost({ brain, computers }, { "app.pairing": () => ({ ...pairing, local_link: local }) });
    (host.params as Record<string, unknown>).refuseSockets = ["127.0.0.1:1/"];
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage, host });
    // The launch's join makes this Mac current; the person goes back to manjaro, as on the gate's Mac.
    await app.waitUntil(() => app.storage()["mewla:v1:current_server_id"] === "s1", { timeout: 15_000 });
    await app.press("id:home-cat");
    // A computer's row opens its page; Use there switches (owner 12-17: one affordance on the row).
    await app.waitFor("id:computer-s2", { timeout: 10_000 });
    await app.press("id:computer-s2");
    await app.waitFor("id:computer-detail-switch", { timeout: 10_000 });
    await app.press("id:computer-detail-switch");
    await app.waitUntil(() => app.storage()["mewla:v1:current_server_id"] === "s2", { timeout: 10_000 });
    await app.waitFor("text:manjaro", { timeout: 10_000 });
    await app.press("id:home-cat");
    await app.waitFor("id:computer-s1", { timeout: 10_000 });
    await app.waitFor("id:computer-s1 >> text:Mewla is not running", { timeout: 15_000 });
    expect(app.texts().some((text) => text.startsWith("Offline · last seen"))).toBe(false);
  }, 45_000);

  // The 0.4.27 gate (finding 4): after pairing a new computer the Mac app stayed on "Waking up" until reopened: a
  // pairing on the Mac took the phone's connected step, which on the Mac is the window while this Mac starts.
  test("a computer paired on the Mac is the computer at once: its Brain, not \"Waking up\" until the app is reopened", async () => {
    const lab = testComputer("http://10.0.0.8:9876", 11);
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage: paired, host: macHost({}), network: { [lab.pairURL]: lab.answer() } });
    await app.waitFor("id:composer", { timeout: 15_000 });
    await app.openWithUrl(lab.link("Lab"));
    await confirmPairing(app);
    await app.waitUntil(() => app.storage()["mewla:v1:current_server_id"] !== "s1", { timeout: 10_000 });
    await app.wait(1_500);
    expect(app.shows("id:mac-starting")).toBe(false);
    await app.waitFor("text:Lab", { timeout: 10_000 });
    expect(app.shows("id:composer")).toBe(true);
  }, 45_000);

  test("first run: no onboarding; while this Mac's daemon does not answer, why, and Try Again", async () => {
    const host = phoneHost({}, { "app.pairing": () => { throw new Error("This computer's Mewla has no address yet."); } });
    const app = await open(APP, { platform: "macos", width: 1280, height: 800, host });
    await app.waitFor("id:mac-starting", { timeout: 15_000 });
    await app.waitFor("text:This computer's Mewla has no address yet.", { timeout: 10_000 });
    expect(app.shows("id:onboarding")).toBe(false);
    expect(app.shows("text:Try Again")).toBe(true);
  }, 30_000);
});
