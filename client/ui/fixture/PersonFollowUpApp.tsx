// A person writing to a delegated Worker (Adam 12-04), for client/scripts/shots/person-follow-up.js (--entry): a
// Worker that reported its result, its Session open with a long background typed in the composer, the Session ending
// under it; and a closed Work whose Worker ended, opened from its Work. Never bundled: App.tsx does not import this.
import "./seed";
import { host } from "nsh";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const MIN = 60_000;
const ago = (minutes: number) => new Date(Date.now() - minutes * MIN).toISOString();
const base = scenario();
let seq = 700;
const ev = (e: Record<string, unknown>, minutes: number) => ({ id: `p${++seq}`, seq, timestamp: ago(minutes), ...e });
const worker = {
  id: "mh-deploy", name: "Deploy the preview build", status: "done", project: "atlas-api", cwd: "/home/me/work/atlas-api", command: "claude", provider: "claude",
  delegated: true, summary: "Deployed the preview build.", last_output_lines: [], started_at: ago(30), updated_at: ago(2),
};
const conversations: Record<string, unknown[]> = {
  ...base.conversations,
  "mh-deploy": [
    ev({ kind: "user_message", role: "user", origin: "delegated", body: "Execute:\n\nDeploy the preview build of atlas-api and report the URL." }, 29),
    ev({ kind: "assistant_message", role: "assistant", body: "Deployed the preview build: https://preview.atlas-api.dev (build 412, all checks green)." }, 3),
  ],
  "mh-renamer": [
    ev({ kind: "user_message", role: "user", origin: "delegated", body: "Execute:\n\nRename the billing module to invoices across atlas-api." }, 300),
    ev({ kind: "assistant_message", role: "assistant", body: "Renamed billing to invoices in 41 files; tests pass." }, 280),
    ev({ kind: "user_message", role: "user", body: "Background: the mobile client still calls /billing for two more weeks, keep a redirect until then." }, 270),
    ev({ kind: "assistant_message", role: "assistant", body: "Added a /billing → /invoices redirect, dated to expire on 12-18, with a test." }, 262),
  ],
};
const at = ago(260);
const daemon = new FakeDaemon({
  ...base,
  worker_sessions: [...(base.worker_sessions ?? []), worker],
  conversations: conversations as typeof base.conversations,
  replies: { brain_work_detail: { type: "brain_work_detail", work: {
    work_id: "w-rename", revision: 9, title: "Rename billing to invoices", status: "done", created_at: ago(301), updated_at: at,
    shown: { status: "done", line: "Renamed in 41 files, with a /billing redirect until 12-18." },
    worker_sessions: [{ session_id: "mh-renamer", name: "Rename billing to invoices", provider: "claude", state: "done", summary: "Added the /billing redirect, dated 12-18.", live: false, joined_at: ago(300), ended_at: at, updated_at: at }],
  } } },
} as ConstructorParameters<typeof FakeDaemon>[0]);
installPlatform({ ...platform(), openSocket: () => daemon.open() });
host.on<Record<string, unknown>>("app.daemonPush", (frame) => daemon.push(frame as { type: string }));
