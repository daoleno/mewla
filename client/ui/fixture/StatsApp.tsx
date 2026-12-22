// Stats with where the time went (client/scripts/shots/stats.js, with --entry): a fortnight shaped like a busy
// computer's (shares, counts and the week's rhythm only; every name and number is invented).
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const base = scenario();
const dateKey = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
const daysAgo = (n: number) => dateKey(new Date(Date.now() - n * 86_400_000));
const row = (key: string, name: string, cost: number, over: Record<string, unknown> = {}) => ({ key, name, cost, costKnown: true, tokens: Math.round(cost * 3_100_000), agentMinutes: Math.round(cost * 5.3), sessions: Math.max(1, Math.round(cost / 9)), ...over });

function insight(scale: number) {
  const s = (n: number) => n * scale;
  // The week's rhythm: quiet before dawn, busy afternoons and late evenings, Workers left running overnight.
  const hourly = (d: number, h: number) => (h < 6 ? 0.35 : h < 9 ? 0.2 : h < 12 ? 0.7 : h < 19 ? 1 : 0.85) * (d >= 5 ? 0.7 : 1) * (d === 1 && h === 22 ? 1.6 : 1);
  const weight = Array.from({ length: 7 }, (_, d) => Array.from({ length: 24 }, (_, h) => hourly(d, h)));
  const sum = weight.flat().reduce((a, b) => a + b, 0);
  const total = s(1_400);
  return {
    works: [
      row("w1", "Offline sync for the field app", s(118), { project: "Kite", kind: "build", agent: "claude" }),
      row("w2", "Checkout crash on cold start", s(96), { project: "Kite", kind: "fix", agent: "claude" }),
      row("w3", "Nightly import pipeline", s(83), { project: "Atlas data", kind: "build", agent: "codex" }),
      row("w4", "Pricing page redesign", s(71), { project: "Lark", kind: "design", agent: "claude" }),
      row("w5", "Release 2.3 to the stores", s(64), { project: "Kite", kind: "release", agent: "claude" }),
      row("w6", "Vendor API comparison", s(52), { project: "Atlas data", kind: "research", agent: "claude" }),
      row("w7", "Disk alerts on the build box", s(38), { project: "Ops", kind: "ops", agent: "codex" }),
      row("brain", "Brain", s(210)),
    ],
    workCount: Math.round(s(160)),
    projects: [
      row("Kite", "Kite", s(390), { works: Math.round(s(48)) }), row("Atlas data", "Atlas data", s(300), { works: Math.round(s(36)) }),
      row("brain", "brain", s(210)), row("Lark", "Lark", s(240), { works: Math.round(s(30)) }), row("Ops", "Ops", s(150), { works: Math.round(s(28)) }),
      row("Wren", "Wren", s(80), { works: Math.round(s(12)) }), row("none", "", s(30)),
    ],
    kinds: [
      row("build", "build", s(480), { works: Math.round(s(52)) }), row("fix", "fix", s(270), { works: Math.round(s(40)) }), row("brain", "brain", s(210)),
      row("ops", "ops", s(170), { works: Math.round(s(30)) }), row("research", "research", s(110), { works: Math.round(s(14)) }),
      row("review", "review", s(80), { works: Math.round(s(12)) }), row("release", "release", s(50), { works: Math.round(s(6)) }), row("design", "design", s(30), { works: Math.round(s(6)) }),
    ],
    agents: [row("claude", "claude", s(1_330)), row("codex", "codex", s(70))],
    computers: [row("desk", "Desk", total)],
    heat: {
      cost: weight.map((r) => r.map((w) => (w / sum) * total)),
      tokens: weight.map((r) => r.map((w) => Math.round((w / sum) * total * 3_100_000))),
      minutes: weight.map((r) => r.map((w) => Math.round((w / sum) * s(7_400)))),
    },
    time: { agentMinutes: Math.round(s(7_400)), wallMinutes: Math.round(s(1_720)), personMinutes: Math.round(s(430)), personMessages: Math.round(s(160)) },
  };
}

const model = (name: string, id: string, provider: string, cost: number, tokens: number, sessions: number) => ({ name, id, provider, cost, costKnown: true, costProvenance: "estimated", totalTokens: Math.round(tokens), inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheRead: 0, cacheCreate: 0, sessions: Math.round(sessions) });

function range(days: number) {
  const scale = days / 14;
  const cells = Array.from({ length: days }, (_, i) => {
    const cost = 100 * (0.6 + 0.4 * Math.abs(Math.sin(i * 1.7)));
    return { date: daysAgo(days - 1 - i), cost, costKnown: true, totalTokens: Math.round(cost * 3_100_000), inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheRead: 0, cacheCreate: 0, sessions: 18 };
  });
  const cost = 1_400 * scale;
  return {
    cost, costKnown: true, costProvenance: "estimated", totalTokens: Math.round(cost * 3_100_000), totalTokensKnown: true, inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheRead: 0, cacheCreate: 0,
    sessions: Math.round(260 * scale),
    models: [
      model("Claude Opus 5.6", "claude-opus-5-6", "anthropic", cost * 0.84, cost * 2_500_000, 150 * scale),
      model("Claude Sonnet 5.6", "claude-sonnet-5-6-20261001", "anthropic", cost * 0.11, cost * 500_000, 80 * scale),
      model("gpt-6.3-astra", "gpt-6.3-astra", "openai", cost * 0.05, cost * 120_000, 30 * scale),
      // A model with no price list entry: tokens and sessions are known, its cost is not.
      { name: "gemini-4-neon-flash-preview", id: "gemini-4-neon-flash-preview", provider: "google", cost: 0, costKnown: false, totalTokens: Math.round(cost * 90_000), inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheRead: 0, cacheCreate: 0, sessions: Math.round(20 * scale) },
    ],
    projects: [],
    skills: [
      { name: "frontend-design", calls: Math.round(41 * scale), projects: ["Kite", "Lark"] },
      { name: "plugin-dev:plugin-structure", calls: Math.round(23 * scale), projects: ["Atlas data", "Kite", "Lark", "Ops"] },
      { name: "review", calls: Math.round(9 * scale), projects: [] },
    ],
    tools: [{ name: "Bash", calls: Math.round(4_000 * scale) }, { name: "Read", calls: Math.round(3_100 * scale) }, { name: "mcp__plugin_context7_context7__query-docs", calls: Math.round(210 * scale) }],
    days: cells,
    insight: insight(scale),
  };
}

const daemon = new FakeDaemon({
  ...base,
  replies: {
    ...base.replies,
    get_stats: { type: "stats_data", ranges: { day: range(1), week: range(7), fortnight: range(14), month: range(30), all: range(60) } },
    list_providers: { type: "providers", defaults: {} },
  },
});
installPlatform({ ...platform(), openSocket: () => daemon.open() });

