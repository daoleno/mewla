// The Work journey in client/scripts/shots/work-index.js. Only used by nsh test.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const base = scenario();
const at = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
const progress = [
  ["Import notes", "Validating"], ["Photo backup", "Copying"], ["Accessibility", "Testing"],
  ["Update help", "Editing"], ["Weekly report", "Checking"], ["Fix page layout", "Reviewing"],
].map(([title, state], i) => ({ id: `p${i}`, title, state, running_session: `s${i}`, sessions: [`s${i}`], project: ["Library", "Studio", "Docs"][i % 3], created_at: at(20 + i * 7),
  ...(i ? {} : { ring: { stage: "moving", percent: 35 } }) }));
const waiting = ["File archive", "Device test", "Color proof", "Copy review"].map((title, i) => ({
  id: `w${i}`, title, condition: ["Storage", "Device", "Printer", "Editor"][i], project: i ? "Studio" : "Library", until: i < 2 ? at(-45 - i * 30) : undefined,
}));
const stuck = [{ id: "b", title: "Search index", condition: "Worker failed", project: "Library", at: at(15) }];
const done = ["Restore links", "Export notes", "Add captions", "Clean up scans", "Check contrast"].map((title, i) => ({
  id: `d${i}`, title, project: i < 2 ? "Library" : "Studio", at: at(45 + i * 5),
}));
const workers = progress.map((row) => ({ id: row.running_session, name: row.title, delegated: true, status: "running", provider: "codex", command: "codex", cwd: "/project", updated_at: at(1), running_since: at(10) }));
const current_work = [...progress, ...waiting, ...stuck].map((row) => ({
  work_id: row.id, title: row.title, revision: 1, shown: { project: row.project, title: row.title, kind: ["build", "ops", "review", "research", "release", "design"][progress.findIndex((r) => r.id === row.id)] }, updated_at: at(1), unread_result: false,
  ...("running_session" in row ? { status: "running", worker_sessions: [{ session_id: row.running_session, name: row.title, provider: "codex", state: "running", live: true, joined_at: at(10), updated_at: at(1) }] } : { status: "waiting" }),
  ...(row.id === "p0" ? {
    objective: "Import the archive and verify every note.",
    progress: { stage: "moving", percent: 35, outcomes: ["Read archive", "Validate links", "Save notes"].map((text, i) => ({ id: String(i), text, weight: 1, state: ["done", "doing", "todo"][i], proof: i === 0 ? ["report"] : [] })) },
    deliverables: [{ key: "report", kind: "document", name: "Import.md", path: "/project/Import.md", at: at(9) }],
    thread: [{ id: "r", kind: "worker", state: "done", session_id: "s0", text: "Read the archive.", at: at(9) }],
  } : {}),
}));
const daemon = new FakeDaemon({
  ...base, worker_sessions: workers, calendar_items: [], conversations: {},
  closed_work: done.map((row) => ({ work_id: row.id, title: row.title, status: "done", updated_at: row.at })),
  brain: { ...base.brain as object, asks: [], current_work, open_work: [], work_list: { needs: [], fresh: [], progress, stuck, waiting, done } },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
