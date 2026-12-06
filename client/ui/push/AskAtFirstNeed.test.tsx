import { describe, expect, open, test } from "nsh/test";
import { paired, phoneHost } from "../testing/fixtures";

// Craft plan 12-06 V19 (Brain 12-06): the system's notification question came over the first run's "Brain is home",
// before the person was even in Brain. Now a connection only looks; the question comes the first time something needs
// the person while the app is in front, and only then does this phone register for pushes.
const host_worker = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: "2026-12-06T07:00:00.000Z" };
const brain = { chat_thread_id: "t-now", host_worker };
const approval = { id: "a1", tool: "Bash", summary: "git push origin main", options: [{ id: "allow", label: "Allow", scope: "once" }, { id: "deny", label: "Deny", scope: "deny" }] };
const docs = (blocked: boolean) => ({ id: "docs", name: "docs", status: blocked ? "blocked" : "running", cwd: "/home/me/mewla", command: "claude", provider: "claude",
  updated_at: Date.now(), delegated: true, ...(blocked ? { approvals: [approval] } : {}) });

function start(blocked: boolean) {
  const seen = { asks: 0, granted: false };
  const opened = open("../FakeDaemonApp.tsx", {
    platform: "android", storage: paired,
    host: phoneHost({ brain, worker_sessions: [docs(blocked)] }, {
      "push.permission": () => ({ granted: seen.granted }),
      "push.requestPermission": () => {
        seen.asks++;
        seen.granted = true;
        return true;
      },
    }),
  });
  return { seen, opened };
}

describe("notifications are asked for at the first need (craft V19)", () => {
  test("connected with nothing that needs the person, the app does not ask", async () => {
    const { seen, opened } = start(false);
    const app = await opened;
    await app.waitFor("id:composer", { timeout: 10_000 });
    await app.wait(2_000);
    expect(seen.asks).toBe(0);
  }, 30_000);

  test("a request that needs the person, with the app in front, asks once", async () => {
    const { seen, opened } = start(true);
    const app = await opened;
    await app.waitFor("id:request-card", { timeout: 15_000 });
    await app.waitUntil(() => seen.asks === 1, { timeout: 10_000 });
    await app.setLifecycle("background");
    await app.setLifecycle("active");
    await app.wait(1_000);
    expect(seen.asks).toBe(1);
  }, 30_000);
});
