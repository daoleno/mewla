// A Work's Process in its three shapes (12-17), for client/scripts/shots/process.js (--entry): a Work judged before
// steps with its Worker running (lines counted from the thread, the judge's newest line the running row's text), a Work
// with judged rounds (a note, a pull request) and its Worker running, and a finished Work with no Worker running.
// Never bundled: App.tsx does not import this.
import "./seed";
import { host } from "nsh";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const MIN = 60_000;
const ago = (minutes: number) => new Date(Date.now() - minutes * MIN).toISOString();
const base = scenario();
const session = (id: string, name: string, status: string, started: number) => ({
  id, name, status, project: "atlas-api", cwd: "/home/me/work/atlas-api", command: "claude", provider: "claude", delegated: true,
  summary: name, last_output_lines: [], started_at: ago(started), updated_at: ago(1),
});
const joined = (id: string, name: string, state: string, since: number) => ({ session_id: id, name, provider: "claude", state, summary: name, live: state === "running", joined_at: ago(since), updated_at: ago(1) });
const pr = (number: number, minutes: number) => ({ key: `pr:me/atlas-api#${number}`, kind: "pull_request", url: `https://github.com/me/atlas-api/pull/${number}`, name: `#${number}`, repo: "me/atlas-api", number, state: "merged", at: ago(minutes) });
const now = "Web done; the phone header is written, running checks and tests.";

const lines = {
  work_id: "w-lines", revision: 3, title: "Header on every idiom", status: "running", progress_mode: "owned", unread_result: false, attempt_session_id: "mh-header", attempt_delegated: true,
  created_at: ago(13), updated_at: ago(1), worker_sessions: [{ ...joined("mh-header", "Header on every idiom", "running", 12), summary: "Running checks and tests" }],
  shown: { title: "Header on every idiom", line: now, status: "active" },
  thread: [
    { id: "d1", kind: "dispatch", at: ago(12), session_id: "mh-header", name: "Header on every idiom", text: "# Header" },
    { id: "u1", kind: "updates", at: ago(1), lines: [{ at: ago(6), text: "Web done; the phone header is next." }, { at: ago(1), text: now }] },
  ],
  deliverables: [],
};
const steps = {
  work_id: "w-steps", revision: 6, title: "Refill on mainnet fork", status: "running", progress_mode: "owned", unread_result: false, attempt_session_id: "mh-refill", attempt_delegated: true,
  created_at: ago(200), updated_at: ago(1), worker_sessions: [joined("mh-refill", "Refill on mainnet fork", "running", 190)],
  shown: { title: "Refill on mainnet fork", line: "Running the fork suite against the new refill path", status: "active", steps: [
    { at: ago(150), kind: "sent_back", text: "Route 4 payment setup failed", note: "Prove it again on a clean fork", session_id: "mh-refill" },
    { at: ago(90), kind: "delivered", text: "Four pull requests merged, the fork suite passes", session_id: "mh-refill" },
    { at: ago(40), kind: "asked", text: "Mainnet fork suite passes", note: "Which key for Sepolia?", session_id: "mh-refill" },
  ] },
  thread: [{ id: "e1", kind: "worker", at: ago(91), session_id: "mh-refill", name: "Refill on mainnet fork", state: "done", text: "Fork suite green on main." }],
  deliverables: [pr(212, 100), pr(214, 95)],
};
const ended = {
  work_id: "w-ended", revision: 5, title: "Rotate staging keys", status: "done", progress_mode: "owned", unread_result: false,
  created_at: ago(300), updated_at: ago(200), worker_sessions: [{ ...joined("mh-keys", "Rotate staging keys", "done", 290), ended_at: ago(210) }],
  shown: { title: "Rotate staging keys", status: "done", line: "Keys rotated" },
  thread: [
    { id: "p1", kind: "person", at: ago(300), text: "Rotate the staging keys before the demo." },
    { id: "d1", kind: "dispatch", at: ago(299), session_id: "mh-keys", name: "Rotate staging keys", text: "# Keys" },
    { id: "e1", kind: "worker", at: ago(210), session_id: "mh-keys", name: "Rotate staging keys", state: "done", text: "Rotated; the old keys are revoked.", files: ["pr:me/atlas-api#220"] },
    { id: "s1", kind: "system", at: ago(200), state: "done" },
  ],
  deliverables: [pr(220, 210)],
};
const brain = { ...(base.brain as Record<string, unknown>), current_work: [lines, steps], open_work: [] };
const daemon = new FakeDaemon({
  ...base,
  brain,
  closed_work: [ended],
  worker_sessions: [...(base.worker_sessions ?? []), session("mh-header", "Header on every idiom", "running", 12), session("mh-refill", "Refill on mainnet fork", "running", 190), { ...session("mh-keys", "Rotate staging keys", "done", 299), updated_at: ago(210) }],
} as ConstructorParameters<typeof FakeDaemon>[0]);
installPlatform({ ...platform(), openSocket: () => daemon.open() });
host.on<Record<string, unknown>>("app.daemonPush", (frame) => daemon.push(frame as { type: string }));
