// Brain's Workers on other computers, for client/scripts/shots/computers-workers.js (with --entry): one running on the
// Mac, one whose computer has not been heard from since 14:02 (it keeps running there), one on a computer this phone is
// not paired with. Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import { host } from "nsh";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const MIN = 60_000;
const ago = (minutes: number) => new Date(Date.now() - minutes * MIN).toISOString();
const quiet = new Date(); quiet.setHours(14, 2, 0, 0);
const base = scenario();
const remote = [
  { id: "rw-4c1d9a0e7b2f63a815", work: "w-mac-1", title: "Sidecar meeting run", agent: "claude", status: "running", computer: "Mac", computerId: "mac-daemon", summary: "Recording the 14:30 sync", quietSince: undefined },
  { id: "rw-8e2b7d41c09a5f3e6d", work: "w-mac-2", title: "Release proof on the Mac", agent: "codex", status: "running", computer: "Mac", computerId: "mac-daemon", summary: "Installing 0.4.42 beside the person's copy", quietSince: quiet.toISOString() },
  { id: "rw-17c3e9d0b4a2f86e55", work: "w-studio", title: "Render the demo video", agent: "claude", status: "done", computer: "studio", computerId: "studio-daemon", summary: "demo.mp4 written", quietSince: undefined },
] as const;
const sessions = remote.map((s) => ({
  id: s.id, name: s.title, status: s.status, project: "mewla", cwd: "/Users/me/work/mewla", command: s.agent, provider: s.agent,
  delegated: true, summary: s.summary, last_output_lines: [], started_at: ago(40), updated_at: ago(1),
  computer: s.computer, computer_id: s.computerId, ...(s.quietSince ? { computer_quiet_since: s.quietSince } : {}),
  ...(s.status === "running" ? { running_since: ago(6) } : {}),
}));
const works = remote.map((s, i) => ({
  work_id: s.work, revision: 3, title: s.title, status: s.status === "done" ? "waiting" : "running", progress_mode: "owned", unread_result: false, attempt_session_id: s.id, attempt_delegated: true,
  summary: "", created_at: ago(40 - i), updated_at: ago(1),
  worker_sessions: [{ session_id: s.id, name: s.title, provider: s.agent, state: s.status, summary: s.summary, live: s.status !== "done", joined_at: ago(39 - i), updated_at: ago(1) }],
}));
let seq = 900;
const ev = (e: Record<string, unknown>, minutes: number) => ({ id: `c${++seq}`, seq, timestamp: ago(minutes), ...e });
const thread = [
  ev({ kind: "user_message", role: "user", body: "Run the Sidecar meeting test and the release proof on the Mac, and render the demo on the studio." }, 42),
  ev({ kind: "assistant_message", role: "assistant", body: "Three Workers: two on the Mac, one on the studio." }, 41),
  ...remote.map((s, i) => ev({ kind: "status", source: "work_result", status: s.status === "done" ? "session.done" : "session.running", title: s.title, body: "", work_id: s.work, work_session_id: s.id, session_name: s.title,
    unread: false, work_review_state: "resolved", work_session_state: "finalized", work_result_current: false }, 40 - i)),
];
const daemon = new FakeDaemon({
  ...base,
  brain: { ...base.brain, current_work: works },
  worker_sessions: sessions,
  conversations: { ...base.conversations, "brain-host": thread } as typeof base.conversations,
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
host.on<Record<string, unknown>>("app.daemonPush", (frame) => daemon.push(frame as { type: string }));
