// Brain's chat while calls run at once, a message sent among them, and what they left (client/scripts/shots/tool-rows.js,
// with --entry), in invented words. `app.toolRows` ends the calls. Never bundled.
import "./seed";
import { host } from "nsh";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const base = scenario();
const quiet = (base.worker_sessions ?? []).map((session) => ({ ...(session as Record<string, unknown>), prompt: undefined, approvals: undefined }));
const start = Date.now() - 5 * 60_000;
const at = (second: number) => new Date(start + second * 1000).toISOString();

const SCRIPT = `S=worklog/network; cat > $S/net.sh <<'EOF'
# Loss to the router, the provider and a public address
for host in router isp example.org; do
  ping -c 20 -q "$host" | tail -2
done
EOF
for mini in mini-1 mini-2; do
  ssh "$mini" 'bash -s' < $S/net.sh > $S/$mini.txt &
done
wait
grep -H "packet loss" $S/*.txt | sort -k2 # worst last`;

const call = (id: string, second: number, intent: string, command: string, tool: Record<string, unknown> = {}, extra: Record<string, unknown> = {}) => ({
  id, seq: second, timestamp: at(second), kind: "command", source: "claude_code_transcript", call_id: id, status: String(tool.status ?? "done"), command, body: intent,
  tool: { kind: "command", target: command.split("\n")[0], intent: intent || undefined, status: "done", ...tool }, ...extra,
});
const says = (id: string, second: number, role: "user" | "assistant", body: string) => ({ id, seq: second, timestamp: at(second), kind: `${role}_message`, role, body });

const LOSS = "worklog/network/mini-1.txt:20 packets transmitted, 20 received, 0% packet loss\nworklog/network/mini-2.txt:20 packets transmitted, 14 received, 30% packet loss";
/** The calls of the second turn, at work or ended. */
const calls = (ended: boolean) => {
  const now = (durationMs: number) => (ended ? { status: "done", duration_ms: durationMs } : { status: "running" });
  return [
    call("n1", 70, "On both minis at once: loss to the router and the provider", SCRIPT, now(184_000), ended ? { output: LOSS } : {}),
    call("n2", 74, "Fetch and read the third reviewer's report", "scp mini-1:review/REPORT.md . && cat REPORT.md", now(9_000)),
    call("n3", 80, "See where the four Workers stand", "mewla worker list | head -4", now(1_300)),
    call("n4", 90, "Compare loss from here to the local router", "ping -c 30 -q router", now(30_000)),
  ];
};
const LOOP = "for i in 1 2 3; do curl -s -o /dev/null -w '%{time_total}\\n' https://example.org; done";
const thread = [
  says("u1", 1, "user", "The mini drops off now and then. Can you find out why?"),
  call("a1", 4, "Read the last day of its link log", "ssh mini-2 'tail -200 link.log'", { duration_ms: 3_400 }),
  call("a2", 9, "Look for restarts", "ssh mini-2 'last reboot | head'", { duration_ms: 1_200 }),
  call("a3", 20, "", LOOP, { duration_ms: 122_000 }),
  says("u2", 60, "user", "And how would we run this in the cloud later, with a passkey for the login?"),
  ...calls(false),
  says("u3", 110, "user", "Try the new voice with the paid account too, please."),
];

const host_worker = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: start, process_id: 4242 };
const daemon = new FakeDaemon({
  ...base, worker_sessions: quiet as never,
  brain: { ...(base.brain as Record<string, unknown>), host_worker } as never,
  conversations: { ...base.conversations, "brain-host": thread },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
// `app.host.send("app.toolRows", { ended })`: the calls end where they stand, and Brain answers.
const ANSWER = "**mini-2 loses 30% of its packets before they leave the house**, mini-1 none. It is the Wi-Fi: a cable fixes it.";
host.on<{ ended: boolean }>("app.toolRows", ({ ended }) => daemon.conversation({
  worker: "brain-host", upserts: [...calls(ended), ...(ended ? [says("r1", 260, "assistant", ANSWER)] : [])],
}));
