import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";

/**
 * computers round 5 (REVIEW-3d5bd004a dead end 1), by taps across three computers, each its own scripted daemon:
 * Desk (in use), Lab (where its Brain's Workers ran) and a decoy also named Lab with a Session of the same name. A Work
 * opens where the person is, with no switch; Open on says which Lab and switches to that one; there, a Worker that
 * ended with nothing to read says so and leads back to the Work (or the Worker) on Desk.
 */
describe("Open on another computer, and back", () => {
  const at = "2026-12-14T01:00:00.000Z";
  const LAB = "c".repeat(64);
  const DECOY = "e".repeat(64);
  const proxy = (id: string, name: string, extra: Record<string, unknown> = {}) => ({ id, name: `${name} (${id})`, cwd: "/srv/rig", command: "claude", status: "done", delegated: true, computer: "Lab", computer_id: LAB, started_at: at, updated_at: at, ...extra });
  const lent = (id: string, name: string, lentId: string, extra: Record<string, unknown> = {}) => ({ id, name, cwd: "/srv/rig", command: "claude", status: "done", delegated: true, lent_to: "Desk", lent_id: lentId, started_at: at, updated_at: at, ...extra });
  const gate = { work_id: "w-gate", revision: 2, title: "Gate on the Mini", status: "done", created_at: at, updated_at: at,
    worker_sessions: [{ session_id: "rw-3ba3", name: "gate-a4", provider: "claude", state: "done", live: false, joined_at: at, ended_at: at, updated_at: at }],
    thread: [{ id: "r1", kind: "worker", at, session_id: "rw-3ba3", name: "gate-a4", state: "done", text: "R-G gate report. L-G its last line." }] };
  const desk = { brain: {}, worker_sessions: [proxy("rw-3ba3", "gate-a4"), proxy("rw-77", "probe-77", { command: "bash", summary: "S-77 its own last line." })], closed_work: [gate] };
  const lab = { brain: {}, worker_sessions: [lent("mh-caad", "gate-a4", "rw-3ba3", { provider: "claude" }), lent("mh-77", "probe-77", "rw-77", { command: "bash" })], conversations: { "mh-caad": [] } };
  const say = (i: number, body: string) => ({ id: `d${i}`, seq: i, kind: "assistant_message", role: "assistant", timestamp: at, body });
  const decoy = { brain: {}, worker_sessions: [lent("mh-d1", "gate-a4", "rw-dddd", { provider: "claude" })], conversations: { "mh-d1": [say(1, "DECOY-9 the other Lab's gate-a4.")] } };
  const storage = { ...paired, "mewla:v3:servers": JSON.stringify([
    { id: "s1", name: "Desk", url: "ws://127.0.0.1:1/ws", daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64) },
    { id: "s2", name: "Lab", url: "ws://127.0.0.1:2/ws", daemonId: LAB, daemonPublicKey: "d".repeat(64) },
    { id: "s3", name: "Lab", url: "ws://127.0.0.1:3/ws", daemonId: DECOY, daemonPublicKey: "f".repeat(64) },
  ]) };
  const start = async () => {
    const app = await open(APP, { host: { ...phoneHost(desk), params: { daemon: desk, daemons: { "127.0.0.1:2/": lab, "127.0.0.1:3/": decoy } } } as never, storage, platform: "android", network: expoTokenService });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    return app;
  };
  const current = (app: Awaited<ReturnType<typeof start>>) => app.storage()["mewla:v1:current_server_id"];
  const never = (app: Awaited<ReturnType<typeof start>>) => app.texts().filter((t) => t === "Ready" || t === "Send a message to start." || t.includes("DECOY-9"));

  test("a Work on Lab's page opens its report on Desk, with no switch", async () => {
    const app = await start();
    await app.press("id:home-cat");
    await app.waitFor("id:computer-s2", { timeout: 10_000 });
    await app.press("id:computer-s2");
    await app.waitFor("text:Finished · 2", { timeout: 10_000 });
    await app.press("text:Show");
    await app.waitFor("id:computer-work-rw-3ba3", { timeout: 10_000 });
    await app.press("id:computer-work-rw-3ba3");
    await app.waitUntil(() => app.texts().some((t) => t.includes("L-G its last line.")), { timeout: 10_000 });
    expect(current(app)).toBe("s1");
    await app.back();
    await app.waitFor("id:computer-work-rw-3ba3", { timeout: 10_000 });
  }, 40_000);

  test("Desk's Worker page → Open on Lab (the one by its id) → nothing to read → back to its Work on Desk", async () => {
    const app = await start();
    await app.host.send("links.open", { url: "mewla://sessions/rw-3ba3" });
    await app.waitFor("id:session-elsewhere-open", { timeout: 10_000 });
    expect(app.texts()).toContain("Switches this app to Lab · ID cccccc");
    // Its Work, asked of Desk when the page opened: offered here too.
    await app.waitFor("id:session-elsewhere-work", { timeout: 5_000 });
    await app.press("id:session-elsewhere-open");
    await app.waitFor("id:session-nothing-here", { timeout: 10_000 });
    expect(current(app)).toBe("s2");
    expect(never(app)).toEqual([]);
    expect(app.shows("id:composer")).toBe(false);
    expect(app.texts()).toContain("Back to its Work on Desk");
    await app.press("id:session-nothing-back");
    await app.waitUntil(() => app.texts().some((t) => t.includes("L-G its last line.")), { timeout: 10_000 });
    expect(current(app)).toBe("s1");
  }, 40_000);

  test("Lab's page, a Worker with no Work → Open on Lab → nothing to read (no terminal) → back to that Worker on Desk", async () => {
    const app = await start();
    await app.press("id:home-cat");
    await app.waitFor("id:computer-s2", { timeout: 10_000 });
    await app.press("id:computer-s2");
    await app.waitFor("text:Finished · 2", { timeout: 10_000 });
    await app.press("text:Show");
    await app.waitFor("id:computer-work-rw-77-there", { timeout: 10_000 });
    expect(app.texts()).toContain("Open on Lab · ID cccccc");
    await app.press("id:computer-work-rw-77-there");
    await app.waitFor("id:session-nothing-here", { timeout: 10_000 });
    expect(current(app)).toBe("s2");
    expect(never(app)).toEqual([]);
    expect(app.texts()).toContain("Back to Desk");
    await app.press("id:session-nothing-back");
    await app.waitFor("text:S-77 its own last line.", { timeout: 10_000 });
    expect(current(app)).toBe("s1");
  }, 40_000);
});
