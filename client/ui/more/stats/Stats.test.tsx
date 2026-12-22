import { describe, expect, open, test } from "nsh/test";
import { answering } from "../../testing/fixtures";

const HARNESS = "../testing/Harness.tsx";

const range = (overrides: Record<string, unknown> = {}) => ({
  cost: 12.5, costKnown: true, costProvenance: "reported", totalTokens: 1_250_000, inputTokens: 1_000_000, outputTokens: 250_000,
  reasoningTokens: 0, cacheRead: 0, cacheCreate: 0, sessions: 3,
  models: [
    { name: "claude-opus-5-6", id: "claude-opus-5-6", provider: "anthropic", cost: 10, costKnown: true, costProvenance: "reported", totalTokens: 1_000_000, inputTokens: 800_000, outputTokens: 200_000, reasoningTokens: 0, cacheRead: 0, cacheCreate: 0, sessions: 2 },
    { name: "gpt-6", id: "gpt-6", provider: "openai", cost: 2.5, costKnown: true, costProvenance: "estimated", totalTokens: 250_000, inputTokens: 200_000, outputTokens: 50_000, reasoningTokens: 0, cacheRead: 0, cacheCreate: 0, sessions: 1, estimateSource: "LiteLLM" },
  ],
  projects: [{ name: "mewla", cost: 12.5, costKnown: true, totalTokens: 1_250_000, inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheRead: 0, cacheCreate: 0, sessions: 3 }],
  skills: [], tools: [{ name: "Bash", calls: 40 }],
  days: [{ date: today(), cost: 12.5, totalTokens: 1_250_000, inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheRead: 0, cacheCreate: 0, sessions: 3 }],
  ...overrides,
});

function today(): string {
  return daysAgo(0);
}

function daysAgo(n: number): string {
  const d = new Date();
  d.setDate(d.getDate() - n);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

/** A week with activity on the days `active` names (days ago), `1000 × (n + 1)` tokens and `$(n + 1)` each. */
function week(active: number[]) {
  return active.map((n) => ({ date: daysAgo(n), cost: n + 1, totalTokens: 1000 * (n + 1), inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheRead: 0, cacheCreate: 0, sessions: 1 })).reverse();
}

function computer(stats: () => unknown, providers: unknown = { defaults: {} }) {
  const asked: string[] = [];
  return {
    asked,
    host: {
      params: { page: { name: "stats" } },
      handlers: {
        "app.daemon": ({ type }: { type: string }) => {
          asked.push(type);
          if (type === "list_providers") return providers;
          if (type === "get_stats") return stats();
          return { error: `unexpected ${type}` };
        },
      },
    },
  };
}

const grid = (fill: (day: number, hour: number) => number) => Array.from({ length: 7 }, (_, d) => Array.from({ length: 24 }, (_, h) => fill(d, h)));
const spend = (key: string, name: string, cost: number, over: Record<string, unknown> = {}) => ({ key, name, cost, costKnown: true, tokens: cost * 100_000, agentMinutes: cost * 12, sessions: 2, ...over });

/** Where an invented fortnight went: two projects, Brain, two kinds, two Works, busiest on Tuesdays at 22:00. */
function insight() {
  return {
    works: [spend("w-sync", "Kite sync engine", 6, { project: "Kite", kind: "build", agent: "claude" }), spend("w-crash", "Lark crash on open", 3, { project: "Lark", kind: "fix", agent: "codex" }), spend("brain", "Brain", 2.5)],
    workCount: 2,
    projects: [spend("Kite", "Kite", 6, { works: 1 }), spend("Lark", "Lark", 3, { works: 1 }), spend("brain", "brain", 2.5)],
    kinds: [spend("build", "build", 6, { works: 1 }), spend("fix", "fix", 3, { works: 1 }), spend("brain", "brain", 2.5)],
    agents: [spend("claude", "claude", 8.5), spend("codex", "codex", 3)],
    computers: [spend("desk", "desk", 11.5)],
    heat: { cost: grid((d, h) => (d === 1 && h === 22 ? 4 : h === 10 ? 0.5 : 0)), tokens: grid(() => 0), minutes: grid((d, h) => (d === 1 && h === 22 ? 180 : h === 10 ? 30 : 0)) },
    time: { agentMinutes: 1_380, wallMinutes: 300, personMinutes: 95, personMessages: 42 },
  };
}

describe("Stats", () => {
  test("opens on 14 days with the total spend as its title, the models and the projects", async () => {
    const c = computer(() => ({ ranges: { day: range(), week: range({ cost: 3 }), fortnight: range(), month: range({ cost: 99 }), all: range() } }));
    const app = await open(HARNESS, c);
    await app.waitFor("id:stats-summary");
    expect(app.texts().slice(0, 2)).toEqual(["Last 14 days", "$12.50"]);
    expect(app.shows("id:stats-range-week")).toBe(true);
    expect(app.shows("id:stats-range-fortnight")).toBe(true);
    expect(app.shows("id:stats-range-month")).toBe(true);
    expect(app.shows("id:stats-range-day")).toBe(false);
    expect(app.shows("id:stats-range-all")).toBe(false);
    const texts = app.texts().join(" | ");
    expect(texts).toContain("$12.50");
    expect(texts).toContain("1.3M");
    expect(app.texts()).toContain("Cost");
    expect(app.texts()).toContain("Reported");
    expect(texts).toContain("claude-opus-5-6");
    expect(texts).toContain("≈$2.50");
    expect(texts).toContain("mewla");
    expect(texts).toContain("40 calls");
  });

  test("a model opens its full details", async () => {
    const app = await open(HARNESS, computer(() => ({ ranges: { week: range(), all: range() } })));
    await app.waitFor("text:gpt-6");
    await app.press("text:gpt-6");
    await app.waitFor("id:stats-model");
    const texts = app.texts().join(" | ");
    expect(texts).toContain("Price type");
    expect(texts).toContain("$2.50");
    expect(texts).toContain("LiteLLM");
  });

  test("an empty computer says so after asking again, and a failure offers to try again", async () => {
    const empty = computer(() => ({ ranges: {} }));
    const app = await open(HARNESS, empty);
    await app.waitFor("text:No stats yet", { timeout: 8_000 });
    expect(empty.asked.filter((t) => t === "get_stats").length).toBe(4);

    let fail = true;
    const flaky = await open(HARNESS, computer(() => (fail ? { error: "Stats request timed out." } : { ranges: { week: range() } })));
    await flaky.waitFor("text:Stats didn't load");
    expect(flaky.texts()).toContain("Stats request timed out.");
    fail = false;
    await flaky.press("id:stats-failed-action");
    await flaky.waitFor("id:stats-summary");
  }, 15_000);

  test("a range without activity says so when other ranges have some", async () => {
    const app = await open(HARNESS, computer(() => ({ ranges: { week: range({ cost: 0, totalTokens: 0, sessions: 0, models: [], projects: [], tools: [], days: [] }), fortnight: range(), month: range() } })));
    await app.waitFor("id:stats-summary");
    await app.press("id:stats-range-week");
    await app.waitFor("text:No activity in the last 7 days");
  });

  test("a Provider routing Codex hides the subscription card; ChatGPT sign-in shows the time left", async () => {
    const subscription = { authKind: "official", state: "available", plan: "pro", windows: [{ name: "primary", usedPercent: 30, windowMinutes: 300 }] };
    const direct = await open(HARNESS, computer(() => ({ ranges: { week: range() }, codexSubscription: subscription })));
    await direct.waitFor("id:codex-card");
    expect(direct.texts()).toContain("ChatGPT Pro");
    expect(direct.texts()).toContain("70% left");
    // The plan is Codex's: its row carries Codex's logo (SPEC §10.4).
    expect(direct.shows("id:codex-plan")).toBe(true);
    const routed = await open(HARNESS, computer(() => ({ ranges: { week: range() }, codexSubscription: subscription }), { defaults: { codex: { connection_id: "c1" } } }));
    await routed.waitFor("id:stats-summary");
    expect(routed.shows("id:codex-card")).toBe(false);
  });

  test("a swipe across the page moves between ranges; the tabs still do too", async () => {
    const app = await open(HARNESS, computer(() => ({ ranges: { week: range({ cost: 1 }), fortnight: range(), month: range({ cost: 99 }) } })));
    await app.waitFor("text:$12.50");
    await app.drag("id:stats-summary", { x: -140 });
    await app.waitFor("text:$99.00");
    await app.drag("id:stats-summary", { x: 140 });
    await app.waitFor("text:$12.50");
    await app.drag("id:stats-summary", { x: 140 });
    await app.waitFor("text:$1.00");
    // Past the first range there is nothing more to the right.
    await app.drag("id:stats-summary", { x: 140 });
    expect(app.texts()).toContain("$1.00");
    await app.press("id:stats-range-month");
    await app.waitFor("text:$99.00");
  });

  test("in a browser the ranges change by their tabs only; a swipe leaves the range alone", async () => {
    const app = await open(HARNESS, { ...computer(() => ({ ranges: { week: range({ cost: 1 }), fortnight: range(), month: range({ cost: 99 }) } })), platform: "web" });
    await app.waitFor("text:$12.50");
    await app.drag("id:stats-summary", { x: -140 });
    await app.wait(100);
    expect(app.texts()).toContain("$12.50");
    expect(app.texts()).not.toContain("$99.00");
    await app.press("id:stats-range-month");
    await app.waitFor("text:$99.00");
  });

  test("a swipe that starts on the activity chart scrubs it and leaves the range alone", async () => {
    const app = await open(HARNESS, computer(() => ({ ranges: { week: range({ days: week([0, 1, 2, 3, 4, 5, 6]) }), month: range({ cost: 99 }) } })));
    await app.waitFor("id:activity-chart");
    // The one chart is spend by day: "Today · $1.00".
    expect(app.texts()).toContain("Spend");
    expect(app.texts()).toContain("Today ·");
    expect(app.texts()).toContain("$1.00");
    await app.dragAndHold("id:activity-chart", { x: -100 });
    expect(app.texts()).not.toContain("$1.00");
    expect(app.texts()).not.toContain("Today ·");
    await app.drop();
    // Lifting the finger resets the readout and opens nothing.
    await app.wait(100);
    expect(app.shows("id:stats-day")).toBe(false);
    expect(app.texts()).toContain("$1.00");
    expect(app.texts()).toContain("$12.50");
  });

  test("a tap on the chart opens that day when it had activity, and nothing on an empty day", async () => {
    const busy = await open(HARNESS, computer(() => ({ ranges: { week: range({ days: week([0, 1, 2, 3, 4, 5, 6]) }) } })));
    await busy.waitFor("id:activity-chart");
    await busy.press("id:activity-chart");
    await busy.waitFor("id:stats-day");
    expect(busy.texts()).toContain("4K");

    const quiet = await open(HARNESS, computer(() => ({ ranges: { week: range({ days: week([0]) }) } })));
    await quiet.waitFor("id:activity-chart");
    await quiet.press("id:activity-chart");
    await quiet.wait(100);
    expect(quiet.shows("id:stats-day")).toBe(false);
  });

  test("the chart and the model rows say what they are to a screen reader", async () => {
    const app = await open(HARNESS, computer(() => ({ ranges: { week: range() } })));
    await app.waitFor("id:stats-summary");
    expect(app.shows("label:Daily spend")).toBe(true);
    expect(app.shows("label:gpt-6, openai, Estimated cost $2.50, 250K tokens · 1 session")).toBe(true);
  });

  test("with no known cost on any day the chart draws activity instead", async () => {
    const unpriced = week([0, 1]).map((d) => ({ ...d, cost: 0, costKnown: false }));
    const app = await open(HARNESS, computer(() => ({ ranges: { week: range({ cost: 0, costKnown: false, days: unpriced }) } })));
    await app.waitFor("id:activity-chart");
    expect(app.texts()).toContain("Activity");
    expect(app.texts()).toContain("1K tokens");
    expect(app.shows("label:Daily activity")).toBe(true);
  });

  test("a model's id, facts and notes can be copied", async () => {
    const app = await open(HARNESS, computer(() => ({ ranges: { week: range() }, pricing: { basis: "Estimated from public list prices", source: "LiteLLM", stale: false, lastError: "Catalog refresh failed" } })));
    await app.waitFor("text:gpt-6");
    await app.press("text:gpt-6");
    await app.waitFor("id:stats-model");
    await app.press("id:copy-model-id");
    await app.waitUntil(() => app.clipboard() === "gpt-6");
    app.onDialog((dialog) => (dialog.sheet ? "Copy" : null));
    await answering(app, () => app.longPress("id:model-fact-Source"));
    expect(app.dialogs().at(-1)?.title).toBe("Source");
    await app.waitUntil(() => app.clipboard() === "LiteLLM");
    await answering(app, () => app.longPress("text:Catalog refresh failed"));
    await app.waitUntil(() => app.clipboard() === "Catalog refresh failed");
  });

  test("a switch to another computer closes an open model or day page", async () => {
    const app = await open(HARNESS, computer(() => ({ ranges: { week: range({ days: week([0, 1, 2, 3, 4, 5, 6]) }) } })));
    await app.waitFor("text:gpt-6");
    await app.press("text:gpt-6");
    await app.waitFor("id:stats-model");
    await app.host.send("app.daemonSwitch", { id: "s2", name: "Laptop" });
    await app.waitFor("id:stats-model", { state: "gone" });
    await app.waitFor("id:stats-summary");
    await app.press("id:activity-chart");
    await app.waitFor("id:stats-day");
    await app.host.send("app.daemonSwitch", { id: "s3", name: "Desk" });
    await app.waitFor("id:stats-day", { state: "gone" });
    // Only the detail page closes: Stats stays.
    expect(app.shows("id:stats")).toBe(true);
  });

  test("a range with stats but no models, then one with models, shows the Models card", async () => {
    const app = await open(HARNESS, computer(() => ({ ranges: { week: range({ models: [], projects: [] }), fortnight: range(), month: range() } })));
    await app.waitFor("id:stats-summary");
    await app.press("id:stats-range-week");
    await app.waitFor("id:stats-models", { state: "gone" });
    await app.press("id:stats-range-fortnight");
    await app.waitFor("id:stats-models");
    expect(app.shows("id:stats-projects")).toBe(true);
  });

  test("a switch to another computer drops the last computer's stats", async () => {
    let n = 0;
    const app = await open(HARNESS, computer(() => (++n === 1 ? { ranges: { week: range() } } : { ranges: { week: range({ cost: 99, costKnown: true, projects: [], days: [] }) } })));
    await app.waitFor("text:$12.50");
    await app.host.send("app.daemonSwitch", { id: "s2", name: "Laptop" });
    await app.waitFor("text:$99.00");
    expect(app.texts()).not.toContain("$12.50");
  });

  test("where the time and tokens went: agent and person time, the share of each project, kind and Work, the week by hour", async () => {
    const opened: string[] = [];
    const c = computer(() => ({ ranges: { week: range(), fortnight: range({ insight: insight() }), month: range() } }));
    const app = await open(HARNESS, { ...c, host: { ...c.host, handlers: { ...c.host.handlers, "app.openWork": ({ workId }: { workId: string }) => { opened.push(workId); return null; } } } });
    await app.waitFor("id:stats-where");
    const texts = app.texts().join(" | ");
    expect(texts).toContain("Agent time");
    expect(texts).toContain("23h");
    expect(texts).toContain("4.6× at once");
    expect(texts).toContain("Your time");
    expect(texts).toContain("42 messages");
    // Projects first, each with its share of the range.
    expect(texts).toContain("Kite");
    expect(texts).toContain("52% · 1 Work · 1.2h");
    expect(texts).toContain("Brain");
    // The busiest hour reads over the map.
    expect(app.texts()).toContain("Tue 22:00 · $4.00 · 3h");
    await app.press("id:where-dimension-kinds");
    await app.waitFor("text:Build");
    expect(app.texts()).toContain("Fix");
    await app.press("id:where-dimension-works");
    await app.waitFor("text:Kite sync engine");
    expect(app.texts().join(" | ")).toContain("52% · Kite · Build · 1.2h");
    await app.press("text:Kite sync engine");
    await app.waitUntil(() => opened.length === 1);
    expect(opened).toEqual(["w-sync"]);
    // Brain's own sessions are under projects and kinds, not a Work.
    expect(app.shows("id:where-works-brain")).toBe(false);
    await app.press("id:when-metric-time");
    await app.waitFor("id:when-grid");
    // A range without an insight (an older computer) keeps its folders and its sessions tile.
    await app.press("id:stats-range-week");
    await app.waitFor("id:stats-projects");
    expect(app.shows("id:stats-where")).toBe(false);
    expect(app.texts()).toContain("Sessions");
  });

  // Owner 12-18 (363 points): a name broke letter by letter into two lines and its details into three, between a fixed bar and
  // the amount. On a phone a ranked row gives its text the whole width: name and detail one line each, the meter under them
  // with the amount at its end; a model with no price says so in words.
  for (const fontScale of [1, 1.3]) {
    test(`ranked rows on a phone keep each name and detail on one line (363 points, text ${fontScale})`, async () => {
      const models = [
        ...range().models,
        { name: "claude-sonnet-5-6-20261001", id: "claude-sonnet-5-6-20261001", provider: "anthropic", cost: 1, costKnown: true, costProvenance: "estimated", totalTokens: 2_700_000_000, inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheRead: 0, cacheCreate: 0, sessions: 214 },
        { name: "gemini-4-neon-flash-preview", id: "gemini-4-neon-flash-preview", provider: "google", cost: 0, costKnown: false, totalTokens: 391_600_000, inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheRead: 0, cacheCreate: 0, sessions: 20 },
      ];
      const stats = () => ({ ranges: { week: range({ models }), fortnight: range({ models }), all: range({ models }) } });
      const app = await open(HARNESS, { platform: "android" as const, width: 363, height: 844, fontScale, ...computer(stats) });
      await app.waitFor("id:stats-models");
      expect(app.texts()).toContain("No price");
      expect(app.texts()).not.toContain("—");
      for (const model of models) {
        const key = JSON.stringify([model.provider, model.id]);
        const row = app.layout(`id:model-${key}`);
        const title = app.layout(`text:${model.id}`);
        expect(row && title).toBeTruthy();
        // One line: the frame is no taller than a line of its type (a wrapped name is two).
        const type = app.spanStyle(`text:${model.id}`);
        expect(title!.height).toBeLessThan(type.fontSize * 1.9);
        // The name has the row less its tile and chevron, never the 72 points a fixed bar left it.
        expect(title!.width).toBeGreaterThan(200);
      }
      const detail = app.layout("text:2.7B tokens · 214 sessions");
      expect(detail).toBeTruthy();
      expect(detail!.height).toBeLessThan(app.spanStyle("text:2.7B tokens · 214 sessions").fontSize * 1.9);
      // The meter and the amount share a line, under the detail.
      const meter = app.layout("id:ranked-meter >> nth=0");
      expect(meter).toBeTruthy();
    });
  }
});
