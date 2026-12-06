import { formatAvailableCost, formatCost, formatTokens } from "./format";
import type { Insight, SpendRow } from "./statsPayload";

/**
 * How Stats words where the time and tokens went (daemon/stats/insight.go): which Work, which project, which kind of
 * work, at what hour, and how the agents' time compares with the person's.
 */

/** The daemon's rows that are not a Work, a project or a kind. */
export const BRAIN_KEY = "brain";
export const NONE_KEY = "none";

export type InsightDimension = "works" | "projects" | "kinds";

/** "35m", "3.4h", "214h" */
export function formatMinutes(minutes: number): string {
  if (minutes < 60) return `${Math.round(minutes)}m`;
  const hours = minutes / 60;
  return hours < 10 ? `${hours.toFixed(1).replace(/\.0$/, "")}h` : `${Math.round(hours).toLocaleString("en-US")}h`;
}

const KINDS: Record<string, string> = {
  build: "Build", fix: "Fix", review: "Review", research: "Research", ops: "Ops", release: "Release", design: "Design", other: "Other",
};

/** A kind of work in a word: "Build", "Fix"; Brain's own sessions are Brain. */
export function kindLabel(kind: string | undefined): string {
  if (!kind) return "";
  if (kind === BRAIN_KEY) return "Brain";
  return KINDS[kind] ?? kind.charAt(0).toUpperCase() + kind.slice(1);
}

/** A row's name: Brain's sessions, what no Work, project or kind claims, a kind in a word, else the name. */
export function rowName(row: SpendRow, dimension: InsightDimension): string {
  if (row.key === BRAIN_KEY) return "Brain";
  if (row.key === NONE_KEY) return dimension === "works" ? "Not in a Work" : dimension === "kinds" ? "Unsorted" : "No project";
  if (dimension === "kinds") return kindLabel(row.key);
  return row.name || "Untitled";
}

/** A row's second line: a Work's project, kind and agent time; a project's or kind's Works and agent time. */
export function rowLine(row: SpendRow, dimension: InsightDimension): string {
  const time = row.agentMinutes > 0 ? formatMinutes(row.agentMinutes) : "";
  if (dimension === "works") {
    if (row.key === BRAIN_KEY || row.key === NONE_KEY) return [`${row.sessions} ${row.sessions === 1 ? "session" : "sessions"}`, time].filter(Boolean).join(" · ");
    return [row.project === BRAIN_KEY ? "" : row.project, kindLabel(row.kind), time].filter(Boolean).join(" · ");
  }
  const works = row.works ? `${row.works} ${row.works === 1 ? "Work" : "Works"}` : `${row.sessions} ${row.sessions === 1 ? "session" : "sessions"}`;
  return [works, time].filter(Boolean).join(" · ");
}

/** Rows are measured in dollars when any has a cost, else in tokens. */
export function rowsUseCost(rows: readonly SpendRow[]): boolean {
  return rows.some((row) => row.cost > 0);
}

export function rowValue(row: SpendRow, usesCost: boolean): number {
  return usesCost ? row.cost : row.tokens;
}

/** "21%", "<1%" */
export function shareLabel(value: number, total: number): string {
  if (total <= 0 || value <= 0) return "0%";
  const share = (value / total) * 100;
  return share < 1 ? "<1%" : `${Math.round(share)}%`;
}

/** A row's figure: its cost ("$171", "$12+" when part is unpriced), or its tokens when nothing is priced. */
export function rowFigure(row: SpendRow, usesCost: boolean): string {
  return usesCost ? formatAvailableCost(row.cost, row.costKnown) : formatTokens(row.tokens);
}

/** How many agents worked at once on average while any did: "4.6×", or "" when there is too little to say. */
export function parallelLabel(time: Insight["time"]): string {
  if (time.wallMinutes < 30 || time.agentMinutes <= time.wallMinutes) return "";
  return `${(time.agentMinutes / time.wallMinutes).toFixed(1).replace(/\.0$/, "")}× at once`;
}

export function messagesLabel(n: number): string {
  return `${n.toLocaleString("en-US")} ${n === 1 ? "message" : "messages"}`;
}

export type HeatMetric = "cost" | "time";

/** The heat map's grid in the chosen measure: dollars, or the agents' minutes. */
export function heatGrid(insight: Insight, metric: HeatMetric): number[][] {
  return metric === "cost" ? insight.heat.cost : insight.heat.minutes;
}

/** A spend heat map falls back to time when no hour has a known cost. */
export function heatMetricFor(insight: Insight, wanted: HeatMetric): HeatMetric {
  if (wanted === "cost" && !insight.heat.cost.some((row) => row.some((v) => v > 0))) return "time";
  return wanted;
}

/** 0 for an empty hour, then 1-4 by the hour's share of the busiest one: a quiet hour still shows, the peaks stand out. */
export function heatLevel(value: number, max: number): number {
  if (value <= 0 || max <= 0) return 0;
  return Math.min(4, Math.max(1, Math.ceil((value / max) * 4)));
}

export const WEEKDAYS = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"] as const;

export function hourLabel(hour: number): string {
  return `${String(hour).padStart(2, "0")}:00`;
}

/** The busiest hour of the grid, or null when every hour is empty. */
export function peakCell(grid: number[][]): { day: number; hour: number } | null {
  let best: { day: number; hour: number } | null = null;
  let most = 0;
  grid.forEach((row, day) => row.forEach((value, hour) => {
    if (value > most) {
      most = value;
      best = { day, hour };
    }
  }));
  return best;
}

/** One hour's readout: "Tue 22:00 · $41 · 6.2h". */
export function heatReadout(insight: Insight, day: number, hour: number): string {
  const cost = insight.heat.cost[day]?.[hour] ?? 0;
  const minutes = insight.heat.minutes[day]?.[hour] ?? 0;
  const tokens = insight.heat.tokens[day]?.[hour] ?? 0;
  const parts = [`${WEEKDAYS[day]} ${hourLabel(hour)}`];
  if (cost > 0) parts.push(formatCost(cost));
  else if (tokens > 0) parts.push(`${formatTokens(tokens)} tokens`);
  if (minutes > 0) parts.push(formatMinutes(minutes));
  if (parts.length === 1) parts.push("Quiet");
  return parts.join(" · ");
}

/** The rows a dimension lists: Works are the Works themselves; Brain's sessions and those in no Work show under projects and kinds. */
export function dimensionRows(insight: Insight, dimension: InsightDimension): SpendRow[] {
  const rows = insight[dimension];
  return dimension === "works" ? rows.filter((row) => row.key !== BRAIN_KEY && row.key !== NONE_KEY) : rows;
}

/** A range has an insight worth drawing: some row has tokens, a cost or time. */
export function hasInsight(insight: Insight | undefined): insight is Insight {
  return Boolean(insight && (insight.projects.some((row) => row.tokens > 0 || row.cost > 0) || insight.time.agentMinutes > 0));
}
