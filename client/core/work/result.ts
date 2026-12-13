import type { WorkThreadItem } from "./thread";

/**
 * What a Work's page shows first while the judge has set no outcomes for it: each Worker's latest report (one each:
 * a Work that went to another Worker shows both, newest first), and the Workers that ended without one. Read from
 * the thread the daemon built; no text is parsed.
 */
export interface WorkResultView {
  reports: WorkThreadItem[];
  /** Workers that ended with nothing reported: their names. */
  silent: string[];
}

/** A Worker as the page's worker lines know it (core/work/workers.ts): its Session, its name, whether it still runs. */
export type ResultWorker = { sessionId: string; name: string; state: string };

const ENDED = new Set(["done", "failed", "ended"]);

export function workResult(thread: readonly WorkThreadItem[], workers: readonly ResultWorker[]): WorkResultView {
  const last = new Map<string, WorkThreadItem>();
  for (const item of thread) {
    if (item.kind !== "worker") continue;
    last.set(item.session_id || `item:${item.id}`, item);
  }
  const reports = [...last.values()].sort((a, b) => (Date.parse(b.at) || 0) - (Date.parse(a.at) || 0));
  const silent = workers.filter((w) => ENDED.has(w.state) && !last.has(w.sessionId)).map((w) => w.name);
  return { reports, silent };
}

/** A report's state as the first screen says it: the Worker reported, which is not yet the Work delivered. */
export const REPORT_WORD: Record<string, string> = { done: "Reported", failed: "Failed", needs_input: "Asks Brain", uncertain: "Unclear" };
