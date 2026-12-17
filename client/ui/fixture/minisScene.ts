/**
 * Two Mac minis the computer in use reaches (both call themselves "Lab-Mini": one name, two computers), Brain's
 * Workers on the first (one asking, one running; one Done; a Work back from two Workers, the first failed, ready to
 * accept with no outcomes judged yet; one with no Work), the Works' own pages (task, thread, reports, a report file
 * with a passage found nowhere else: GATE_PASSAGE), and This Mac's phones and browsers with two of one name. Invented content only (counts and shapes, no real titles, times or outcomes). For the computer page's flow
 * test, its screenshots (scripts/shots/computers-minis.js) and `nsh dev` of fixture/ComputersMinisApp.tsx; the app
 * never imports it.
 */
import type { FakeDaemonState } from "../testing/fakeDaemon";

export const MINI_A = "1".repeat(64);
export const MINI_B = "2".repeat(64);
/** A line only GATE.md has: a test that reads it read the file itself, not the page's summary of it. */
export const GATE_PASSAGE = "Tidewater check 41: the three red suites share one cause, a fixture clock set to a leap second.";
export const GATE_TITLE = "Atlas gate on the Mini: setup, typecheck, unit and mobile suites, with the cause of each red one";
const GATE_PATH = "/home/me/worklog/atlas-gate/GATE.md";
const GB = 1024 ** 3;
const MIN = 60_000;

export function minisDaemon(now = Date.now()): Partial<FakeDaemonState> {
  const ago = (minutes: number) => new Date(now - minutes * MIN).toISOString();
  const session = (id: string, name: string, status: string, minutes: number, over: Record<string, unknown> = {}) => ({
    id, name, status, project: "atlas", cwd: "/Users/agent/work/atlas", command: "claude", provider: "claude", delegated: true,
    summary: "", last_output_lines: [], started_at: ago(minutes + 30), updated_at: ago(minutes), computer: "Lab-Mini", computer_id: MINI_A, ...over,
  });
  const ws = (id: string, state: string, summary: string, minutes: number) => ({ session_id: id, name: id, provider: "claude", state, summary, live: state === "running", joined_at: ago(minutes + 30), updated_at: ago(minutes), ...(state !== "running" ? { ended_at: ago(minutes) } : {}) });
  const item = (id: string, kind: string, minutes: number, over: Record<string, unknown> = {}) => ({ id, kind, at: ago(minutes), ...over });
  const current = [
    { work_id: "w-release", revision: 3, title: "Atlas · 发布切换时保住运行中的任务", status: "running", progress_mode: "owned", unread_result: false, attempt_session_id: "rw-a1", attempt_delegated: true,
      created_at: ago(70), updated_at: ago(2), worker_sessions: [ws("rw-a1", "running", "Writing the replay test", 2)] },
    { work_id: "w-audio", revision: 2, title: "Audio proof on the Mini", status: "running", progress_mode: "owned", unread_result: false, attempt_session_id: "rw-a2", attempt_delegated: true,
      created_at: ago(40), updated_at: ago(5), worker_sessions: [ws("rw-a2", "blocked", "Asks to allow the microphone", 5)] },
    // Back from its second Worker (the first failed), ready to accept; the judge has set no outcomes for it yet.
    { work_id: "w-gate", revision: 4, title: GATE_TITLE, status: "waiting", attention_state: "queued", progress_mode: "ready", unread_result: true,
      objective: "Run the full gate on Lab-Mini and say what is red, with the cause of each.", attempt_session_id: "rw-a4", attempt_delegated: true,
      created_at: ago(200), updated_at: ago(20), worker_sessions: [ws("rw-a6", "failed", "Stopped: the disk was full", 150), ws("rw-a4", "done", "Gate ran: 3 unit suites red", 25)],
      thread: [
        item("g1", "dispatch", 200, { text: "Run the full gate on Lab-Mini and say what is red, with the cause of each.", session_id: "rw-a6", name: "atlas-gate" }),
        item("g2", "worker", 150, { state: "failed", session_id: "rw-a6", name: "atlas-gate", text: "Stopped before the unit suites: the Mini's disk was full. Nothing ran past setup." }),
        item("g3", "dispatch", 140, { session_id: "rw-a4", name: "atlas-gate-2" }),
        item("g4", "worker", 25, { state: "done", session_id: "rw-a4", name: "atlas-gate-2", text: "Gate ran: setup, typecheck and mobile green; 3 unit suites red. The cause of each is in GATE.md.", files: ["g-report"] }),
      ],
      deliverables: [{ key: "g-report", kind: "document", name: "GATE.md", path: GATE_PATH, at: ago(25) }] },
  ];
  const closed = [
    { work_id: "w-context", revision: 6, title: "Harbor · 代理按需读取上下文", status: "done", objective: "Let the agent read context on demand instead of loading it all at start, with a proof on the Mini.",
      created_at: ago(300), updated_at: ago(45), worker_sessions: [ws("rw-a3", "done", "Pushed the change; proof tests pass 12/12 on the new head", 50)],
      thread: [
        item("t1", "dispatch", 300, { text: "Let the agent read context on demand. Prove it on Lab-Mini.", session_id: "rw-a3", name: "harbor-context" }),
        item("t2", "worker", 50, { state: "done", session_id: "rw-a3", name: "harbor-context", text: "Pushed the change. Proof tests fail 9/10 on the old head and pass 12/12 on the new one. RESULT.md has the run.", files: ["d1"] }),
        item("t3", "brain", 46, { text: "Checked the proof and the diff: done. The report is RESULT.md." }),
        item("t4", "system", 45, { state: "done", text: "Done" }),
      ],
      progress: { stage: "moving", percent: 100, outcomes: [
        { id: "o1", text: "Context loads on demand", weight: 2, state: "done", proof: ["d1"] },
        { id: "o2", text: "Proof passes on the Mini", weight: 1, state: "done", proof: ["d1"] },
      ] },
      deliverables: [{ key: "d1", kind: "document", name: "RESULT.md", path: "/Users/agent/work/atlas/RESULT.md", at: ago(50) }] },
  ];
  return {
    computers: {
      open_requests: 0, remote_terminal: true, system: { os: "darwin" },
      computers: [
        { daemon_id: MINI_A, name: "Lab-Mini", online: true, open_requests: 1, version: "0.4.76", os: "darwin",
          load: { sampled_at: ago(0), state: "ok", cpu_percent: 3, load1: 1.2, cores: 18, memory_total: 64 * GB, memory_used: 18.5 * GB, disk_total: 926 * GB, disk_free: 236 * GB } },
        { daemon_id: MINI_B, name: "Lab-Mini", online: false, last_seen: ago(180), version: "0.4.70" },
      ],
    },
    worker_sessions: [
      session("rw-a1", "atlas-release", "running", 2, { summary: "Writing the replay test", running_since: ago(12) }),
      session("rw-a2", "audio-proof (rw-a2)", "running", 5, { summary: "Asks to allow the microphone",
        approvals: [{ id: "ap-mic", kind: "permission", tool: "Bash", summary: "swift run mic-probe", options: [{ id: "allow", label: "Allow" }, { id: "deny", label: "Deny" }] }] }),
      session("rw-a3", "harbor-context (rw-a3)", "done", 50, { summary: "Pushed the change; proof tests fail 9/10 on the old head" }),
      session("rw-a4", "atlas-gate-2 (rw-a4)", "done", 25, { summary: "Gate ran: 3 unit suites red" }),
      session("rw-a6", "atlas-gate (rw-a6)", "failed", 150, { summary: "Stopped: the disk was full" }),
      session("rw-a5", "scratch shell (rw-a5)", "done", 90),
    ],
    closed_work: closed,
    brain: { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: now - 600 * MIN, process_id: 4242 }, current_work: current },
    // GATE.md, read through Brain's host Session as any of Brain's files.
    replies: {
      session_file_metadata: { type: "session_file_metadata", metadata: { name: "GATE.md", path: GATE_PATH, relative_path: "worklog/atlas-gate/GATE.md", kind: "markdown", content_type: "text/markdown", size: 2048, modified_at: ago(25), generation: "g1", too_large: false, preview_limit_bytes: 50 * 1024 * 1024 } },
      session_file_text: { type: "session_file_text", text: { content: `# Atlas gate on Lab-Mini\n\nSetup, typecheck and mobile: green.\n\nUnit: 3 suites red.\n\n${GATE_PASSAGE}\n`, bytes_read: 2048, truncated: false, generation: "g1" } },
    },
  };
}

/**
 * This Mac's phones and browsers (GET /devices): two of one name, an old browser with no platform, an old copy of this
 * app, a test phone a Session paired and one a Session removed.
 */
export function minisDevices(now = Date.now()) {
  const ago = (days: number, hours = 0) => new Date(now - days * 86_400_000 - hours * 3_600_000).toISOString();
  return {
    devices: [
      { id: "phone-new", name: "测试手机", added_at: ago(6), last_seen_at: ago(0), app_platform: "android", app_version: "0.4.76" },
      { id: "mac-old", name: "Mewla for Mac", added_at: ago(40), last_seen_at: ago(1, 2), app_platform: "desktop", app_version: "0.4.72" },
      { id: "phone-old", name: "测试手机", added_at: ago(60), last_seen_at: ago(6), app_platform: "android", app_version: "0.4.60" },
      { id: "web-new", name: "Mewla Web (Test)", added_at: ago(9), last_seen_at: ago(9), app_platform: "web", app_version: "0.4.70" },
      { id: "preview", name: "Preview-Phone-1114", added_at: ago(30), last_seen_at: ago(28), app_platform: "android", app_version: "0.4.40" },
      { id: "web-old", name: "Mewla Web (Test)", added_at: ago(59), last_seen_at: ago(59) },
      { id: "worker-phone", name: "Lane-Phone-Worker78", added_at: ago(42), last_seen_at: ago(42), app_platform: "android", app_version: "0.3.1" },
      { id: "proof-phone", name: "Emulator proof", added_at: ago(0, 0.2), last_seen_at: ago(0, 0.1), app_platform: "android", app_version: "0.4.86", paired_by: { session: "mh-3f9a", name: "Mac screenshots" } },
    ],
    removed: [{ id: "gone-phone", name: "Lane-Phone-Worker77", removed_at: ago(0, 0.1), removed_by: { session: "mh-3f9a", name: "Mac screenshots" } }],
  };
}

/** This Mac's own Mewla: 0.4.76 running, still reporting a failed 0.4.74 (a computer before daemon a623e2890). */
export const minisUpdate = { version: "0.4.76", supported: true, error: "Mewla 0.4.74 did not start; still on 0.4.76", failed_version: "0.4.74", failed_to_start: true };

/** Agents may use This Mac; Screen recording is off. */
export const minisAgentUse = {
  enabled: true,
  browser: { state: "connected" },
  computer: { state: "permission", summary: "", fix: "open_settings", permission: "screen_recording" },
};
