import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, framesOf, paired, phoneHost } from "../testing/fixtures";

// What waits at the foot of Brain's thread (requests, sealed answers, a provider outage, an update, "can't start") is
// shown whether or not the person has written, now that the fixed examples are gone: each case here has Brain's rows
// from background events only (no message from the person), the case the examples used to sit in.
const APP = "../FakeDaemonApp.tsx";
const HOST = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: "2026-11-11T07:00:00.000Z" };
const brain = { chat_thread_id: "t-now", host_worker: HOST };
const watchReply = { id: "a0", seq: 1, kind: "assistant_message", timestamp: "2026-11-11T07:00:00.000Z", body: "Your disk is nearly full, but memory and CPU are fine." };
const EXAMPLES = ["What can you do for me?", "Fix a failing test in my project", "Remind me at 6 pm to stretch"];
const session = (id: string, patch: Record<string, unknown> = {}) => ({ id, name: id, status: "blocked", cwd: "/home/me/mewla", command: "claude", provider: "claude", updated_at: Date.now(), ...patch });
const approval = (id: string, summary: string) => ({ id, tool: "Bash", summary, options: [{ id: "allow", label: "Allow", scope: "once" }, { id: "deny", label: "Deny", scope: "deny" }] });
const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
const DAEMON_UPDATE = "http://127.0.0.1:1/daemon-update";

type App = Awaited<ReturnType<typeof open>>;
const noExamples = (app: App) => {
  expect(app.shows("id:brain-starters")).toBe(false);
  for (const text of EXAMPLES) expect(app.shows(`text:${text}`)).toBe(false);
};
const options = (daemon: Record<string, unknown>, network: Record<string, unknown> = {}) => ({
  platform: "android" as const, storage: paired, network: { ...expoTokenService, ...network },
  host: phoneHost({ brain, conversations: { "brain-host": [watchReply] }, ...daemon }),
});

describe("the foot of Brain's thread, before the person has written", () => {
  test("a delegated Session's approval: the card shows, Allow answers it and it seals", async () => {
    const app = await open(APP, { ...options({ worker_sessions: [session("docs", { delegated: true, approvals: [approval("a1", "git push origin main")] })], replies: { approval_decision: { type: "approval_decided" } } }) });
    await app.waitFor("id:request-card", { timeout: 10_000 });
    await app.press("id:request-show-command");
    expect(app.texts()).toContain("git push origin main");
    expect(app.texts()).toContain("Your disk is nearly full, but memory and CPU are fine.");
    noExamples(app);
    await app.wait(500);
    await app.press("id:prompt-option-allow");
    await app.waitFor("id:request-sealed", { timeout: 10_000 });
    expect(framesOf(app.host.posts(), "approval_decision").at(-1)).toMatchObject({ worker_id: "docs", id: "a1", option_id: "allow" });
    noExamples(app);
  }, 30_000);

  test("a model provider outage: its line shows under the background rows", async () => {
    const outage = { provider: "claude", since: new Date(Date.now() - 40 * 60_000).toISOString(), kind: "rate limit", cause: "rate_limit, HTTP 429" };
    const app = await open(APP, options({ brain: { ...brain, provider_outages: [outage] } }));
    await app.waitFor("id:chat-provider-outage", { timeout: 10_000 });
    noExamples(app);
  }, 20_000);

  test("an update that waits: its row shows and its action posts", async () => {
    const app = await open(APP, options({}, {
      [`GET ${DAEMON_UPDATE}`]: json({ version: "0.4.12", supported: true, latest: "0.4.14" }),
      [`POST ${DAEMON_UPDATE}`]: json({ version: "0.4.12", supported: true, latest: "0.4.14", updating: true }),
    }));
    await app.waitFor("id:chat-update-row", { timeout: 10_000 });
    noExamples(app);
    await app.press("id:chat-update-action");
    await app.waitUntil(() => !app.shows("id:chat-update-row"));
    expect(app.requests().some((r) => r.method === "POST" && r.url === DAEMON_UPDATE)).toBe(true);
  }, 20_000);

  test("Brain's agent open but not ready: the thread stays with the notice and Open terminal, and it can be tapped", async () => {
    const problem = { code: "not_ready", executor: "claude", detail: "Brain's agent session is open but not ready; Brain continues once it is.", installed_executors: ["claude"] };
    const app = await open(APP, options({ brain: { ...brain, host_problem: problem } }));
    await app.waitFor("id:brain-cant-start", { timeout: 10_000 });
    // The thread stays in view (its chat is not opened while the host is not ready, so no rows come: client/ui/session.ts).
    expect(app.shows("id:brain-chat")).toBe(true);
    noExamples(app);
    await app.waitFor("id:brain-cant-start-terminal", { timeout: 5_000 });
    expect(app.texts()).toContain("Open terminal");
    await app.press("id:brain-cant-start-terminal");
    await app.waitUntil(() => !app.shows("id:brain-cant-start"), { timeout: 5_000 });
  }, 20_000);
});
