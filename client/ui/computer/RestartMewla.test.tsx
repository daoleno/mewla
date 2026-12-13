import { describe, expect, open, test } from "nsh/test";
import { pairedTwo, phoneHost } from "../testing/fixtures";

// REVIEW-919a184d9: Restart Mewla for a permission waiting for Mewla to start again, on the computer page, followed to
// what it did, with a step that can be taken when it did not put the permission in effect. Desk is this Mac (its
// daemon's key is the app's own pairing), Lab another computer; each daemon is faked over /agent-use with its process
// (`started`), a restart that is away for some reads, and what the new process reads.
const APP = "../FakeDaemonApp.tsx";
const FIX = "id:fix-screen-button";
const NOTE = "id:fix-screen-note";
const pairing = {
  expires_at: "2099-01-01T00:00:00Z", daemon_id: "a".repeat(64), daemon_public_key: "b".repeat(64),
  phone_address: "Mewla Relay", phone_link: "mewla://settings?p=phone", phone_relay: true, phone_qr: { size: 1, rows: ["1"] },
};
const json = (status: number, body: unknown) => ({ status, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });

type Mode = "works" | "no_effect" | "fails" | "stays";
interface Daemon {
  grant: "restart" | "granted" | "off";
  restartFor: "grant" | "update";
  process: number;
  mode: Mode;
  /** What the new process reads (works). */
  then: "granted" | "off";
  away: number;
  restarts: number;
  posts: Record<string, unknown>[];
}
const daemon = (mode: Mode, over: Partial<Daemon> = {}): Daemon => ({ grant: "restart", restartFor: "grant", process: 1, mode, then: "granted", away: 0, restarts: 0, posts: [], ...over });

function status(d: Daemon) {
  const waiting = d.grant !== "granted";
  return {
    enabled: true, browser: { state: "ready", summary: "" },
    computer: {
      state: waiting ? "permission" : "ready", summary: "", ...(waiting ? { fix: "open_settings", permission: "screen_recording" } : {}),
      permissions: [{ id: "screen_recording", name: "Screen Recording", state: d.grant, ...(d.grant === "restart" ? { restart_for: d.restartFor } : {}) }, { id: "accessibility", name: "Accessibility", state: "granted" }],
      started: `p${d.process}`,
    },
  };
}

function routes(url: string, d: Daemon) {
  return {
    [`GET ${url}/agent-use`]: () => {
      if (d.away > 0) {
        d.away -= 1;
        if (d.away === 0) {
          // The new process: what it reads now.
          d.process += 1;
          if (d.mode === "works") d.grant = d.then;
        }
        return json(503, { error: "daemon restarting" });
      }
      return json(200, status(d));
    },
    [`POST ${url}/agent-use`]: (request: { body?: string | null }) => {
      const body = JSON.parse(request.body ?? "{}") as Record<string, unknown>;
      d.posts.push(body);
      if (body.restart === true) {
        if (d.mode === "fails") return json(500, { error: "restart Mewla: exit status 1" });
        const before = status(d);
        d.restarts += 1;
        // The daemon answers first, then is away while it starts again (none: it never restarts).
        if (d.mode !== "stays") d.away = 2;
        return json(200, before);
      }
      return json(200, status(d));
    },
  };
}

async function openMacs(desk: Daemon, lab: Daemon, guides: unknown[] = []) {
  const host = phoneHost({ brain: { chat_thread_id: "t-now" }, conversations: { "brain-host": [] } }, {
    "app.pairing": () => pairing,
    "app.permissionGuide": (data: unknown) => (guides.push(data), data && typeof data === "object" && "permission" in data ? { step: "turn_on", listed: "off", guide: guides.length } : null),
  });
  const app = await open(APP, {
    platform: "macos", width: 1280, height: 800,
    storage: pairedTwo,
    host, network: { ...routes("http://127.0.0.1:1", desk), ...routes("http://127.0.0.1:2", lab) } as never,
  });
  await app.waitFor("id:home-cat", { timeout: 15_000 });
  await app.press("id:home-cat");
  await app.waitFor("id:computer-page", { timeout: 10_000 });
  return app;
}

type App = Awaited<ReturnType<typeof openMacs>>;
const restartPosts = (d: Daemon) => d.posts.filter((body) => body.restart === true).length;
async function toComputer(app: App, id: string) {
  // Its row opens its page; Use beside it switches (computers-page-redesign).
  await app.press(`id:computer-${id}-use`);
  await app.waitFor("id:home-cat", { timeout: 10_000 });
  await app.press("id:home-cat");
  await app.waitFor("id:computer-page", { timeout: 10_000 });
}

describe("Restart Mewla, followed to what it did", () => {
  test("Desk: it restarts and the grant counts: the row goes only once a reading says so; one restart asked, the button waits meanwhile", async () => {
    const desk = daemon("works");
    const app = await openMacs(desk, daemon("works"));
    await app.waitFor("text:Screen recording allowed · restart Mewla to use it", { timeout: 10_000 });
    await app.press(FIX);
    // A second press while it is followed asks nothing (the button waits).
    await app.press(FIX).catch(() => {});
    await app.waitUntil(() => !app.shows(FIX), { timeout: 20_000 });
    expect(desk.grant).toBe("granted");
    expect(restartPosts(desk)).toBe(1);
  }, 40_000);

  test("Desk: it restarts and still waits: the row says so and its next step is this Mac's guide, never Restart again", async () => {
    const desk = daemon("no_effect");
    const guides: unknown[] = [];
    const app = await openMacs(desk, daemon("works"), guides);
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    await app.waitFor("text:Screen recording still waits after Restart Mewla", { timeout: 20_000 });
    await app.waitFor("text:Mewla restarted and still can't use it. Check Mewla's entry in System Settings, or quit Mewla and open it again.", { timeout: 5_000 });
    expect(app.shows("text:Restart Mewla")).toBe(false);
    expect(restartPosts(desk)).toBe(1);
    // The step can be taken: this Mac's guide for that permission.
    await app.press(FIX);
    await app.waitUntil(() => guides.some((data) => JSON.stringify(data) === JSON.stringify({ permission: "screen_recording" })), { timeout: 5_000 });
    expect(restartPosts(desk)).toBe(1);
  }, 40_000);

  test("Lab: it restarts and still waits: the next step opens System Settings on Lab (its daemon), never this Mac's", async () => {
    const lab = daemon("no_effect");
    const guides: unknown[] = [];
    const app = await openMacs(daemon("works", { grant: "granted" }), lab, guides);
    await toComputer(app, "s2");
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    await app.waitFor("text:Screen recording still waits after Restart Mewla", { timeout: 20_000 });
    expect(app.texts()).toContain("Open on Lab");
    await app.press(FIX);
    await app.waitUntil(() => lab.posts.some((body) => body.fix === "open_settings"), { timeout: 5_000 });
    expect(guides).toEqual([]);
  }, 40_000);

  test("Desk: the daemon takes the request and never restarts: Mewla didn't restart, Check again; after the person quits and opens it, Check again says it restarted", async () => {
    const desk = daemon("stays");
    const app = await openMacs(desk, daemon("works"));
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    await app.waitFor("text:Mewla didn't restart. Quit Mewla and open it again, then check again.", { timeout: 70_000 });
    expect(app.texts()).toContain("Check again");
    expect(app.shows("text:Screen recording not allowed")).toBe(false);
    // The person quits Mewla and opens it again (a new process, still waiting): Check again reads it once.
    desk.process += 1;
    await app.press(FIX);
    await app.waitFor("text:Screen recording still waits after Restart Mewla", { timeout: 5_000 });
    expect(restartPosts(desk)).toBe(1);
  }, 90_000);

  test("Desk: the request fails: why, and Try again asks once more (one restart per press)", async () => {
    const desk = daemon("fails");
    const app = await openMacs(desk, daemon("works"));
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    await app.waitFor(NOTE, { timeout: 10_000 });
    await app.waitUntil(() => app.texts().some((text) => text.startsWith("Mewla couldn't restart: ") && text.includes("exit status 1")), { timeout: 5_000 });
    expect(app.texts()).toContain("Try again");
    await app.press(FIX);
    await app.waitUntil(() => restartPosts(desk) === 2, { timeout: 5_000 });
  }, 40_000);

  test("Desk after an update, not given: the new process reads off; the row is not allowed with its guide, and says Mewla restarted", async () => {
    const desk = daemon("works", { restartFor: "update", then: "off" });
    const app = await openMacs(desk, daemon("works"));
    await app.waitFor("text:Mewla was updated · restart it to use Screen recording", { timeout: 10_000 });
    await app.press(FIX);
    await app.waitFor("text:Screen recording not allowed", { timeout: 20_000 });
    await app.waitFor("text:Mewla restarted, and macOS doesn't count Screen recording for it.", { timeout: 5_000 });
    // Its guide, by what the tap does (computers-page-redesign's word, as Privacy & access's).
    expect(app.texts()).toContain("Allow");
  }, 40_000);

  test("A→B→A while the restart is followed: nothing of it is written after the switch; Desk's row is its own reading again", async () => {
    const desk = daemon("no_effect");
    const app = await openMacs(desk, daemon("works", { grant: "granted" }));
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    // Away and back while the daemon is away.
    await toComputer(app, "s2");
    await toComputer(app, "s1");
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.wait(8_000);
    // The restart Desk did (no effect) is Desk's own reading now, not a try from before the switch.
    expect(app.shows("text:Screen recording still waits after Restart Mewla")).toBe(false);
    expect(app.texts()).toContain("Restart Mewla");
    expect(restartPosts(desk)).toBe(1);
  }, 60_000);
});
