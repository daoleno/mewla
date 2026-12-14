import { describe, expect, open, test } from "nsh/test";
import { pairedTwo, phoneHost } from "../testing/fixtures";

// Settings › Permissions (DESIGN mewla-permissions-settings-1214): every permission of the computer in use in one place.
// Desk (s1, in use) is a Mac of another person's desk, seen from a phone; Lab (s2) is paired beside it.
const APP = "../FakeDaemonApp.tsx";
const LINE = "On Desk, allow Mewla in macOS's prompt or turn it on in System Settings.";
const json = (body: unknown, status = 200) => ({ status, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
type Req = { body?: string | null };

/** Desk's daemon, scripted: its grants, the extension, its switch, the process that answers, and what the app posted. */
function desk(grants: Record<string, string> = { screen_recording: "off", accessibility: "missing" }) {
  const d = { grants, browser: "no_extension", enabled: true, started: "p1", away: 0, posts: [] as Record<string, unknown>[], peers: [] as unknown[], allows: [] as Record<string, unknown>[] };
  const missing = () => ["screen_recording", "accessibility"].find((id) => d.grants[id] !== "granted");
  const status = () => ({
    enabled: d.enabled,
    browser: d.browser === "ready" ? { state: "ready", summary: "" } : { state: d.browser, summary: "", fix: "install_extension" },
    computer: {
      state: missing() ? "permission" : "ready", summary: "", ...(missing() ? { fix: "open_settings", permission: missing() } : {}),
      permissions: Object.entries(d.grants).map(([id, state]) => ({ id, name: id, state, ...(state === "restart" ? { restart_for: "grant" } : {}) })),
      started: d.started,
    },
  });
  const network = {
    "GET http://127.0.0.1:1/agent-use": () => {
      if (d.away > 0) {
        d.away -= 1;
        return json({ error: "restarting" }, 503);
      }
      return json(status());
    },
    "POST http://127.0.0.1:1/agent-use": (request: Req) => {
      const body = JSON.parse(request.body ?? "{}") as Record<string, unknown>;
      d.posts.push(body);
      const before = status();
      if (typeof body.enabled === "boolean") d.enabled = body.enabled;
      if (body.restart) {
        // The answer is the old process's; then it is away once and a new one answers with the grant in effect.
        d.away = 1;
        d.started = "p2";
        for (const id of Object.keys(d.grants)) if (d.grants[id] === "restart") d.grants[id] = "granted";
        return json(before);
      }
      return json(status());
    },
    "GET http://127.0.0.1:1/computers": () => json({ computers: d.peers }),
    "POST http://127.0.0.1:1/computers/allow": (request: Req) => {
      const body = JSON.parse(request.body ?? "{}");
      d.allows.push(body);
      // As the daemon does: the yes (or its withdrawal) is what the next list says.
      for (const peer of d.peers as { daemon_id?: string; allowed?: boolean }[]) if (peer.daemon_id === body.expected_daemon_id) peer.allowed = !body.deny;
      return json({});
    },
    "GET http://127.0.0.1:2/computers": () => json({ computers: [{ name: "Desk", daemon_id: "a".repeat(64), direction: "outbound", online: true }] }),
    "GET http://127.0.0.1:2/agent-use": () => json({ enabled: true, browser: { state: "ready", summary: "" } }),
  };
  return { d, status, network };
}

async function openPermissions(network: Record<string, unknown>) {
  const app = await open(APP, { width: 390, height: 844, storage: pairedTwo, host: phoneHost({ brain: { chat_thread_id: "t-now" }, conversations: { "brain-host": [] } }), network: network as never });
  await app.waitFor("id:home-cat", { timeout: 15_000 });
  await app.press("id:home-cat");
  await app.waitFor("id:computer-settings", { timeout: 10_000 });
  await app.press("id:computer-settings");
  await app.waitFor("id:settings-permissions", { timeout: 10_000 });
  return app;
}

describe("Settings › Permissions", () => {
  test("every grant the Mac reports, Chrome and the switch, in one place; Settings counts what is off", async () => {
    const { network } = desk();
    const app = await openPermissions(network);
    await app.waitFor("id:settings-permissions >> text:3 off", { timeout: 10_000 });
    await app.press("id:settings-permissions");
    await app.waitFor("id:permissions-screen_recording-allow", { timeout: 10_000 });
    expect(app.shows("id:permissions-accessibility-allow")).toBe(true);
    expect(app.shows("id:permissions-chrome >> text:Add extension")).toBe(true);
    expect(app.shows("text:Agents can use Desk")).toBe(true);
    expect(app.shows("text:Desk · in use")).toBe(true);
    // macOS's names, nothing that only explains.
    expect(app.shows("text:Screen recording")).toBe(true);
    expect(app.shows("text:Agents can't see this computer's screen")).toBe(false);
    // The other computer is a row of its own, not read from here.
    expect(app.shows("text:Other computers")).toBe(true);
    expect(app.requests().some((r) => r.url.startsWith("http://127.0.0.1:2/agent-use"))).toBe(false);
  }, 30_000);

  test("Allow on another computer's Mac asks its daemon for that list once, says where; the row follows the grant", async () => {
    const { d, network } = desk();
    const app = await openPermissions(network);
    await app.press("id:settings-permissions");
    await app.waitFor("id:permissions-screen_recording-allow", { timeout: 10_000 });
    await app.press("id:permissions-screen_recording-allow");
    await app.waitFor(`text:${LINE}`, { timeout: 5_000 });
    expect(d.posts).toEqual([{ fix: "open_settings", permission: "screen_recording" }]);
    d.grants.screen_recording = "granted";
    await app.waitFor("id:permissions-screen_recording-state", { timeout: 8_000 });
    expect(app.shows(`text:${LINE}`)).toBe(false);
    expect(d.posts).toHaveLength(1);
  }, 30_000);

  test("Restart Mewla is followed to the new process, and the row says Allowed", async () => {
    const { d, network } = desk({ screen_recording: "restart", accessibility: "granted" });
    d.browser = "ready";
    const app = await openPermissions(network);
    await app.waitFor("id:settings-permissions >> text:1 off", { timeout: 10_000 });
    await app.press("id:settings-permissions");
    await app.waitFor("id:permissions-screen_recording-restart", { timeout: 10_000 });
    expect(app.shows("text:Allowed in macOS. It counts once Mewla restarts.")).toBe(true);
    await app.press("id:permissions-screen_recording-restart");
    await app.waitFor("id:permissions-screen_recording-state", { timeout: 15_000 });
    expect(d.posts.filter((p) => p.restart)).toHaveLength(1);
  }, 30_000);

  test("the one switch: off is said to the computer, and Settings says Off", async () => {
    const { d, network } = desk();
    const app = await openPermissions(network);
    await app.press("id:settings-permissions");
    await app.waitFor("id:permissions-agents", { timeout: 10_000 });
    await app.press("id:permissions-agents");
    await app.waitUntil(() => d.posts.some((p) => p.enabled === false), { timeout: 5_000 });
    await app.back();
    await app.waitFor("id:settings-permissions >> text:Off", { timeout: 5_000 });
  }, 30_000);

  test("another computer runs Workers here only on the person's yes, by its switch; off takes the yes back", async () => {
    const { d, network } = desk({ screen_recording: "granted", accessibility: "granted" });
    d.browser = "ready";
    // Lab is paired with this app and already dials Desk: only the yes on Desk is missing.
    d.peers = [{ name: "Lab", daemon_id: "c".repeat(64), direction: "inbound", online: true, allowed: false }];
    const app = await openPermissions(network);
    const asked: string[] = [];
    app.onDialog((dialog) => {
      asked.push(`${dialog.title} | ${dialog.message}`);
      return "Yes";
    });
    await app.press("id:settings-permissions");
    const lab = `id:permissions-computer-${"c".repeat(12)}`;
    await app.waitFor(lab, { timeout: 10_000 });
    await app.press(lab);
    await app.waitUntil(() => d.allows.length === 1, { timeout: 8_000 });
    expect(asked).toEqual(["Let Lab use Desk? | Lab can then start Workers, read files and run commands on Desk, as you. Not the other way round."]);
    expect(d.allows[0]).toEqual({ expected_daemon_id: "c".repeat(64) });
    await app.wait(300);
    await app.press(lab);
    await app.waitUntil(() => d.allows.length === 2, { timeout: 8_000 });
    expect(d.allows[1]).toEqual({ expected_daemon_id: "c".repeat(64), deny: true });
    // Taking it back asks nothing.
    expect(asked).toHaveLength(1);
  }, 30_000);

  test("an older computer names only the first grant missing: that one row, with its Allow", async () => {
    const network = {
      "GET http://127.0.0.1:1/agent-use": () => json({ enabled: true, browser: { state: "ready", summary: "" }, computer: { state: "permission", summary: "", fix: "open_settings", permission: "accessibility" } }),
      "GET http://127.0.0.1:1/computers": () => json({ computers: [] }),
    };
    const app = await openPermissions(network);
    await app.press("id:settings-permissions");
    await app.waitFor("id:permissions-accessibility-allow", { timeout: 10_000 });
    expect(app.shows("id:permissions-screen_recording")).toBe(false);
  }, 30_000);

  test("another computer's row opens its own Permissions, read from it alone", async () => {
    const { network } = desk();
    const app = await openPermissions(network);
    await app.press("id:settings-permissions");
    await app.waitFor("id:permissions-other-s2", { timeout: 10_000 });
    await app.press("id:permissions-other-s2");
    await app.waitFor("text:Agents can use Lab", { timeout: 10_000 });
    expect(app.shows("text:Lab · in use")).toBe(false);
    expect(app.requests().some((r) => r.url.startsWith("http://127.0.0.1:2/agent-use"))).toBe(true);
  }, 30_000);
});
