import { describe, expect, open, test } from "nsh/test";
import { pairedTwo, phoneHost } from "../testing/fixtures";

// REVIEW-919a184d9: Restart Mewla for a permission waiting for Mewla to start again, on Settings › Permissions,
// followed to what it did, with a step that can be taken when it did not put the permission in effect. Seen from a
// phone: Desk (s1, in use) and Lab (s2) are other people's Macs; each daemon is faked over /agent-use with its process
// (`started`), a restart that is away for some reads, and what the new process reads. (These ran on Mewla for Mac with
// Desk as This Mac before; nothing here needs the host's guide, so the phone keeps them: the lines name the computer.)
const APP = "../FakeDaemonApp.tsx";
const ROW = "id:permissions-screen_recording";
const FIX = "id:permissions-screen_recording-restart";
const json = (status: number, body: unknown) => ({ status, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
/** The row's line after a restart that still waits (core restartTryWords, another computer). */
const stillWaits = (name: string) => `Mewla on ${name} restarted and macOS still doesn't let it use Screen recording. In System Settings there, turn Mewla off and on again, or quit Mewla there and open it again.`;
const opened = (name: string) => `Once Mewla is off and on again in System Settings on ${name}, restart Mewla.`;
const GIVEN = "Allowed in macOS. It counts once Mewla restarts.";
/** The row's line: under the Screen recording row, never another's. */
const said = (line: string) => `${ROW} >> text:${line}`;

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
  /** The old process answers every read until the test lets it go (a restart that has not started yet). */
  hold: boolean;
  posts: Record<string, unknown>[];
}
const daemon = (mode: Mode, over: Partial<Daemon> = {}): Daemon => ({ grant: "restart", restartFor: "grant", process: 1, mode, then: "granted", away: 0, awayFor: 2, lateBy: 0, late: 0, blipFor: 0, blip: 0, restarts: 0, hold: false, posts: [], ...over });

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
      if (d.hold) return json(200, status(d));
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
    [`GET ${url}/computers`]: () => json(200, { computers: [] }),
  };
}

async function openDesk(desk: Daemon, lab: Daemon, guides: unknown[] = [], twin?: Daemon) {
  // A phone has no host guide: any call of it is a failure (`guides` stays empty).
  const host = phoneHost({ brain: { chat_thread_id: "t-now" }, conversations: { "brain-host": [] } }, {
    "app.permissionGuide": (data: unknown) => (guides.push(data), null),
  });
  const app = await open(APP, {
    width: 390, height: 844,
    // With `twin`, a third computer also called Lab (s3), its own daemon.
    storage: twin ? { ...pairedTwo, "mewla:v3:servers": JSON.stringify([...JSON.parse(pairedTwo["mewla:v3:servers"]), { id: "s3", name: "Lab", url: "ws://127.0.0.1:3/ws", daemonId: "e".repeat(64), daemonPublicKey: "f".repeat(64) }]) } : pairedTwo,
    host, network: { ...routes("http://127.0.0.1:1", desk), ...routes("http://127.0.0.1:2", lab), ...(twin ? routes("http://127.0.0.1:3", twin) : {}) } as never,
  });
  await app.waitFor("id:home-cat", { timeout: 15_000 });
  await openPermissions(app);
  return app;
}

type App = Awaited<ReturnType<typeof openDesk>>;
/** The computer page's Permissions row: Settings › Permissions of the computer in use. */
async function openPermissions(app: App) {
  await app.press("id:home-cat");
  await app.waitFor("id:computer-permissions", { timeout: 10_000 });
  await app.press("id:computer-permissions");
  await app.waitFor("id:permissions-page", { timeout: 10_000 });
}
const restartPosts = (d: Daemon) => d.posts.filter((body) => body.restart === true).length;
async function toComputer(app: App, id: string) {
  // Off Permissions to the computer page; the computer's row opens its page, whose Use switches (owner 12-17), then its
  // Permissions anew.
  await app.back();
  await app.waitFor(`id:computer-${id}`, { timeout: 10_000 });
  await app.press(`id:computer-${id}`);
  await app.waitFor("id:computer-detail-switch", { timeout: 10_000 });
  await app.press("id:computer-detail-switch");
  await app.waitFor("id:home-cat", { timeout: 10_000 });
  await openPermissions(app);
}

describe("Restart Mewla, followed to what it did", () => {
  test("Desk: it restarts and the grant counts: the row goes only once a reading says so; one restart asked, the button waits meanwhile", async () => {
    const desk = daemon("works");
    const app = await openDesk(desk, daemon("works"));
    await app.waitFor(said(GIVEN), { timeout: 10_000 });
    await app.press(FIX);
    // A second press while it is followed asks nothing (the button waits).
    await app.press(FIX).catch(() => {});
    await app.waitUntil(() => !app.shows(FIX) && app.shows("id:permissions-screen_recording-state"), { timeout: 20_000 });
    expect(desk.grant).toBe("granted");
    expect(restartPosts(desk)).toBe(1);
  }, 40_000);

  test("Desk: it restarts and still waits: the row says so; its next step opens System Settings on the list (the daemon), then Restart Mewla once more", async () => {
    const desk = daemon("no_effect");
    const guides: unknown[] = [];
    const app = await openDesk(desk, daemon("works"), guides);
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    await app.waitFor(said(stillWaits("Desk")), { timeout: 20_000 });
    expect(app.shows(`${FIX} >> text:Open System Settings`)).toBe(true);
    expect(app.shows("text:Restart Mewla")).toBe(false);
    expect(restartPosts(desk)).toBe(1);
    // The step does something: the daemon opens System Settings on that permission's list.
    await app.press(FIX);
    await app.waitUntil(() => desk.posts.some((body) => body.fix === "open_settings" && body.permission === "screen_recording"), { timeout: 5_000 });
    // What is left once Mewla is off and on again there: one more Restart Mewla.
    await app.waitFor(said(opened("Desk")), { timeout: 5_000 });
    expect(app.shows(`${FIX} >> text:Restart Mewla`)).toBe(true);
    expect(restartPosts(desk)).toBe(1);
    // That restart still waits too: no round again (neither System Settings nor Restart): the whole app, then Check again.
    await app.press(FIX);
    await app.waitFor(said("Mewla on Desk still can't use Screen recording. Quit Mewla there and open it again, then check again. If it still waits, remove Mewla from the list in System Settings and add it again."), { timeout: 20_000 });
    expect(restartPosts(desk)).toBe(2);
    expect(app.shows(`${FIX} >> text:Check again`)).toBe(true);
    await app.press(FIX);
    await app.wait(3_000);
    expect(restartPosts(desk)).toBe(2);
    expect(desk.posts.filter((body) => body.fix === "open_settings").length).toBe(1);
    expect(guides).toEqual([]);
  }, 60_000);

  test("Lab in use: it restarts and still waits: the next step opens System Settings on Lab (its daemon), never Desk's", async () => {
    const lab = daemon("no_effect");
    const desk = daemon("works", { grant: "granted" });
    const guides: unknown[] = [];
    const app = await openDesk(desk, lab, guides);
    await toComputer(app, "s2");
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    await app.waitFor(said(stillWaits("Lab")), { timeout: 20_000 });
    // What it opens, not "Open on Lab" (that is the switch to a computer; integration).
    expect(app.shows(`${FIX} >> text:Open System Settings`)).toBe(true);
    expect(app.texts().some((t) => t.startsWith("Open on"))).toBe(false);
    await app.press(FIX);
    await app.waitUntil(() => lab.posts.some((body) => body.fix === "open_settings" && body.permission === "screen_recording"), { timeout: 5_000 });
    expect(guides).toEqual([]);
    // Lab's daemon only, once; the app stays on Lab.
    expect(lab.posts.filter((body) => body.fix === "open_settings").length).toBe(1);
    expect(desk.posts).toEqual([]);
    expect(app.storage()["mewla:v1:current_server_id"]).toBe("s2");
    await app.waitFor(said(opened("Lab")), { timeout: 5_000 });
  }, 40_000);

  test("two computers called Lab: the one in use is named by its id; Open System Settings asks only its daemon, for that permission; no switch", async () => {
    const lab = daemon("no_effect");
    const twin = daemon("no_effect");
    const desk = daemon("works", { grant: "granted" });
    const guides: unknown[] = [];
    const app = await openDesk(desk, lab, guides, twin);
    await toComputer(app, "s2");
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    await app.waitUntil(() => app.texts().some((t) => t.includes("Mewla on Lab · ID cccccc restarted")), { timeout: 20_000 });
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
    const app = await openDesk(desk, daemon("works"), guides);
    await app.waitFor(said(GIVEN), { timeout: 10_000 });
    await app.press(FIX);
    let lines: string[] = [];
    await app.waitUntil(() => {
      lines = [...lines, ...app.texts().filter((text) => /restarted|still waits|didn't restart|hasn't answered|hasn't read|System Settings/.test(text)
        // "Mewla is back" only for the new process, never for the same one answering after the failed read.
        || (desk.process === 1 && /Mewla is back/.test(text)))];
      return desk.process === 2 && !app.shows(FIX);
    }, { timeout: 30_000 });
    expect(desk.grant).toBe("granted");
    expect(lines).toEqual([]);
    expect(restartPosts(desk)).toBe(1);
    expect(desk.posts.some((body) => body.fix === "open_settings")).toBe(false);
    expect(guides).toEqual([]);
  }, 40_000);

  test("Desk: the daemon takes the request and never restarts: Mewla didn't restart, Check again; after the person quits and opens it, Check again says it restarted", async () => {
    const desk = daemon("stays");
    const app = await openDesk(desk, daemon("works"));
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    await app.waitFor(said("Mewla on Desk didn't restart. Quit Mewla there and open it again, then check again."), { timeout: 70_000 });
    expect(app.shows(`${FIX} >> text:Check again`)).toBe(true);
    // Still a restart row: never the not-allowed row's Allow.
    expect(app.shows("id:permissions-screen_recording-allow")).toBe(false);
    // The person quits Mewla and opens it again (a new process, still waiting): Check again reads it once.
    desk.process += 1;
    await app.press(FIX);
    await app.waitFor(said(stillWaits("Desk")), { timeout: 5_000 });
    expect(restartPosts(desk)).toBe(1);
  }, 90_000);

  test("Desk: the request fails: why, and Try again asks once more (one restart per press)", async () => {
    const desk = daemon("fails");
    const app = await openDesk(desk, daemon("works"));
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    await app.waitFor(said("Mewla on Desk couldn't restart (exit status 1). Try again, or quit Mewla there and open it again."), { timeout: 10_000 });
    expect(app.shows(`${FIX} >> text:Try again`)).toBe(true);
    expect(restartPosts(desk)).toBe(1);
    await app.press(FIX);
    await app.waitUntil(() => restartPosts(desk) === 2, { timeout: 5_000 });
  }, 40_000);

  test("Desk after an update, not given: the new process reads off; the row is not allowed with its Allow, and says Mewla restarted", async () => {
    const desk = daemon("works", { restartFor: "update", then: "off" });
    const app = await openDesk(desk, daemon("works"));
    await app.waitFor(said("Mewla was updated. It reads this once Mewla restarts."), { timeout: 10_000 });
    await app.press(FIX);
    await app.waitFor("id:permissions-screen_recording-allow", { timeout: 20_000 });
    await app.waitFor(said("Mewla restarted, and macOS doesn't count Screen recording for it."), { timeout: 5_000 });
    // Its guide, by what the tap does.
    expect(app.shows("id:permissions-screen_recording-allow >> text:Allow")).toBe(true);
    expect(restartPosts(desk)).toBe(1);
  }, 40_000);

  test("A→B→A while the restart is followed: nothing of it is written after the switch; Desk's row is its own reading again", async () => {
    const desk = daemon("no_effect");
    const app = await openDesk(desk, daemon("works", { grant: "granted" }));
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    // Away and back while the daemon is away.
    await toComputer(app, "s2");
    await toComputer(app, "s1");
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.wait(8_000);
    // The restart Desk did (no effect) is Desk's own reading now, not a try from before the switch.
    expect(app.texts().some((t) => t.includes("restarted and macOS still"))).toBe(false);
    expect(app.shows(said(GIVEN))).toBe(true);
    expect(app.shows(`${FIX} >> text:Restart Mewla`)).toBe(true);
    expect(restartPosts(desk)).toBe(1);
  }, 60_000);

  // Before, the computer page's row was pressed again after A→B→A and joined the restart still followed. On
  // Permissions a restart being followed makes that computer's restart buttons wait (restartTries `restarting`, as Mac
  // Settings' Privacy & access did), and the follow lasts while the computer is paired and nothing switched, whether
  // the page that pressed is open or not. A second page over the first: no second restart, its button waits while the
  // first is followed, and it says how that one ended.
  test("Desk's Permissions opened again while its restart is followed: the button waits (no second restart) and says how it ended", async () => {
    // The old process answers until the second page is open and pressed there; then it goes.
    const desk = daemon("no_effect", { hold: true });
    const app = await openDesk(desk, daemon("works", { grant: "granted" }));
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    // Lab's Permissions over Desk's, then Desk's again over it (from Lab's Other computers).
    await app.waitFor("id:permissions-other-s2", { timeout: 10_000 });
    await app.press("id:permissions-other-s2");
    await app.waitFor("text:Agents can use Lab", { timeout: 10_000 });
    await app.waitFor("id:permissions-other-s1", { timeout: 10_000 });
    await app.press("id:permissions-other-s1");
    await app.waitFor("text:Agents can use Desk", { timeout: 10_000 });
    expect(app.shows("text:Agents can use Lab")).toBe(false);
    // Desk's restart is still under way: the button waits; a press asks nothing.
    await app.waitFor(`${FIX}-ring`, { timeout: 5_000 });
    await app.press(FIX).catch(() => {});
    await app.wait(500);
    expect(restartPosts(desk)).toBe(1);
    desk.hold = false;
    await app.waitFor(said(stillWaits("Desk")), { timeout: 30_000 });
    expect(restartPosts(desk)).toBe(1);
    // Nothing of the press is left saying it restarts.
    expect(app.shows("text:Restarting Mewla…")).toBe(false);
  }, 60_000);

  test("left and opened again while Desk's restart is followed: the button waits, no second restart, and it says how it ended", async () => {
    const desk = daemon("no_effect", { hold: true });
    const app = await openDesk(desk, daemon("works", { grant: "granted" }));
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    await app.waitFor(`${FIX}-ring`, { timeout: 5_000 });
    // Back to the computer page, the restart still under way, then Permissions again.
    await app.back();
    await app.waitFor("id:computer-permissions", { timeout: 10_000 });
    await app.press("id:computer-permissions");
    await app.waitFor("id:permissions-page", { timeout: 10_000 });
    await app.waitFor(`${FIX}-ring`, { timeout: 5_000 });
    await app.press(FIX).catch(() => {});
    await app.wait(500);
    expect(restartPosts(desk)).toBe(1);
    desk.hold = false;
    await app.waitFor(said(stillWaits("Desk")), { timeout: 30_000 });
    expect(restartPosts(desk)).toBe(1);
    expect(app.shows("text:Restarting Mewla…")).toBe(false);
  }, 60_000);

  test("what a restart left stays with Desk's row across A→B→A; a new Desk process still waiting reads as Check again would", async () => {
    const desk = daemon("no_effect");
    const app = await openDesk(desk, daemon("works", { grant: "granted" }));
    await app.waitFor(FIX, { timeout: 10_000 });
    await app.press(FIX);
    await app.waitFor(said(stillWaits("Desk")), { timeout: 20_000 });
    await toComputer(app, "s2");
    expect(app.texts().some((t) => t.includes("restarted and macOS still"))).toBe(false);
    await toComputer(app, "s1");
    await app.waitFor(said(stillWaits("Desk")), { timeout: 10_000 });
    expect(app.shows(`${FIX} >> text:Open System Settings`)).toBe(true);
    // System Settings opened: one restart more is the step.
    await app.press(FIX);
    await app.waitFor(said(opened("Desk")), { timeout: 5_000 });
    // Quit and opened again instead (another process, still waiting), seen across A→B→A: what Check again makes of
    // that reading (REVIEW-5b2c3b67d): it restarted and still waits, System Settings again; never the old process's end.
    desk.process += 1;
    await toComputer(app, "s2");
    await toComputer(app, "s1");
    await app.waitFor(said(stillWaits("Desk")), { timeout: 10_000 });
    expect(app.shows(`${FIX} >> text:Open System Settings`)).toBe(true);
    expect(restartPosts(desk)).toBe(1);
  }, 60_000);
});
