// The same tool calls in Brain chat and in Worker Sessions of every agent (client/scripts/shots/tool-display.js,
// with --entry): a command, a read, a search, an edit, a fetch, a browser call, a failure and a long run, each event
// shaped as its agent's reader leaves it with the daemon's `tool` (work/conversation_tool.go). What differs is what
// the agent says between calls: Brain's Claude nothing, a Worker's Claude its "updates" thinking, Codex its reasoning,
// Pi and agy their reasoning. Invented content; never bundled.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

type Agent = "brain" | "claude" | "codex" | "pi" | "antigravity";
type Tool = { kind: string; target?: string; scope?: string; intent?: string; name?: string; server?: string; status: string; result?: string; added?: number; removed?: number; duration_ms?: number };
type Call = { tool: Tool; command?: string; output?: string; files?: string[]; toolName: Record<"claude" | "codex" | "pi" | "antigravity", string> };

const base = scenario();
const MIN = 60_000;
const at = (secondsAgo: number) => new Date(Date.now() - secondsAgo * 1000).toISOString();
const SOURCE: Record<Agent, string> = { brain: "claude_code_transcript", claude: "claude_code_transcript", codex: "codex_rollout", pi: "", antigravity: "" };
const REPO = "/home/me/work/shop-web";

const sh = (command: string, tool: Omit<Tool, "status"> & { status?: string }, output = ""): Call => ({
  command, output, tool: { status: "done", ...tool },
  toolName: { claude: "Bash", codex: "exec_command", pi: "bash", antigravity: "run_command" },
});
const named = (claude: string, codex: string, tool: Tool, files?: string[]): Call => ({
  tool, files, toolName: { claude, codex, pi: claude.toLowerCase(), antigravity: claude.toLowerCase() },
});

/** The first turn: one of every kind, a failure among them. */
const FIRST: Call[] = [
  sh("git status --short", { kind: "command", target: "git status --short", intent: "Show what changed", duration_ms: 410 }, " M src/cart.ts\n?? notes.md"),
  named("Read", "exec_command", { kind: "read", target: `${REPO}/src/cart.ts`, status: "done", result: "lines 1–200", duration_ms: 30 }, [`${REPO}/src/cart.ts`]),
  named("Grep", "exec_command", { kind: "search", target: "retryPayment", scope: "src", status: "done", result: "4 results", duration_ms: 60 }),
  named("Edit", "apply_patch", { kind: "edit", target: `${REPO}/src/cart.ts`, status: "done", added: 12, removed: 3, duration_ms: 40 }, [`${REPO}/src/cart.ts`]),
  sh("npm test -- cart", { kind: "command", target: "npm test -- cart", intent: "Run the cart tests", status: "failed", result: "exit 1", duration_ms: 18_400 },
    "FAIL src/cart.test.ts\n  ● checkout › waits for the payment frame\n    expect(received).toBe(expected)\n    Expected: \"ready\"\n    Received: \"loading\"\nTests: 1 failed, 23 passed"),
  named("WebFetch", "web_fetch", { kind: "fetch", target: "https://docs.example.com/payments/iframe", status: "done", result: "200", duration_ms: 1_200 }),
  named("mcp__browser__navigate", "mcp__browser__navigate", { kind: "browser", name: "Navigate", server: "browser", target: "http://localhost:3000/cart", status: "done", duration_ms: 2_300 }),
];

/** The second turn: a long run of commands, one of them minutes long. */
const LONG: Call[] = [
  ...["unit", "api", "checkout", "cart", "search", "e2e"].map((suite, i) =>
    sh(`npm test -- ${suite}`, { kind: "command", target: `npm test -- ${suite}`, intent: `Run the ${suite} tests`, duration_ms: i === 5 ? 252_000 : 9_000 + i * 1_300 }, `Tests: ${20 + i} passed`)),
  named("Read", "exec_command", { kind: "read", target: `${REPO}/coverage/summary.txt`, status: "done", result: "lines 1–40", duration_ms: 25 }, [`${REPO}/coverage/summary.txt`]),
  sh("git diff --stat", { kind: "command", target: "git diff --stat", duration_ms: 120 }, " src/cart.ts | 15 ++++++++++---"),
];

/** What each agent says between calls (Brain's Claude: nothing). */
const THOUGHTS = [
  "The test waits on the cart badge, not on the payment frame; reading the retry next.",
  "The retry fires before the frame reports ready. Waiting on its ready message instead.",
  "One failure left, from the old timeout. Checking the provider's docs for the ready event.",
];

let seq = 0;
function thread(agent: Agent) {
  const events: Record<string, unknown>[] = [];
  let clock = 40 * 60;
  const push = (event: Record<string, unknown>) => {
    clock -= 20;
    seq += 1;
    events.push({ id: `${agent}-${seq}`, seq, timestamp: at(clock), source: SOURCE[agent], ...event });
  };
  const thought = (index: number) => {
    const body = THOUGHTS[index % THOUGHTS.length];
    if (agent === "brain") return;
    if (agent === "claude") push({ kind: "update", role: "assistant", body });
    else push({ kind: agent === "codex" ? "commentary" : "reasoning", title: "Reasoning", body, status: "done" });
  };
  const call = (c: Call) => {
    const flavor = agent === "brain" ? "claude" : agent;
    const status = c.tool.status === "failed" ? "failed" : "done";
    const shell = c.command !== undefined && (flavor === "claude" || flavor === "pi" || flavor === "antigravity");
    push({
      kind: flavor === "claude" ? (shell ? "command" : "tool") : flavor === "codex" ? (c.toolName.codex === "apply_patch" ? "patch" : "tool") : "tool_call",
      title: "Tool", tool_name: c.toolName[flavor], call_id: `call-${seq + 1}`, status, exit_code: status === "failed" ? 1 : 0,
      ...(c.command !== undefined ? { command: c.command, output: c.output } : {}),
      ...(flavor === "claude" && shell ? { body: c.tool.intent ?? "" } : {}),
      ...(c.files ? { files: c.files } : {}),
      tool: c.tool,
    });
  };
  push({ kind: "user_message", role: "user", body: "Find why checkout.spec fails one run in six and fix it." });
  FIRST.forEach((c, i) => {
    if (i === 1 || i === 3 || i === 5) thought(i);
    call(c);
  });
  push({ kind: "assistant_message", role: "assistant", body: "The retry fired before the payment frame was ready. It now waits for the frame's ready message; one old timeout still fails, fixing it next." });
  push({ kind: "user_message", role: "user", body: "Run the whole suite." });
  LONG.forEach((c, i) => {
    if (i === 2) thought(0);
    call(c);
  });
  push({ kind: "assistant_message", role: "assistant", body: "All six suites pass, the e2e run took four minutes. Coverage on cart.ts is up to 91%." });
  return events;
}

const SESSIONS: { id: string; agent: Exclude<Agent, "brain">; name: string }[] = [
  { id: "tools-claude", agent: "claude", name: "Checkout fix · Claude" },
  { id: "tools-codex", agent: "codex", name: "Checkout fix · Codex" },
  { id: "tools-pi", agent: "pi", name: "Checkout fix · Pi" },
  { id: "tools-agy", agent: "antigravity", name: "Checkout fix · agy" },
];
const COMMAND: Record<string, string> = { claude: "claude", codex: "codex", pi: "pi", antigravity: "agy" };
const template = (base.worker_sessions ?? []).find((w) => w.id === "a11y")!;
const brainThread = thread("brain");
const daemon = new FakeDaemon({
  ...base,
  worker_sessions: [
    ...SESSIONS.map((s) => ({ ...template, id: s.id, name: s.name, provider: s.agent, command: COMMAND[s.agent], project: "shop-web", cwd: REPO,
      status: "done", activity: "", summary: "", running_since: undefined, updated_at: new Date(Date.now() - 5 * MIN).toISOString(),
      // agy has a chat where the daemon reads its events (daemon/server/worker_session_capabilities.go).
      ...(s.agent === "antigravity" ? { capabilities: { structured_events: true } } : {}) })),
    ...(base.worker_sessions ?? []),
  ],
  conversations: { ...base.conversations, "brain-host": brainThread, ...Object.fromEntries(SESSIONS.map((s) => [s.id, thread(s.agent)])) },
  history: { ...base.history, "t-now": brainThread },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });
