import {
  isOfficialCodexSubscription,
} from "./codexSubscriptionStats";

// ── Wire payload contract (mirrors daemon/stats/types.go and the daemon
// get_stats handler) ─────────────────────────────────────────

export interface StatsPayload {
  ranges: Record<string, RangeData>;
  pricing?: PricingStatus;
  codexSubscription?: CodexSubscriptionUsage;
  serverId?: string;
  serverUrl?: string;
  daemonId?: string;
  daemonPublicKey?: string;
}

export interface CodexUsageWindow {
  name: "primary" | "secondary" | string;
  usedPercent: number;
  windowMinutes?: number;
  resetsAt?: string;
}

export interface StatsView {
  ranges: Record<string, RangeData>;
  pricing?: PricingStatus;
  codexSubscriptions: CodexSubscriptionUsage[];
}

export interface PricingStatus {
  basis: string;
  source: string;
  updatedAt?: string;
  stale: boolean;
  lastError?: string;
}

export interface CodexSubscriptionUsage {
  authKind: "official" | "api_key" | "absent" | "unknown";
  state: "available" | "unavailable";
  plan?: string;
  windows?: CodexUsageWindow[];
  fetchedAt?: string;
  stale?: boolean;
  serverLabel?: string;
}

export type CostProvenance = "reported" | "estimated" | "mixed" | "unknown";

interface CostBreakdown {
  costReported?: number;
  costEstimated?: number;
  costProvenance?: CostProvenance;
}

export interface DayCell extends CostBreakdown {
  date: string;
  totalTokens: number;
  totalTokensKnown?: boolean;
  inputTokens: number;
  outputTokens: number;
  reasoningTokens: number;
  cacheRead: number;
  cacheCreate: number;
  tokenBreakdownKnown?: boolean;
  cost: number;
  costKnown?: boolean;
  sessions: number;
}

export interface ModelStat extends CostBreakdown {
  provider?: string;
  id?: string;
  reportedCost?: number;
  estimatedCost?: number;
  estimateSource?: string;
  referenceProvider?: string;
  pricingUpdatedAt?: string;
  unpricedReason?: "missing_model" | "missing_rate" | "insufficient_context" | "missing_usage" | "plan";
  name: string;
  totalTokens: number;
  totalTokensKnown?: boolean;
  inputTokens: number;
  outputTokens: number;
  reasoningTokens: number;
  cacheRead: number;
  cacheCreate: number;
  tokenBreakdownKnown?: boolean;
  cost: number;
  costKnown?: boolean;
  sessions: number;
}

export interface ProjectStat extends CostBreakdown {
  name: string;
  totalTokens: number;
  totalTokensKnown?: boolean;
  inputTokens: number;
  outputTokens: number;
  reasoningTokens: number;
  cacheRead: number;
  cacheCreate: number;
  tokenBreakdownKnown?: boolean;
  cost: number;
  costKnown?: boolean;
  sessions: number;
}

export interface SkillStat {
  name: string;
  calls: number;
  projects: string[];
}

export interface ToolStat {
  name: string;
  calls: number;
}

/** One slice of a range (daemon/stats/insight.go SpendRow): a Work, a project, a kind of work, an agent or a computer. */
export interface SpendRow {
  key: string;
  name: string;
  project?: string;
  kind?: string;
  agent?: string;
  cost: number;
  costKnown: boolean;
  tokens: number;
  agentMinutes: number;
  sessions: number;
  works?: number;
}

/** Where a range's time and tokens went. Absent from a daemon older than 0.4.56. */
export interface Insight {
  works: SpendRow[];
  workCount: number;
  projects: SpendRow[];
  kinds: SpendRow[];
  agents: SpendRow[];
  computers: SpendRow[];
  /** By weekday (Monday first) and local hour. */
  heat: { cost: number[][]; tokens: number[][]; minutes: number[][] };
  time: { agentMinutes: number; wallMinutes: number; personMinutes: number; personMessages: number };
}

export interface RangeData extends CostBreakdown {
  cost: number;
  costKnown?: boolean;
  totalTokens: number;
  totalTokensKnown?: boolean;
  inputTokens: number;
  outputTokens: number;
  reasoningTokens: number;
  cacheRead: number;
  cacheCreate: number;
  tokenBreakdownKnown?: boolean;
  sessions: number;
  models: ModelStat[];
  projects: ProjectStat[];
  skills: SkillStat[];
  tools: ToolStat[];
  days: DayCell[];
  insight?: Insight;
}

// Current-server snapshot normalization. Totals remain daemon-owned.

export const EMPTY_RANGE: RangeData = {
  cost: 0, costKnown: true, totalTokens: 0, totalTokensKnown: true, inputTokens: 0, outputTokens: 0,
  reasoningTokens: 0, cacheRead: 0, cacheCreate: 0, tokenBreakdownKnown: true,
  sessions: 0, models: [], projects: [], skills: [], tools: [], days: [],
};

export function isCostKnown(item: { costKnown?: boolean }): boolean {
  return item.costKnown !== false;
}

export function isTotalTokensKnown(item: { totalTokensKnown?: boolean }): boolean {
  return item.totalTokensKnown !== false;
}

export function normalizeStatsPayload(payload: StatsPayload | null | undefined): StatsView | null {
  if (!payload || !payload.ranges || typeof payload.ranges !== "object" || Array.isArray(payload.ranges)) return null;
  const ranges: Record<string, RangeData> = {};
  for (const [key, range] of Object.entries(payload.ranges)) {
    if (!range || typeof range !== "object") continue;
    ranges[key] = {
      ...range,
      models: Array.isArray(range.models) ? range.models.map(row => ({ ...row })) : [],
      projects: Array.isArray(range.projects) ? range.projects.map(row => ({ ...row })) : [],
      skills: Array.isArray(range.skills) ? range.skills.map(row => ({ ...row, projects: Array.isArray(row.projects) ? [...row.projects] : [] })) : [],
      tools: Array.isArray(range.tools) ? range.tools.map(row => ({ ...row })) : [],
      days: Array.isArray(range.days) ? range.days.map(row => ({ ...row })) : [],
      insight: normalizeInsight(range.insight),
    };
  }
  const subscription = payload.codexSubscription;
  return {
    ranges,
    pricing: payload.pricing ? { ...payload.pricing } : undefined,
    codexSubscriptions: isOfficialCodexSubscription(subscription) ? [{
      ...subscription!,
      windows: Array.isArray(subscription!.windows) ? subscription!.windows.map(window => ({ ...window })) : undefined,
      serverLabel: payload.serverId ?? payload.serverUrl,
    }] : [],
  };
}

const rowsOf = (rows: unknown): SpendRow[] => (Array.isArray(rows) ? rows.filter((row) => row && typeof row === "object").map((row) => ({ ...row })) : []);
const gridOf = (grid: unknown): number[][] =>
  Array.from({ length: 7 }, (_, d) => Array.from({ length: 24 }, (_, h) => Number((Array.isArray(grid) && Array.isArray(grid[d]) ? grid[d][h] : 0) ?? 0) || 0));

/** A range's insight with every list and grid in place, or undefined when the daemon sent none. */
export function normalizeInsight(insight: Insight | undefined | null): Insight | undefined {
  if (!insight || typeof insight !== "object") return undefined;
  const time = insight.time ?? { agentMinutes: 0, wallMinutes: 0, personMinutes: 0, personMessages: 0 };
  return {
    works: rowsOf(insight.works),
    workCount: Number(insight.workCount) || 0,
    projects: rowsOf(insight.projects),
    kinds: rowsOf(insight.kinds),
    agents: rowsOf(insight.agents),
    computers: rowsOf(insight.computers),
    heat: { cost: gridOf(insight.heat?.cost), tokens: gridOf(insight.heat?.tokens), minutes: gridOf(insight.heat?.minutes) },
    time: { agentMinutes: time.agentMinutes || 0, wallMinutes: time.wallMinutes || 0, personMinutes: time.personMinutes || 0, personMessages: time.personMessages || 0 },
  };
}

// hasRangeStats reports whether a range carries any observed usage, the
// condition for rendering the model-usage section.
export function hasRangeStats(data?: RangeData | null): boolean {
  if (!data) return false;
  return data.sessions > 0 ||
    data.cost > 0 ||
    data.totalTokens > 0 ||
    (data.models?.length ?? 0) > 0 ||
    (data.projects?.length ?? 0) > 0 ||
    (data.skills?.length ?? 0) > 0 ||
    (data.tools?.length ?? 0) > 0 ||
    (data.days?.length ?? 0) > 0;
}
