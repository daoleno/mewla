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

/**
 * computers round 5 (REVIEW-3d5bd004a): "Open on Lab-Mini" landed on that computer's Session, which said "Ready, send a
 * message to start" for a Worker that had ended, and Back led to its Brain. A Session run here for another computer's
 * Brain that ended with nothing to show says so, and leads back to the computer and Work the switch came from.
 */
describe("A Session run here for another computer's Brain, after its agent ended", () => {
  const at = "2026-12-14T01:00:00.000Z";
  const ts = (i: number) => new Date(Date.UTC(2026, 11, 14, 1, 0, i)).toISOString();
  const say = (i: number, body: string) => ({ id: `m${i}`, seq: i, kind: i % 2 ? "assistant_message" : "user_message", role: i % 2 ? "assistant" : "user", timestamp: ts(i), body });
  const lent = (over: Record<string, unknown> = {}) => ({ id: "mh-caad", name: "gate-a4", cwd: "/srv/rig", command: "claude", status: "done", delegated: true, lent_to: "Desk", lent_id: "rw-3ba3", started_at: at, updated_at: at, ...over });
  const gate = { work_id: "w-gate", revision: 2, title: "Gate on the Mini", status: "done", created_at: at, updated_at: at,
    worker_sessions: [{ session_id: "rw-3ba3", name: "gate-a4", provider: "claude", state: "done", live: false, joined_at: at, ended_at: at, updated_at: at }],
    thread: [{ id: "r1", kind: "worker", at, session_id: "rw-3ba3", name: "gate-a4", state: "done", text: "R-G gate report. L-G its last line." }] };
  // Desk (current), Lab (the Mini it ran on) and a decoy that is also called Desk.
  const three = { ...paired, "mewla:v3:servers": JSON.stringify([
    { id: "s1", name: "Desk", url: "ws://127.0.0.1:1/ws", daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64) },
    { id: "s2", name: "Lab", url: "ws://127.0.0.1:2/ws", daemonId: "c".repeat(64), daemonPublicKey: "d".repeat(64) },
    { id: "s3", name: "Desk", url: "ws://127.0.0.1:3/ws", daemonId: "e".repeat(64), daemonPublicKey: "f".repeat(64) },
  ]) };
  const NEVER = ["Ready", "Send a message to start."];

  test("with an empty chat: nothing to read, said so; no invitation to start; back to its Work on the right Desk", async () => {
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [lent({ provider: "claude" })], conversations: { "mh-caad": [] }, closed_work: [gate] }), storage: three, platform: "android", network: expoTokenService });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    // The switch "Open on Lab" makes: to Lab, from Desk (s1) and its Work there.
    await app.host.send("links.open", { url: "mewla://sessions/rw-3ba3?serverId=s2&from=s1&work=w-gate" });
    await app.waitFor("id:session-nothing-here", { timeout: 10_000 });
    expect(app.storage()["mewla:v1:current_server_id"]).toBe("s2");
    expect(app.texts()).toContain("Nothing to read here");
    expect(app.texts().filter((t) => NEVER.includes(t))).toEqual([]);
    expect(app.shows("id:composer")).toBe(false);
    // The Desk it came from, told from the other Desk by its id; never guessed from the name it was lent to.
    expect(app.texts()).toContain("Back to its Work on Desk · ID aaaaaa");
    await app.press("id:session-nothing-back");
    await app.waitFor("id:work-detail", { timeout: 10_000 });
    expect(app.storage()["mewla:v1:current_server_id"]).toBe("s1");
    await app.waitUntil(() => app.texts().some((t) => t.includes("L-G its last line.")), { timeout: 5_000 });
  }, 40_000);

  test("with no chat at all (a terminal agent): the same page, no empty terminal; with no origin, All Sessions", async () => {
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [lent({ command: "bash" })] }), storage: paired, platform: "android", network: expoTokenService });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.host.send("links.open", { url: "mewla://sessions/rw-3ba3" });
    await app.waitFor("id:session-nothing-here", { timeout: 10_000 });
    expect(app.shows("id:session-nothing-back")).toBe(false);
    await app.press("id:session-nothing-all");
    await app.waitFor("id:sessions", { timeout: 10_000 });
  }, 30_000);

  test("one that only reported its work done still has its terminal", async () => {
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [lent({ command: "bash", process_id: 77 })] }), storage: paired, platform: "android", network: expoTokenService });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.host.send("links.open", { url: "mewla://sessions/rw-3ba3" });
    await app.waitFor("id:session-status", { timeout: 10_000 });
    expect(app.shows("id:session-nothing-here")).toBe(false);
  }, 30_000);

  test("with its conversation: the conversation, as any Session's; nothing said over it", async () => {
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [lent({ provider: "claude" })], conversations: { "mh-caad": [say(0, "Run the gate."), say(1, "H-1 the gate ran green.")] } }), storage: paired, platform: "android", network: expoTokenService });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.host.send("links.open", { url: "mewla://sessions/rw-3ba3?from=s1" });
    await app.waitFor("text:H-1 the gate ran green.", { timeout: 10_000 });
    expect(app.shows("id:session-nothing-here")).toBe(false);
  }, 30_000);

  test("still running: its Session as ever (the composer, no page over it)", async () => {
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [lent({ provider: "claude", status: "running" })], conversations: { "mh-caad": [] } }), storage: paired, platform: "android", network: expoTokenService });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.host.send("links.open", { url: "mewla://sessions/rw-3ba3" });
    await app.waitFor("id:composer", { timeout: 10_000 });
    await app.wait(800);
    expect(app.shows("id:session-nothing-here")).toBe(false);
  }, 30_000);

  test("its Switch to names the computer it switches to, by id beside a same-name decoy, and switches to that one", async () => {
    const proxy = { id: "rw-9", name: "gate-9 (rw-9)", cwd: "/srv/rig", command: "claude", status: "done", delegated: true, computer: "Lab", computer_id: "c".repeat(64), started_at: at, updated_at: at };
    const twins = { ...paired, "mewla:v3:servers": JSON.stringify([
      { id: "s1", name: "Desk", url: "ws://127.0.0.1:1/ws", daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64) },
      { id: "s2", name: "Lab", url: "ws://127.0.0.1:2/ws", daemonId: "c".repeat(64), daemonPublicKey: "d".repeat(64) },
      { id: "s3", name: "Lab", url: "ws://127.0.0.1:3/ws", daemonId: "e".repeat(64), daemonPublicKey: "f".repeat(64) },
    ]) };
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [proxy] }), storage: twins, platform: "android", network: expoTokenService });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.host.send("links.open", { url: "mewla://sessions/rw-9" });
    await app.waitFor("id:session-elsewhere-open", { timeout: 10_000 });
    expect(app.texts()).toContain("Switch to Lab · ID cccccc");
    await app.press("id:session-elsewhere-open");
    await app.waitUntil(() => app.storage()["mewla:v1:current_server_id"] !== "s1", { timeout: 8_000 });
    expect(app.storage()["mewla:v1:current_server_id"]).toBe("s2");
  }, 30_000);
});

/** computers round 5 (REVIEW-3d5bd004a): a browser pairs no other computer, so its page points to Mewla on that one. */
describe("A Worker of a computer this browser cannot pair", () => {
  const at = "2026-12-14T01:00:00.000Z";
  const proxy = (status: string) => ({ id: "rw-9", name: "gate-9 (rw-9)", cwd: "/srv/rig", command: "claude", status, delegated: true, computer: "Lab", computer_id: "c".repeat(64), started_at: at, updated_at: at });
  for (const status of ["running", "done"]) test(`${status}: Mewla on it is the way; no Pair asked of a browser`, async () => {
    const app = await open(APP, { host: phoneHost({ brain: {}, worker_sessions: [proxy(status)] }), storage: paired, platform: "web", network: expoTokenService });
    await app.waitFor("id:home-cat", { timeout: 15_000 });
    await app.host.send("links.open", { url: "mewla://sessions/rw-9" });
    await app.waitFor("id:session-elsewhere", { timeout: 10_000 });
    await app.wait(300);
    const texts = app.texts();
    expect(texts.some((t) => t.includes("Mewla on Lab"))).toBe(true);
    expect(texts.some((t) => /\bPair\b/.test(t))).toBe(false);
    expect(app.shows("id:session-elsewhere-open")).toBe(false);
  }, 30_000);
});
