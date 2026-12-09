// Three Works for client/scripts/shots/work-states.js (with --entry): a running one, one that needs the person, and a
// closed one with an outcome unmet. The Work page's head state line and outcomes list must carry each alone.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const base = scenario();
const now = Date.now();
const iso = (ago: number) => new Date(now - ago * 60_000).toISOString();
const outcome = (id: string, text: string, state: "done" | "doing" | "todo") => ({ id, text, weight: 1, state });
const progress = (outcomes: ReturnType<typeof outcome>[]) => ({ stage: "moving", percent: 60, outcomes });
const worker = { session_id: "mh-run", name: "release", provider: "claude", state: "running", summary: "Running checks", live: true, joined_at: iso(90), updated_at: iso(1) };
const running = { work_id: "w-run", revision: 1, title: "Ship the beta", status: "running", progress_mode: "owned", unread_result: false, created_at: iso(95), updated_at: iso(1), worker_sessions: [worker],
  progress: progress([outcome("a", "Release notes merged", "done"), outcome("b", "Android build signed", "done"), outcome("c", "iOS build uploaded", "doing"), outcome("d", "Docs site published", "todo"), outcome("e", "Announcement drafted", "todo")]) };
const needs = { work_id: "w-q", revision: 1, title: "Pick the app name", status: "needs_input", progress_mode: "waiting", unread_result: false, question: "Which name do we ship?", shown: { ask: "Which name do we ship?", ask_of: "Which name do we ship?" },
  choices: ["Mewla", "Zen"], recommended: "Mewla", attention_since: iso(20), created_at: iso(60), updated_at: iso(20),
  progress: progress([outcome("a", "Candidates shortlisted", "done"), outcome("b", "Domain and handles checked", "done"), outcome("c", "Name chosen", "todo")]) };
const closed = { work_id: "w-old", revision: 4, title: "Pay-all-chains proof", status: "done", created_at: iso(900), updated_at: iso(300), finished_at: iso(300), worker_sessions: [],
  progress: progress([outcome("a", "Every payment chain proven end to end", "done"), outcome("b", "S8 cases pass on main", "todo"), outcome("c", "Result written to RESULT.md", "done")]) };
const brain = base.brain as { current_work?: unknown[]; open_work?: unknown[] };
const daemon = new FakeDaemon({
  ...base,
  calendar_items: [],
  brain: { ...brain, current_work: [running, needs], open_work: [...(brain.open_work ?? []), closed] },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
