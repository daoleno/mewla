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
  /** How many reads a restart is away for. */
  awayFor: number;
  /** How many reads the old process still answers before it goes (a restart that takes a moment to start). */
  lateBy: number;
  late: number;
  /** How many reads fail right after the request, the same process still there (the network, not the restart). */
  blipFor: number;
  blip: number;
  restarts: number;
  posts: Record<string, unknown>[];
}
const daemon = (mode: Mode, over: Partial<Daemon> = {}): Daemon => ({ grant: "restart", restartFor: "grant", process: 1, mode, then: "granted", away: 0, awayFor: 2, lateBy: 0, late: 0, blipFor: 0, blip: 0, restarts: 0, posts: [], ...over });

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
      if (d.blip > 0) {
        d.blip -= 1;
        return json(503, { error: "network" });
      }
      if (d.late > 0) {
        d.late -= 1;
        if (d.late === 0) d.away = d.awayFor;
        return json(200, status(d));
      }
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
        d.blip = d.blipFor;
        // The daemon answers first, then is away while it starts again (none: it never restarts).
        if (d.mode !== "stays" && d.lateBy > 0) d.late = d.lateBy;
        else if (d.mode !== "stays") d.away = d.awayFor;
        return json(200, before);
      }
      return json(200, status(d));
    },
  };
}

async function openMacs(desk: Daemon, lab: Daemon, guides: unknown[] = [], twin?: Daemon) {
  const host = phoneHost({ brain: { chat_thread_id: "t-now" }, conversations: { "brain-host": [] } }, {
    "app.pairing": () => pairing,
    // As the real host answers for a grant waiting for a restart: macOS lists Mewla on, so its guide has no step to
    // show (permission_flow first_step: Listed::Granted is Step::Granted, no list opened, no panel).
    "app.permissionGuide": (data: unknown) => (guides.push(data), data && typeof data === "object" && "permission" in data ? { step: "granted", listed: "granted", guide: guides.length } : null),
  });
  const app = await open(APP, {
    platform: "macos", width: 1280, height: 800,
    // With `twin`, a third computer also called Lab (s3), its own daemon.
    storage: twin ? { ...pairedTwo, "mewla:v3:servers": JSON.stringify([...JSON.parse(pairedTwo["mewla:v3:servers"]), { id: "s3", name: "Lab", url: "ws://127.0.0.1:3/ws", daemonId: "e".repeat(64), daemonPublicKey: "f".repeat(64) }]) } : pairedTwo,
    host, network: { ...routes("http://127.0.0.1:1", desk), ...routes("http://127.0.0.1:2", lab), ...(twin ? routes("http://127.0.0.1:3", twin) : {}) } as never,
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

  test("Desk: it restarts and still waits: the row says so; its next step opens System Settings on the list (the daemon), then Restart Mewla once more", async () => {
    const desk = daemon("no_effect");
    const guides: unknown[] = [];
    const app = await openMacs(desk, daemon("works"), guides);
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    await app.waitFor("text:Screen recording still waits after Restart Mewla", { timeout: 20_000 });
    await app.waitFor("text:Mewla restarted and macOS still doesn't let it use Screen recording. In System Settings, turn Mewla off and on again, or quit Mewla and open it again.", { timeout: 5_000 });
    expect(app.texts()).toContain("Open System Settings");
    expect(app.shows("text:Restart Mewla")).toBe(false);
    expect(restartPosts(desk)).toBe(1);
    // The step does something: the daemon opens System Settings on that permission's list (the host's guide, with
    // macOS listing Mewla on, opens nothing).
    await app.press(FIX);
    await app.waitUntil(() => desk.posts.some((body) => body.fix === "open_settings" && body.permission === "screen_recording"), { timeout: 5_000 });
    // What is left once Mewla is off and on again there: one more Restart Mewla.
    await app.waitFor("text:Once Mewla is off and on again in System Settings, restart Mewla.", { timeout: 5_000 });
    expect(app.texts()).toContain("Restart Mewla");
    expect(restartPosts(desk)).toBe(1);
    // That restart still waits too: no round again (neither System Settings nor Restart): the whole app, then Check again.
    await app.press(FIX);
    await app.waitFor("text:Mewla still can't use Screen recording. Quit Mewla and open it again, then check again. If it still waits, remove Mewla from the list in System Settings and add it again.", { timeout: 20_000 });
    expect(restartPosts(desk)).toBe(2);
    expect(app.texts()).toContain("Check again");
    await app.press(FIX);
    await app.wait(3_000);
    expect(restartPosts(desk)).toBe(2);
    expect(desk.posts.filter((body) => body.fix === "open_settings").length).toBe(1);
  }, 60_000);

  test("Lab: it restarts and still waits: the next step opens System Settings on Lab (its daemon), never this Mac's", async () => {
    const lab = daemon("no_effect");
    const guides: unknown[] = [];
    const app = await openMacs(daemon("works", { grant: "granted" }), lab, guides);
    await toComputer(app, "s2");
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    await app.waitFor("text:Screen recording still waits after Restart Mewla", { timeout: 20_000 });
    // What it opens, not "Open on Lab" (that is the switch to a computer; integration).
    expect(app.texts()).toContain("Open System Settings");
    expect(app.texts().some((t) => t.startsWith("Open on"))).toBe(false);
    await app.press(FIX);
    await app.waitUntil(() => lab.posts.some((body) => body.fix === "open_settings" && body.permission === "screen_recording"), { timeout: 5_000 });
    expect(guides).toEqual([]);
    // Lab's daemon only, once; the app stays on Lab.
    expect(lab.posts.filter((body) => body.fix === "open_settings").length).toBe(1);
    expect(app.storage()["mewla:v1:current_server_id"]).toBe("s2");
    await app.waitFor("text:Once Mewla is off and on again in System Settings on Lab, restart Mewla.", { timeout: 5_000 });
  }, 40_000);

  test("two computers called Lab: the one in use is named by its id; Open System Settings asks only its daemon, for that permission; no switch", async () => {
    const lab = daemon("no_effect");
    const twin = daemon("no_effect");
    const desk = daemon("works", { grant: "granted" });
    const guides: unknown[] = [];
    const app = await openMacs(desk, lab, guides, twin);
    await toComputer(app, "s2");
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    await app.waitFor("text:Screen recording still waits after Restart Mewla", { timeout: 20_000 });
    await app.waitUntil(() => app.texts().some((t) => t.includes("Mewla on Lab · ID cccccc restarted")), { timeout: 5_000 });
    await app.press(FIX);
    await app.waitUntil(() => lab.posts.some((body) => body.fix === "open_settings"), { timeout: 5_000 });
    await app.wait(500);
    expect(lab.posts.filter((body) => body.fix === "open_settings")).toEqual([{ fix: "open_settings", permission: "screen_recording" }]);
    expect(twin.posts).toEqual([]);
    expect(desk.posts.filter((body) => body.fix === "open_settings")).toEqual([]);
    expect(restartPosts(lab)).toBe(1);
    expect(guides).toEqual([]);
    expect(app.storage()["mewla:v1:current_server_id"]).toBe("s2");
  }, 40_000);

  // REVIEW-5b2c3b67d: a read fails once, the same process answers still waiting, then the restart comes and counts.
  test("Desk: a failed read, then the same Mewla still waiting, then the new one in effect: it waits for that, one restart, no System Settings", async () => {
    const desk = daemon("works", { blipFor: 1, lateBy: 3 });
    const guides: unknown[] = [];
    const app = await openMacs(desk, daemon("works"), guides);
    await app.waitFor("text:Screen recording allowed · restart Mewla to use it", { timeout: 10_000 });
    await app.press(FIX);
    let said: string[] = [];
    await app.waitUntil(() => {
      said = [...said, ...app.texts().filter((text) => /restarted|still waits|didn't restart|hasn't answered|hasn't read|System Settings/.test(text)
        // "Mewla is back" only for the new process, never for the same one answering after the failed read.
        || (desk.process === 1 && /Mewla is back/.test(text)))];
      return desk.process === 2 && !app.shows(FIX);
    }, { timeout: 30_000 });
    expect(desk.grant).toBe("granted");
    expect(said).toEqual([]);
    expect(restartPosts(desk)).toBe(1);
    expect(desk.posts.some((body) => body.fix === "open_settings")).toBe(false);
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
    await app.waitUntil(() => app.texts().some((text) => text === "Mewla couldn't restart (exit status 1). Try again, or quit Mewla and open it again."), { timeout: 5_000 });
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

  test("A→B→A, then Restart Mewla again while the first is still followed: it joins that one (no second restart) and says how it ended", async () => {
    // The old process answers for a few more reads before it goes: time for away and back, and a press again.
    const desk = daemon("no_effect", { lateBy: 8 });
    const app = await openMacs(desk, daemon("works", { grant: "granted" }));
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    await toComputer(app, "s2");
    await toComputer(app, "s1");
    // The page here is new, and Desk's restart is still under way: the press joins it.
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    await app.waitFor("text:Screen recording still waits after Restart Mewla", { timeout: 30_000 });
    expect(restartPosts(desk)).toBe(1);
    // Nothing of the press is left saying it restarts.
    expect(app.shows("text:Restarting Mewla…")).toBe(false);
  }, 60_000);

  test("what a restart left stays with Desk's row across A→B→A; a new Desk process still waiting reads as Check again would", async () => {
    const desk = daemon("no_effect");
    const app = await openMacs(desk, daemon("works", { grant: "granted" }));
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    await app.waitFor("text:Screen recording still waits after Restart Mewla", { timeout: 20_000 });
    await toComputer(app, "s2");
    expect(app.shows("text:Screen recording still waits after Restart Mewla")).toBe(false);
    await toComputer(app, "s1");
    await app.waitFor("text:Screen recording still waits after Restart Mewla", { timeout: 10_000 });
    expect(app.texts()).toContain("Open System Settings");
    // System Settings opened: one restart more is the step.
    await app.press(FIX);
    await app.waitFor("text:Once Mewla is off and on again in System Settings, restart Mewla.", { timeout: 5_000 });
    // Quit and opened again instead (another process, still waiting), seen across A→B→A: what Check again makes of
    // that reading (REVIEW-5b2c3b67d): it restarted and still waits, System Settings again; never the old process's end.
    desk.process += 1;
    await toComputer(app, "s2");
    await toComputer(app, "s1");
    await app.waitFor("text:Mewla restarted and macOS still doesn't let it use Screen recording. In System Settings, turn Mewla off and on again, or quit Mewla and open it again.", { timeout: 10_000 });
    expect(app.texts()).toContain("Open System Settings");
    expect(restartPosts(desk)).toBe(1);
  }, 60_000);
});
