// A Worker signs in to a site with an address of its own (client/scripts/shots/landing-mail-session.js, with --entry):
// the Agent Mail band on the landing page. The Session is sample content (invented task and wording); its two commands
// are `mewla mail new` and `mewla mail wait` with the answers they print, in the shape of a Claude Session's calls today.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const ADDRESS = "onlora-uts8k6@mewlamail.com";
const base = scenario();
const MIN = 60_000;
const at = (minutesAgo: number) => new Date(Date.now() - minutesAgo * MIN).toISOString();
let seq = 0;
const ev = (e: Record<string, unknown>, minutesAgo: number) => ({ id: `m${++seq}`, seq, timestamp: at(minutesAgo), source: "claude_transcript", ...e });
// A call as the daemon's events carry it today: the Ledger's `tool` (what it did, the agent's own words for why, its time)
// beside the command and what it printed.
const command = (cmd: string, intent: string, durationMs: number, output: unknown, minutesAgo: number) =>
  ev({ kind: "command", tool_name: "command", status: "done", call_id: `toolu_${seq + 1}`, command: cmd, output: JSON.stringify(output, null, 2), body: "Exit code 0", exit_code: 0,
    tool: { kind: "command", target: cmd, intent, status: "done", duration_ms: durationMs } }, minutesAgo);

const thread = [
  ev({ kind: "user_message", role: "user", origin: "delegated", body: "Open the launch posters in Onlora. It needs a sign-in first, and you have your own address for that." }, 6),
  ev({ kind: "assistant_message", role: "assistant", body: "Onlora signs in by email. I'll take an address of my own for it, so nothing waits on you." }, 5),
  command('mewla mail new --for "Onlora sign-up"', "Take an address for Onlora", 1_200, { address: ADDRESS, purpose: "Onlora sign-up", messages: 0, unread: 0 }, 5),
  command(`mewla mail wait ${ADDRESS} --from onlora --timeout 3m`, "Wait for Onlora's mail", 14_000, { address: ADDRESS, from: "noreply@updates.onlora.ai", subject: "Sign in to Onlora · 登录 Onlora" }, 4),
  ev({ kind: "assistant_message", role: "assistant", body: `I'm in. Onlora's sign-in link came to:\n\n\`${ADDRESS}\`\n\nThe launch posters are open.` }, 2),
];

const SESSION_ID = "onlora";
const template = (base.worker_sessions ?? []).find((w) => w.id === "a11y")!;
const daemon = new FakeDaemon({
  ...base,
  worker_sessions: [
    { ...template, id: SESSION_ID, name: "Onlora sign-in", project: "launch-posters", cwd: "/home/me/work/launch-posters", activity: "Opening the posters", summary: "" },
    ...(base.worker_sessions ?? []),
  ],
  conversations: { ...base.conversations, [SESSION_ID]: thread },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
