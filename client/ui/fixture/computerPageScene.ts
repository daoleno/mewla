/**
 * The computers a computer's page has to read right for, one of each: the one in use (workbench, Linux, many Workers
 * running), one reached through it (Lab-Mini), one paired as well (studio), one offline (laptop), and two that took
 * back their yes, one paired (atlas-nas) and one not (build-box). Invented content only. For the page's tests,
 * scripts/shots/computer-about.js (with --entry) and `nsh dev` of fixture/ComputerPageApp.tsx; the app never imports it.
 */
import type { FakeDaemonState } from "../testing/fakeDaemon";

const GB = 1024 ** 3;
const MIN = 60_000;
const id = (c: string) => c.repeat(64);

export const PAGE_COMPUTERS = { current: id("a"), through: id("1"), paired: id("c"), offline: id("d"), refused: id("e"), refusedThrough: id("2") } as const;

const server = (sid: string, name: string, daemonId: string, port: number) => ({ id: sid, name, url: `ws://127.0.0.1:${port}/ws`, daemonId, daemonPublicKey: daemonId });

export const pageStorage: Record<string, string> = {
  "mewla:v3:servers": JSON.stringify([
    server("s1", "workbench", PAGE_COMPUTERS.current, 1),
    server("s2", "studio", PAGE_COMPUTERS.paired, 2),
    server("s3", "laptop", PAGE_COMPUTERS.offline, 3),
    server("s4", "atlas-nas", PAGE_COMPUTERS.refused, 4),
  ]),
  "mewla:v1:current_server_id": "s1",
  "mewla:onboarded": "true",
};

/** What runs on the computer in use: the Work's title and what its agent says it is doing. */
const RUNNING: [string, string][] = [
  ["Rate limiter keeps the window", "cd $WORKTREE/atlas-api && go test ./ratelimit -count=50"],
  ["Pricing page rework", "cd $WORKTREE/landing-site && bun run build"],
  ["结账测试偶发失败", "cd /srv/shop-web && bunx playwright test checkout"],
  ["Docs refresh", "Rewriting the quickstart for the new API"],
  ["移动端内测打包", "cd /srv/mobile && ./gradlew assembleDebug"],
  ["Nightly gate is red", "Reading the failing run"],
  ["Search index rebuild", "Rebuilding the index from the sample set"],
  ["发布前的截图核对", "Comparing the store pictures"],
];

export function pageDaemon(now = Date.now()): Partial<FakeDaemonState> {
  const ago = (minutes: number) => new Date(now - minutes * MIN).toISOString();
  const load = (cpu: number, used: number, memory: number, free: number, disk: number, cores: number) => ({
    sampled_at: ago(0), state: "ok", cpu_percent: cpu, load1: (cpu / 100) * cores, cores,
    memory_total: memory * GB, memory_used: used * GB, disk_total: disk * GB, disk_free: free * GB,
  });
  const session = (sid: string, name: string, status: string, minutes: number, over: Record<string, unknown> = {}) => ({
    id: sid, name, status, project: "atlas", cwd: "/srv/atlas", command: "claude", provider: "claude", delegated: true,
    summary: "", last_output_lines: [], started_at: ago(minutes + 30), updated_at: ago(minutes), ...over,
  });
  const onLab = { computer: "Lab-Mini", computer_id: PAGE_COMPUTERS.through };
  const onStudio = { computer: "studio", computer_id: PAGE_COMPUTERS.paired };
  const sessions = [
    ...RUNNING.map(([, doing], i) => session(`mh-run-${i}`, `worker-${i}`, "running", i + 1, { summary: doing, activity_summary: doing, running_since: ago(12 + i) })),
    session("mh-done-1", "gate-notes", "done", 40, { summary: "Gate ran: all suites green" }),
    session("mh-fail-1", "disk-check", "failed", 90, { summary: "Stopped: the disk was full" }),
    session("rw-lab-1", "atlas-release (rw-lab-1)", "running", 3, { ...onLab, summary: "Writing the replay test", running_since: ago(9) }),
    session("rw-lab-2", "audio-proof (rw-lab-2)", "done", 55, { ...onLab, summary: "Proof recorded on the Mini" }),
    session("rw-lab-3", "scratch shell (rw-lab-3)", "failed", 70, { ...onLab, summary: "Stopped: no such folder" }),
    session("rw-studio-1", "icon-set (rw-studio-1)", "running", 6, { ...onStudio, summary: "Exporting the icon sizes", running_since: ago(20) }),
    session("rw-studio-2", "font-audit (rw-studio-2)", "done", 120, { ...onStudio, summary: "Two faces unused" }),
  ];
  const current = RUNNING.map(([title], i) => ({
    work_id: `w-run-${i}`, revision: 1, title, status: "running", progress_mode: "owned", unread_result: false,
    attempt_session_id: `mh-run-${i}`, attempt_delegated: true, created_at: ago(90), updated_at: ago(i + 1),
  }));
  const peer = (daemon_id: string, name: string, os: string, over: Record<string, unknown>) => ({ daemon_id, name, os, online: true, direction: "outbound", allowed: true, version: "0.5.19", ...over });
  return {
    computers: {
      open_requests: 0, remote_terminal: true, system: { os: "linux", distro: "manjaro" },
      computers: [
        peer(PAGE_COMPUTERS.through, "Lab-Mini", "darwin", { allowed_there: true, load: load(3, 18.5, 64, 236, 926, 14) }),
        peer(PAGE_COMPUTERS.paired, "studio", "darwin", { allowed_there: true, load: load(41, 21, 32, 120, 460, 10) }),
        peer(PAGE_COMPUTERS.offline, "laptop", "darwin", { online: false, last_seen: ago(180), allowed_there: true }),
        peer(PAGE_COMPUTERS.refused, "atlas-nas", "linux", { allowed_there: false, load: load(8, 6, 16, 2100, 3700, 4) }),
        peer(PAGE_COMPUTERS.refusedThrough, "build-box", "linux", { allowed_there: false, load: load(12, 9, 32, 300, 930, 8) }),
      ],
    },
    worker_sessions: sessions,
    brain: { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: now - 600 * MIN, process_id: 4242 }, current_work: current },
  };
}

/** Each paired computer's agents (GET /agent-updates), by the port of its address: studio's Codex could not be updated. */
export function pageAgents(port: string): Record<string, unknown>[] {
  if (port === "2") return [
    { id: "claude", version: "2.1.352" },
    { id: "codex", version: "0.177.4", latest: "0.180.0", reason: "failed", cause: "No network" },
  ];
  if (port === "3") return [];
  return [{ id: "claude", version: "2.1.352" }, { id: "codex", version: "0.180.0" }, { id: "agy", version: "1.9.4" }];
}
