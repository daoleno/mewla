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

  test("one this computer does not list and its Brain names no Work for: said so, no terminal, the Sessions one tap away", async () => {
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [lent] }), storage: paired, platform: "android", network: expoTokenService });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.host.send("links.open", { url: "mewla://sessions/rw-unknown" });
    await app.waitFor("id:session-missing-none", { timeout: 10_000 });
    expect(app.texts()).toContain("Desk doesn't list this Session");
    // Asked, not guessed: its Brain was asked about it by this id.
    expect(app.host.posts().some((p) => JSON.stringify(p).includes("brain_session_works") && JSON.stringify(p).includes("rw-unknown"))).toBe(true);
    expect(app.shows("id:session-status")).toBe(false);
    expect(app.shows("id:session-elsewhere")).toBe(false);
    expect(app.texts().some((t) => /ended on another computer|deleted|removed/i.test(t))).toBe(false);
    await app.press("id:session-missing-all");
    await app.waitFor("id:sessions", { timeout: 10_000 });
  }, 30_000);

  test("one its Brain still names (a Worker that left the list) opens where it ran and its Work, not a terminal", async () => {
    const gone = { work_id: "w-gone", revision: 2, title: "Gate on Lab-Mini", status: "done", created_at: at, updated_at: at,
      worker_sessions: [{ session_id: "rw-pruned", name: "gate-p", provider: "claude", state: "done", live: false, joined_at: at, ended_at: at, updated_at: at }] };
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [lent], closed_work: [gone] }), storage: paired, platform: "android", network: expoTokenService });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.host.send("links.open", { url: "mewla://sessions/rw-pruned" });
    await app.waitFor("id:session-elsewhere", { timeout: 10_000 });
    await app.waitFor("id:session-elsewhere-work");
    expect(app.shows("id:session-status")).toBe(false);
    // Not listed: where it ran is known, why it went is not.
    expect(app.texts()).toContain("It ran on another computer and Desk no longer lists it.");
    await app.press("id:session-elsewhere-work");
    await app.waitFor("id:work-detail", { timeout: 10_000 });
  }, 30_000);

  test("when the computer can't be asked about it: said so with Try again, which asks again", async () => {
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [lent], replies: { brain_session_works: { type: "error", message: "link dropped" } } }), storage: paired, platform: "android", network: expoTokenService });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.host.send("links.open", { url: "mewla://sessions/rw-unknown" });
    await app.waitFor("id:session-missing-failed", { timeout: 10_000 });
    expect(app.texts()).toContain("Couldn't ask Desk about this Session");
    const asks = () => app.host.posts().filter((p) => JSON.stringify(p).includes("brain_session_works")).length;
    const before = asks();
    await app.press("id:session-missing-retry");
    await app.waitUntil(() => asks() > before, { timeout: 5_000 });
    await app.waitFor("id:session-missing-failed");
    expect(app.shows("id:session-status")).toBe(false);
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
