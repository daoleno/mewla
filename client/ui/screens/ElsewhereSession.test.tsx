import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, paired, phoneHost } from "../testing/fixtures";

const APP = "../FakeDaemonApp.tsx";

/**
 * A "rw-…" link is how one computer's Brain names a Worker it runs on another; the other computer lists that same
 * Session under its own id with the "rw-…" as its `lent_id`. "Open on Lab-Mini" lands there (computers round 3): it
 * must open that Session, never "It ended on another computer" about the computer it is on.
 */
describe("A Worker link by the id another computer's Brain gave it", () => {
  const at = "2026-12-14T01:00:00.000Z";
  const lent = { id: "mh-caad", name: "gate-a4", cwd: "/srv/rig", command: "claude", status: "done", delegated: true, lent_to: "Desk", lent_id: "rw-3ba3", started_at: at, updated_at: at };

  test("on the computer it ran on, opens that Session, the one listed under its own id", async () => {
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [lent] }), storage: paired, platform: "android", network: expoTokenService });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.host.send("links.open", { url: "mewla://sessions/rw-3ba3" });
    await app.waitFor("id:session-status", { timeout: 10_000 });
    expect(app.shows("id:session-elsewhere")).toBe(false);
    expect(app.texts().some((t) => t.includes("ended on another computer"))).toBe(false);
  }, 30_000);

  test("one this computer does not know is not said to have ended on another computer", async () => {
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [lent] }), storage: paired, platform: "android", network: expoTokenService });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.host.send("links.open", { url: "mewla://sessions/rw-unknown" });
    await app.waitFor("id:session-status", { timeout: 10_000 });
    expect(app.shows("id:session-elsewhere")).toBe(false);
    expect(app.texts().some((t) => t.includes("ended on another computer"))).toBe(false);
  }, 30_000);

  test("opened before the computer's list is in (a computer just switched to), waits for it, then opens that Session", async () => {
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [lent] }), storage: paired, platform: "android", network: expoTokenService });
    await app.host.send("links.open", { url: "mewla://sessions/rw-3ba3" });
    await app.waitFor("id:session-status", { timeout: 15_000 });
    // That Session itself (its name, its state), not a page for an id this computer does not list.
    await app.waitUntil(() => app.texts().some((t) => t.includes("gate-a4")), { timeout: 5_000 });
    expect(app.shows("id:session-elsewhere")).toBe(false);
    expect(app.texts().some((t) => t.includes("ended on another computer"))).toBe(false);
  }, 30_000);
});
