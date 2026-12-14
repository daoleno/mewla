import type { WorkThreadItem } from "./thread";

/**
 * What a Work's page shows first while the judge has set no outcomes for it: each Worker's latest report (one each:
 * a Work that went to another Worker shows both, newest first), and the Workers that ended without one. Read from
 * the thread the daemon built; no text is parsed.
 */
export interface WorkResultView {
  reports: WorkThreadItem[];
  /** The newest report: what the page shows first. */
  latest?: WorkThreadItem;
  /** Every report before it, newest first (another Worker's, or the same Worker's earlier word): opened in place. */
  earlier: WorkThreadItem[];
  /** Workers that ended with nothing reported: their names. */
  silent: string[];
}

/** A Worker as the page's worker lines know it (core/work/workers.ts): its Session, its name, whether it still runs. */
export type ResultWorker = { sessionId: string; name: string; state: string };

const ENDED = new Set(["done", "failed", "ended"]);

export function workResult(thread: readonly WorkThreadItem[], workers: readonly ResultWorker[]): WorkResultView {
  const last = new Map<string, WorkThreadItem>();
  const all: WorkThreadItem[] = [];
  for (const item of thread) {
    if (item.kind !== "worker") continue;
    last.set(item.session_id || `item:${item.id}`, item);
    all.push(item);
  }
  const newest = (a: WorkThreadItem, b: WorkThreadItem) => (Date.parse(b.at) || 0) - (Date.parse(a.at) || 0);
  const reports = [...last.values()].sort(newest);
  const latest = reports[0];
  const earlier = all.filter((item) => item !== latest).sort(newest);
  const silent = workers.filter((w) => ENDED.has(w.state) && !last.has(w.sessionId)).map((w) => w.name);
  return { reports, latest, earlier, silent };
}

/**
 * What the page holds of a report, said when it is not the whole of it: only its first line was kept ("cut"), or the
 * page has its first 3,000 characters ("clipped"). Nothing is promised that was not kept.
 */
export function reportNote(item: WorkThreadItem | undefined): string | undefined {
  if (item?.cut) return "Only the first line of this report was kept.";
  if (item?.clipped) return "Shown up to 3,000 characters.";
  return undefined;
}

/** A report's state as the first screen says it: the Worker reported, which is not yet the Work delivered. */
export const REPORT_WORD: Record<string, string> = { done: "Reported", failed: "Failed", needs_input: "Asks Brain", uncertain: "Unclear" };
