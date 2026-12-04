// A Session that compacted (client/scripts/shots/compact-status.js, with --entry): the provider's summary opens the
// compacted conversation as a user_message with origin "provider" (a real Claude Code /compact, daemon
// work/testdata/claude_compact.jsonl); Chat shows one status row where it stands. Sample wording; never bundled.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const SUMMARY = `This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.

Summary:
${"1. Primary Request and Intent:\n   The user asked for a 150-word note about tides and wanted nothing around it.\n\n2. Key Technical Concepts:\n   - Moon and Sun pull, two tidal bulges, spring and neap tides.\n\n".repeat(30)}`;
const base = scenario();
const MIN = 60_000;
const at = (minutesAgo: number) => new Date(Date.now() - minutesAgo * MIN).toISOString();
let seq = 0;
const ev = (e: Record<string, unknown>, minutesAgo: number) => ({ id: `m${++seq}`, seq, timestamp: at(minutesAgo), source: "claude_transcript", ...e });

const thread = [
  ev({ kind: "user_message", role: "user", body: "Write a 150-word note about tides." }, 9),
  ev({ kind: "assistant_message", role: "assistant", body: "Tides are the regular rise and fall of sea level, caused mainly by the Moon's gravity with help from the Sun." }, 8),
  ev({ kind: "user_message", role: "user", origin: "provider", body: SUMMARY }, 5),
  ev({ kind: "user_message", role: "user", body: "Now add a line about spring tides." }, 3),
  ev({ kind: "assistant_message", role: "assistant", body: "When the Sun, Moon and Earth line up, their pulls combine and the range is greatest: spring tides." }, 2),
];

const SESSION_ID = "tides";
const template = (base.worker_sessions ?? []).find((w) => w.id === "a11y")!;
const daemon = new FakeDaemon({
  ...base,
  worker_sessions: [
    { ...template, id: SESSION_ID, name: "Tides note", project: "notes", cwd: "/home/me/work/notes", activity: "", summary: "" },
    ...(base.worker_sessions ?? []),
  ],
  conversations: { ...base.conversations, [SESSION_ID]: thread },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
