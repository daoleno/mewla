import { describe, expect, open, test } from "nsh/test";
import { framesOf, paired, phoneHost, pressUntil } from "../testing/fixtures";

/**
 * Adam (12-04): he typed a long background into a delegated Worker's Session; its Work closed, the Session was
 * torn down, and the page turned into an empty terminal with his text gone. The computer is told the Session's
 * composer holds unsent text (it keeps the Session for it), and a Session that ends anyway keeps its chat and the
 * text on the page.
 */
const APP = "../FakeDaemonApp.tsx";
const host_worker = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: 1_762_840_800_000, process_id: 4242 };
const brain = { chat_thread_id: "t-now", host_worker };
const worker = { id: "w1", name: "deploy", status: "done", delegated: true, cwd: "/home/me/mewla", command: "claude", provider: "claude", started_at: 1_762_840_800_000, process_id: 77, updated_at: Date.now() };
const transcript = [
  { id: "u1", seq: 1, kind: "user_message", timestamp: "2026-12-04T03:00:00.000Z", body: "Deploy the preview build" },
  { id: "a1", seq: 2, kind: "assistant_message", timestamp: "2026-12-04T03:00:05.000Z", body: "Deployed the preview build." },
];
const background = "Background: staging needs the new build too, and keep the old preview up until Friday.";

async function workerSession(from: "link" | "allSessions" = "link") {
  const app = await open(APP, { platform: "android", storage: paired, host: phoneHost({ brain, worker_sessions: [worker], conversations: { w1: transcript } }) });
  await app.waitFor("id:composer", { timeout: 10_000 });
  if (from === "allSessions") {
    // A tap there opens it with what the row knew (its hint), as most are opened.
    await app.host.send("links.open", { url: "mewla://sessions" });
    await pressUntil(app, "id:tray-all-sessions", "id:session-row");
    await pressUntil(app, "id:session-row", "id:session-chat");
  } else await app.host.send("links.open", { url: "mewla://sessions/w1" });
  await app.waitFor("text:Deployed the preview build.", { timeout: 10_000 });
  return app;
}

const drafts = (app: Awaited<ReturnType<typeof workerSession>>) => framesOf(app.host.posts(), "session_draft").filter((f) => f.worker_id === "w1");

describe("a person typing in a Worker's Session is never closed on (Adam 12-04)", () => {
  test("the computer is told the composer holds unsent text, and again when it is empty", async () => {
    const app = await workerSession();
    await app.type("id:composer", background);
    await app.waitUntil(() => drafts(app).at(-1)?.has_draft === true, { timeout: 3_000 });
    // Sent: the composer is empty, and the computer is told so.
    await app.press("id:send");
    await app.waitUntil(() => drafts(app).at(-1)?.has_draft === false, { timeout: 3_000 });
    expect(framesOf(app.host.posts(), "send_input").some((f) => f.worker_id === "w1" && f.text === background)).toBe(true);
  }, 25_000);

  for (const from of ["link", "allSessions"] as const) test(`its Session (opened by ${from === "link" ? "its link" : "a tap in All Sessions"}) ends under the text: its name, its chat and the text stay`, async () => {
    const app = await workerSession(from);
    await app.type("id:composer", background);
    await app.waitUntil(() => app.value("id:composer") === background);
    await app.host.send("app.daemonPush", { type: "worker_session_archived", worker_session: { id: "w1" } });
    await app.wait(800);
    // Still its own page: its name, its chat, what was typed (never an empty terminal named "Session").
    expect(app.texts()).toContain("deploy");
    expect(app.texts()).toContain("Deployed the preview build.");
    expect(app.value("id:composer")).toBe(background);
    expect(app.shows("id:terminal-group")).toBe(false);
  }, 25_000);
});
