/**
 * The Work Brain runs on one computer, as that computer's page lists it (one row per Worker Session there): which
 * Work each serves, where it stands, and where a tap goes. Pure: ui/computer/sessionWorks.ts feeds it the Workers,
 * Brain's current Work and what the computer answered `brain_session_works` (daemon docs/work-lifecycle.md).
 *
 * A Worker's own state is its executor's (its agent ran or ended); the Work's is Brain's (reviewing, done,
 * cancelled). The row says both apart and never reads a verdict out of a summary or a log.
 */
import type { Worker } from "../sessions/workers";
import { brainCurrentWorkLifecycle, type BrainWorkLifecyclePresentation } from "../work/surface";
import type { BrainCurrentWork, BrainWorkStatus } from "../work/types";

/** Where a Work stands, in the Work page's own words (core/work/surface.ts): "Ready", "Reviewing", "Done". */
export type WorkLabel = BrainWorkLifecyclePresentation["label"];

/** The Work a Session last took a prompt for, as the computer names it. */
export interface SessionWork {
  sessionId: string;
  workId: string;
  title: string;
  status: BrainWorkStatus;
  /** A result of it waits for Brain's review. */
  reviewing: boolean;
  /** Where it stands, as its own page says it. */
  label: WorkLabel;
  updatedAt?: number;
}

/** A Work the computer named (not current): its label from the fields it sent. */
function namedLabel(status: BrainWorkStatus, reviewing: boolean, asks: boolean, queued: boolean): WorkLabel {
  if (status === "cancelled") return "Cancelled";
  if (status === "done") return "Done";
  if (asks) return "Needs you";
  if (reviewing || status === "needs_input") return "Reviewing";
  if (queued) return "Ready";
  if (status === "waiting") return "Waiting";
  return "Working";
}

const STATUSES = new Set<BrainWorkStatus>(["open", "running", "waiting", "needs_input", "done", "cancelled"]);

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
    const status = STATUSES.has(r.status as BrainWorkStatus) ? (r.status as BrainWorkStatus) : "open";
    const at = typeof r.updated_at === "string" ? Date.parse(r.updated_at) : NaN;
    const reviewing = r.reviewing === true;
    out.push({ sessionId, workId, title: typeof r.title === "string" ? r.title.trim() : "", status, reviewing, label: namedLabel(status, reviewing, r.asks === true, r.review_queued === true), ...(Number.isFinite(at) ? { updatedAt: at } : {}) });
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
  const status = STATUSES.has(work.status) ? work.status : "open";
  const label = brainCurrentWorkLifecycle(work as BrainCurrentWork).label;
  return { sessionId, workId: work.work_id, title: (work.shown?.title || work.title || "").trim(), status, reviewing: work.attention_state === "reviewing", label };
}

/**
 * The name a Worker is listed under, without its own id on the end: Brain names some Workers after the id the
 * other computer gave them ("Harbor · Agent context (rw-0e20…)"), which says nothing to a person. Only that exact
 * id is taken off, never anything that looks like one.
 */
export function shownWorkerName(worker: Pick<Worker, "name" | "id" | "lent_id">): string {
  let name = (worker.name ?? "").trim();
  for (const id of [worker.id, worker.lent_id]) {
    if (id && name.endsWith(`(${id})`)) name = name.slice(0, -id.length - 2).trim();
  }
  return name || "Worker";
}

/** Where a row stands: what asks for the person first, then what runs, then what ended. */
export type WorkRowGroup = "needs" | "working" | "finished";
export type WorkRowTone = "attention" | "run" | "ok" | "failed" | "off";

export interface ComputerWorkRow {
  sessionId: string;
  title: string;
  group: WorkRowGroup;
  /** Where it stands, in a few words: "Working", "Agent finished · Brain is reviewing", "Done". */
  state: string;
  tone: WorkRowTone;
  /** While it runs: what its agent says it is doing, one line. Never a finished Worker's log. */
  doing?: string;
  /** The Work it serves, to open its page; absent when none is known (yet). */
  workId?: string;
  /** When it last changed (ms), newest first within a group. */
  at: number;
}

const live = (worker: Worker) => worker.status === "running" || worker.status === "blocked" || worker.status === "unknown";

/**
 * The person must answer something: its agent asks in its terminal (a prompt, an approval), or Brain asks about its
 * Work (its question: "Needs you"). A delegated Worker's own "blocked" or attention report, and a Worker's request
 * (needs_input), are Brain's to resolve (core/sessions/workers.ts, core/work/surface.ts): not the person's here.
 */
function asksPerson(worker: Worker, work: SessionWork | undefined): boolean {
  if (work?.label === "Needs you") return true;
  return live(worker) && Boolean(worker.needs_attention || worker.prompt || worker.approvals?.length);
}

/** One Worker's row. */
export function computerWorkRow(worker: Worker, work: SessionWork | undefined): ComputerWorkRow {
  const title = work?.title || shownWorkerName(worker);
  const at = Math.max(worker.updated_at ?? 0, work?.updatedAt ?? 0);
  const base = { sessionId: worker.id, title, at, ...(work ? { workId: work.workId } : {}) };
  if (asksPerson(worker, work)) {
    const state = work?.label === "Needs you" ? "Brain asks you" : "Its agent asks you";
    return { ...base, group: "needs", state, tone: "attention" };
  }
  if (live(worker)) {
    const doing = (worker.activity_summary || worker.summary || "").split("\n")[0]?.trim();
    const state = worker.status === "unknown" ? "Not heard from" : worker.status === "blocked" ? "Blocked · Brain is on it" : "Working";
    return { ...base, group: "working", state, tone: worker.status === "unknown" ? "off" : "run", ...(doing ? { doing } : {}) };
  }
  const agent = worker.status === "failed" ? "Agent failed" : "Agent finished";
  if (!work) return { ...base, group: "finished", state: agent, tone: worker.status === "failed" ? "failed" : "off" };
  // Done and Cancelled are the Work's end, whatever its agent did; until then both are said, the Work's in its page's word.
  const ended = work.label === "Done" || work.label === "Cancelled";
  const state = ended ? work.label : `${agent} · ${work.label}`;
  const tone: WorkRowTone = work.label === "Done" ? "ok" : work.label === "Failed" || worker.status === "failed" ? "failed" : "off";
  return { ...base, group: "finished", state, tone };
}

/** The rows of a computer's Work, grouped, each group newest first. */
export function computerWorkRows(workers: readonly Worker[], workOf: (sessionId: string) => SessionWork | undefined): Record<WorkRowGroup, ComputerWorkRow[]> {
  const groups: Record<WorkRowGroup, ComputerWorkRow[]> = { needs: [], working: [], finished: [] };
  for (const worker of workers) {
    const row = computerWorkRow(worker, workOf(worker.id));
    groups[row.group].push(row);
  }
  for (const rows of Object.values(groups)) rows.sort((a, b) => b.at - a.at);
  return groups;
}

/**
 * Where a tap on a Worker's row goes: its Work's page when the Work is known; else, its Session (its terminal, the
 * only record there is), saying why; never a guess at a Work.
 */
export type WorkerDestination =
  | { kind: "work"; workId: string }
  | { kind: "session"; sessionId: string; why: "no_work" | "old_computer" };

export function workerDestination(sessionId: string, work: SessionWork | undefined, lookup: "found" | "none" | "unsupported"): WorkerDestination {
  if (work) return { kind: "work", workId: work.workId };
  return { kind: "session", sessionId, why: lookup === "unsupported" ? "old_computer" : "no_work" };
}
