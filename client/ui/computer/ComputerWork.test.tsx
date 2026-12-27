import { describe, expect, open, test } from "nsh/test";
import dashboard from "../../core/resources/fixtures/dashboard-v2.json";
import { expoTokenService, paired, phoneHost } from "../testing/fixtures";

// A computer's page was a second Work page (owner 12-27): a long list of running Works before anything about the
// computer. It says only how many run; the Workers it listed are reached in All Sessions.
const APP = "../FakeDaemonApp.tsx";
const MINI = "1".repeat(64);
const KILN = "2".repeat(64);
const IDLE = "3".repeat(64);
const now = Date.now();
const at = new Date(now - 60_000).toISOString();
const session = (id: string, name: string, status: string, over: Record<string, unknown> = {}) => ({
  id, name, status, cwd: "/srv/samples", command: "claude", provider: "claude", delegated: true, summary: "", last_output_lines: [], started_at: at, updated_at: at, ...over,
});
const onMini = { computer: "Lab-Mini", computer_id: MINI };
const daemon = {
  brain: { chat_thread_id: "t-now", current_work: [{ work_id: "w-run", revision: 1, title: "Atlas release", status: "running", attempt_session_id: "mh-1", unread_result: false }] },
  worker_sessions: [
    session("mh-1", "atlas-release", "running"),
    session("mh-2", "docs-refresh", "running"),
    session("mh-ask", "audio-proof", "running", { approvals: [{ id: "ap", tool: "Bash", options: [{ id: "y", label: "Allow" }] }] }),
    session("mh-fail", "disk-check", "failed"),
    // The person's own Session: not Brain's Worker, not counted.
    session("mh-own", "my-shell", "running", { delegated: false }),
    session("rw-run", "harbor-build", "running", onMini),
    session("rw-said", "scratch-tidy", "done", { ...onMini, summary: "S-7Q cleared two scratch folders" }),
    session("rw-failed", "kiln-check", "failed", { ...onMini, summary: "F-3K stopped: no such folder" }),
    session("rw-away", "night-run", "running", { computer: "Kiln-Mini", computer_id: KILN }),
  ],
  computers: {
    open_requests: 0, remote_terminal: true,
    computers: [
      { daemon_id: MINI, name: "Lab-Mini", online: true },
      { daemon_id: KILN, name: "Kiln-Mini", online: false, last_seen: at },
      { daemon_id: IDLE, name: "Idle-Mini", online: true },
    ],
  },
  replies: { get_resource_telemetry: { type: "resource_telemetry", ...dashboard, sampled_at: new Date(now).toISOString() } },
};

type App = Awaited<ReturnType<typeof open>>;
async function start(): Promise<App> {
  const app = await open(APP, { platform: "android", storage: paired, network: expoTokenService, host: phoneHost(daemon) });
  await app.waitFor("id:home-cat", { timeout: 15_000 });
  return app;
}
const state = (app: App) => app.texts().find((t) => /^(ID \w+ · )?(In use|Online|Offline)\b/.test(t)) ?? "";
const WORK_WORDS = ["Needs you", "Working", "Results to review", "Failed", "Finished", "No Work from Brain on it", "In use on this app", "Atlas release", "docs-refresh", "scratch-tidy"];

describe("A computer's page is about the computer", () => {
  test("the computer in use: how many run, its load standing open, and no list of Work", async () => {
    const app = await start();
    await app.press("id:home-cat");
    // The computer's row on the cat's page counts the same way.
    await app.waitFor("text:In use · 1 needs you · 2 working", { timeout: 10_000 });
    await app.press("id:computer-s1");
    await app.waitFor("id:computer-detail-load", { timeout: 10_000 });
    expect(app.texts()).toContain("In use · Connected · 2 running");
    expect(app.texts().filter((t) => WORK_WORDS.includes(t))).toEqual([]);
    expect(app.texts()).toContain("145 GB free of 512 GB");
    // Its state line says it is in use: no row saying it again, and nothing else to do about the connection.
    expect(app.shows("id:computer-detail-use")).toBe(false);
    // The page asks for no Session's Work: nothing on it shows one.
    expect(app.host.posts().filter((p) => JSON.stringify(p).includes("brain_session_works"))).toEqual([]);
    // Resources has one home, its row on the cat's page: nothing here leads to it.
    expect(app.texts().filter((t) => t === "Resources")).toHaveLength(1);
    let pressed = true;
    await app.press("id:computer-detail-resources-row").catch(() => (pressed = false));
    expect(pressed).toBe(false);
    expect(app.shows("id:resources")).toBe(false);
  }, 40_000);

  test("another computer: the count while it is online, nothing when none runs or it is offline", async () => {
    const app = await start();
    await app.press("id:home-cat");
    const line = async (id: string) => {
      await app.waitFor(`id:peer-${id}`, { timeout: 10_000 });
      await app.press(`id:peer-${id}`);
      await app.waitFor("id:computer-detail");
      const said = state(app);
      expect(app.texts().filter((t) => WORK_WORDS.includes(t))).toEqual([]);
      await app.back();
      await app.waitFor("id:computer-page");
      return said;
    };
    expect(await line(MINI)).toBe("Online · 1 running");
    expect(await line(IDLE)).toBe("Online");
    expect(await line(KILN)).toMatch(/^Offline · last seen [^·]+$/);
  }, 40_000);

  test("what the list alone showed is in All Sessions: an ended or failed Worker of another computer, with what it said and where it ran", async () => {
    const app = await start();
    const openRow = async (title: string) => {
      if (!app.shows("id:sessions")) {
        await app.host.send("links.open", { url: "mewla://sessions" });
        await app.waitFor("text:All Sessions", { timeout: 10_000 });
        await app.press("text:All Sessions");
        await app.waitFor("id:sessions", { timeout: 10_000 });
      }
      await app.press(`text:${title}`);
    };
    for (const [title, summary] of [["scratch-tidy", "S-7Q cleared two scratch folders"], ["kiln-check", "F-3K stopped: no such folder"]] as const) {
      await openRow(title);
      await app.waitFor("id:session-elsewhere", { timeout: 10_000 });
      const texts = app.texts();
      expect(texts.some((t) => t.startsWith("It ended on Lab-Mini"))).toBe(true);
      expect(texts[texts.indexOf(summary) - 1]).toBe("Last summary");
      expect(texts).toContain("Its agent ended, so it has no terminal. Pair Lab-Mini with this app to read its conversation there, if it was kept.");
      await app.back();
    }
    // A failed Worker of this computer that no Work names: its Session.
    await openRow("disk-check");
    await app.waitFor("id:session-status", { timeout: 10_000 });
  }, 60_000);
});
