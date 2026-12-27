/**
 * The Work Brain runs on computers, as the app needs it: how much of it runs on one computer (its row and its page say
 * so), and which Work a Worker Session serves (its Session's page opens it). Pure: ui/computer/sessionWorks.ts feeds it
 * Brain's current Work and what the computer answered `brain_session_works` (daemon docs/work-lifecycle.md).
 */
import type { Worker } from "../sessions/workers";
import { brainCurrentWorkLifecycle } from "../work/surface";
import type { BrainCurrentWork } from "../work/types";
import type { ComputerEntry } from "./reach";

/** The Work a Session last took a prompt for, as the computer names it. */
export interface SessionWork {
  sessionId: string;
  workId: string;
  title: string;
  /** Brain asks the person about it. */
  asks: boolean;
  /** The Session ran on this computer, whose person took back the yes of the one that started it: it may run on there. */
  refusedBy?: string;
}

/** What is said of a Session whose computer took back the yes. */
export const refusedLine = (computer: string) => `${computer} no longer lets this computer use it. What ran there may run on.`;

/** A `brain_session_works` reply's rows; one it cannot read is skipped. */
export function decodeSessionWorks(frame: Record<string, unknown>): SessionWork[] {
  const rows = Array.isArray(frame.works) ? frame.works : [];
  const out: SessionWork[] = [];
  for (const raw of rows) {
    if (!raw || typeof raw !== "object") continue;
    const r = raw as Record<string, unknown>;
    const sessionId = typeof r.session_id === "string" ? r.session_id.trim() : "";
    const workId = typeof r.work_id === "string" ? r.work_id.trim() : "";
    if (!sessionId || !workId) continue;
    const ended = r.status === "done" || r.status === "cancelled";
    out.push({ sessionId, workId, title: typeof r.title === "string" ? r.title.trim() : "", asks: !ended && r.asks === true,
      ...(typeof r.refused_by === "string" && r.refused_by.trim() ? { refusedBy: r.refused_by.trim() } : {}) });
  }
  return out;
}

/** Brain's current Work as the snapshot carries it (the fields read here). */
export type CurrentWorkRef = Pick<BrainCurrentWork, "work_id" | "title" | "status" | "attempt_session_id" | "attention_state" | "progress_mode" | "question" | "shown" | "worker_sessions">;

/**
 * The Work a Session serves by Brain's current Work alone: the Work whose Attempt it is, else one it joined. A
 * finished Work leaves current_work; the computer's answer names that one.
 */
export function currentWorkOf(current: readonly CurrentWorkRef[], sessionId: string): SessionWork | undefined {
  const work = current.find((w) => w.attempt_session_id === sessionId) ?? current.find((w) => w.worker_sessions?.some((s) => s.session_id === sessionId));
  if (!work?.work_id) return undefined;
  const asks = brainCurrentWorkLifecycle(work as BrainCurrentWork).label === "Needs you";
  return { sessionId, workId: work.work_id, title: (work.shown?.title || work.title || "").trim(), asks };
}

/**
 * The Workers that are a computer's: this computer's Brain's Workers that run there (by its daemon id), or for the
 * computer in use, the delegated Workers that run on it.
 */
export function workersOn(all: readonly Worker[], entry: Pick<ComputerEntry, "reach" | "key">): Worker[] {
  return entry.reach === "current"
    ? all.filter((w) => w.delegated && !w.computer && !w.lent_to)
    : all.filter((w) => w.computer_id?.toLowerCase() === entry.key);
}

const live = (worker: Worker) => worker.status === "running" || worker.status === "blocked" || worker.status === "unknown";

/**
 * What Brain has on a computer, one per Work however many of its Workers are there (a Worker with no Work known is one
 * of its own): how many ask the person, and how many run without asking.
 *
 * The person is asked by Brain about the Work (its question), or by the agent in its terminal (a prompt, an approval).
 * A delegated Worker's own "blocked" or attention report, and a Worker's request (needs_input), are Brain's to resolve
 * (core/sessions/workers.ts, core/work/surface.ts): not the person's here.
 */
export function computerWorkCounts(workers: readonly Worker[], workOf: (sessionId: string) => SessionWork | undefined): { needs: number; working: number } {
  const needs = new Set<string>();
  const working = new Set<string>();
  for (const worker of workers) {
    const work = workOf(worker.id);
    const key = work?.workId ?? worker.id;
    if (work?.asks || (live(worker) && Boolean(worker.needs_attention || worker.prompt || worker.approvals?.length))) needs.add(key);
    else if (live(worker)) working.add(key);
  }
  return { needs: needs.size, working: [...working].filter((key) => !needs.has(key)).length };
}
