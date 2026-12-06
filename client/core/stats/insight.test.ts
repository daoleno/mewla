import { describe, expect, test } from "bun:test";
import {
  formatMinutes,
  hasInsight,
  heatLevel,
  heatMetricFor,
  heatReadout,
  kindLabel,
  parallelLabel,
  peakCell,
  rowLine,
  rowName,
  rowsUseCost,
  shareLabel,
} from "./insight";
import { normalizeInsight, normalizeStatsPayload, type Insight, type SpendRow } from "./statsPayload";

const row = (over: Partial<SpendRow>): SpendRow => ({ key: "k", name: "", cost: 0, costKnown: true, tokens: 0, agentMinutes: 0, sessions: 1, ...over });
const grid = (fill: (day: number, hour: number) => number) => Array.from({ length: 7 }, (_, d) => Array.from({ length: 24 }, (_, h) => fill(d, h)));
const insight = (over: Partial<Insight> = {}): Insight => ({
  works: [], workCount: 0, projects: [row({ key: "Kite", name: "Kite", tokens: 10 })], kinds: [], agents: [], computers: [],
  heat: { cost: grid(() => 0), tokens: grid(() => 0), minutes: grid(() => 0) },
  time: { agentMinutes: 0, wallMinutes: 0, personMinutes: 0, personMessages: 0 },
  ...over,
});

describe("insight wording", () => {
  test("minutes read as minutes, then hours", () => {
    expect(formatMinutes(35)).toBe("35m");
    expect(formatMinutes(204)).toBe("3.4h");
    expect(formatMinutes(120)).toBe("2h");
    expect(formatMinutes(73_777)).toBe("1,230h");
  });

  test("rows that are not a Work, a project or a kind have their own names", () => {
    expect(rowName(row({ key: "brain" }), "projects")).toBe("Brain");
    expect(rowName(row({ key: "none" }), "works")).toBe("Not in a Work");
    expect(rowName(row({ key: "none" }), "projects")).toBe("No project");
    expect(rowName(row({ key: "none" }), "kinds")).toBe("Unsorted");
    expect(rowName(row({ key: "ops", name: "ops" }), "kinds")).toBe("Ops");
    expect(rowName(row({ key: "w1", name: "" }), "works")).toBe("Untitled");
    expect(kindLabel("fix")).toBe("Fix");
  });

  test("a Work's line is its project, kind and time; a project's its Works and time", () => {
    expect(rowLine(row({ key: "w1", project: "Kite", kind: "build", agentMinutes: 204 }), "works")).toBe("Kite · Build · 3.4h");
    expect(rowLine(row({ key: "Kite", works: 12, agentMinutes: 90 }), "projects")).toBe("12 Works · 1.5h");
    expect(rowLine(row({ key: "brain", sessions: 3 }), "works")).toBe("3 sessions");
    expect(rowLine(row({ key: "brain", sessions: 3, works: 0 }), "projects")).toBe("3 sessions");
  });

  test("shares round, and a sliver says so", () => {
    expect(shareLabel(25, 100)).toBe("25%");
    expect(shareLabel(0.4, 100)).toBe("<1%");
    expect(shareLabel(5, 0)).toBe("0%");
  });

  test("rows are measured in dollars when any is priced", () => {
    expect(rowsUseCost([row({ tokens: 9 })])).toBe(false);
    expect(rowsUseCost([row({ tokens: 9 }), row({ cost: 1 })])).toBe(true);
  });

  test("agents at once only when they overlapped long enough to say", () => {
    expect(parallelLabel({ agentMinutes: 900, wallMinutes: 200, personMinutes: 0, personMessages: 0 })).toBe("4.5× at once");
    expect(parallelLabel({ agentMinutes: 20, wallMinutes: 10, personMinutes: 0, personMessages: 0 })).toBe("");
    expect(parallelLabel({ agentMinutes: 100, wallMinutes: 100, personMinutes: 0, personMessages: 0 })).toBe("");
  });
});

describe("the week by hour", () => {
  test("quiet hours still show, the busiest is the strongest", () => {
    expect(heatLevel(0, 100)).toBe(0);
    expect(heatLevel(1, 100)).toBe(1);
    expect(heatLevel(100, 100)).toBe(4);
    expect(heatLevel(30, 100)).toBe(2);
    expect(heatLevel(76, 100)).toBe(4);
  });

  test("the busiest hour and its readout", () => {
    const busy = insight({
      heat: { cost: grid((d, h) => (d === 1 && h === 22 ? 41 : 0)), tokens: grid(() => 0), minutes: grid((d, h) => (d === 1 && h === 22 ? 372 : 0)) },
    });
    expect(peakCell(busy.heat.cost)).toEqual({ day: 1, hour: 22 });
    expect(heatReadout(busy, 1, 22)).toBe("Tue 22:00 · $41.00 · 6.2h");
    expect(heatReadout(busy, 0, 3)).toBe("Mon 03:00 · Quiet");
    expect(peakCell(grid(() => 0))).toBeNull();
  });

  test("spend falls back to time when no hour is priced", () => {
    expect(heatMetricFor(insight(), "cost")).toBe("time");
    expect(heatMetricFor(insight({ heat: { cost: grid(() => 1), tokens: grid(() => 0), minutes: grid(() => 0) } }), "cost")).toBe("cost");
  });
});

describe("the payload", () => {
  test("a daemon without insight keeps today's Stats", () => {
    const view = normalizeStatsPayload({ ranges: { week: { cost: 1, totalTokens: 1, inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheRead: 0, cacheCreate: 0, sessions: 1, models: [], projects: [], skills: [], tools: [], days: [] } } });
    expect(view?.ranges.week.insight).toBeUndefined();
    expect(hasInsight(view?.ranges.week.insight)).toBe(false);
  });

  test("a partial insight is filled in: lists, a 7 × 24 grid and the time", () => {
    const filled = normalizeInsight({ projects: [row({ key: "Kite", tokens: 5 })], heat: { cost: [[1, 2]] } } as unknown as Insight)!;
    expect(filled.works).toEqual([]);
    expect(filled.heat.cost.length).toBe(7);
    expect(filled.heat.cost[0].slice(0, 3)).toEqual([1, 2, 0]);
    expect(filled.heat.minutes[6].length).toBe(24);
    expect(filled.time.agentMinutes).toBe(0);
    expect(hasInsight(filled)).toBe(true);
  });
});
