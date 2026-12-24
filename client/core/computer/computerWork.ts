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
  /** The Session ran on this computer, whose person took back the yes of the one that started it: it may run on there. */
  refusedBy?: string;
}

/** What is said of a Session whose computer took back the yes. */
export const refusedLine = (computer: string) => `${computer} no longer lets this computer use it. What ran there may run on.`;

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
    out.push({ sessionId, workId, title: typeof r.title === "string" ? r.title.trim() : "", status, reviewing, label: namedLabel(status, reviewing, r.asks === true, r.review_queued === true), ...(Number.isFinite(at) ? { updatedAt: at } : {}),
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

/**
 * Where a row stands, as the person reads it: what asks them first, then what runs, then the results that came back
 * and wait on a review (a Worker reported; the Work is not passed until it is accepted), then what failed, then what
 * ended (Done, Cancelled, or no Work), kept as history behind one row.
 */
export type WorkRowGroup = "needs" | "working" | "back" | "failed" | "finished";
export type WorkRowTone = "attention" | "run" | "ok" | "failed" | "off";

export interface ComputerWorkRow {
  sessionId: string;
  title: string;
  group: WorkRowGroup;
  /** Where it stands, in a few words: the Work's state first, its agent's after ("Reviewing · agent finished"). */
  state: string;
  tone: WorkRowTone;
  /** While it runs: what its agent says it is doing, one line. Never a finished Worker's log. */
  doing?: string;
  /** The Work it serves, to open its page; absent when none is known (yet). */
  workId?: string;
  /** Who asks the person: Brain (its question, on the Work's page) or its agent (a prompt or an approval, in its terminal). */
  asks?: "brain" | "agent";
  /** Its agent still runs (or has not been heard from): its terminal has something to show. */
  live: boolean;
  /** It runs on another computer than the one in use: once it ended, its terminal is gone from here. */
  remote: boolean;
  /** When it last changed (ms), newest first within a group. */
  at: number;
  /** How many of this computer's Workers served its Work (one row per Work): 1 unless the Work was tried again. */
  attempts: number;
}

const live = (worker: Worker) => worker.status === "running" || worker.status === "blocked" || worker.status === "unknown";

/**
 * Who must answer something: Brain asks about its Work (its question: "Needs you"), or its agent asks in its
 * terminal (a prompt, an approval). A delegated Worker's own "blocked" or attention report, and a Worker's request
 * (needs_input), are Brain's to resolve (core/sessions/workers.ts, core/work/surface.ts): not the person's here.
 */
function asksPerson(worker: Worker, work: SessionWork | undefined): "brain" | "agent" | undefined {
  if (work?.label === "Needs you") return "brain";
  if (live(worker) && Boolean(worker.needs_attention || worker.prompt || worker.approvals?.length)) return "agent";
  return undefined;
}

/**
 * One Worker's row. `work` is the Work it serves; `null` when the computer said it serves none, `undefined` while
 * that is not known (not asked yet, the ask failed): then the row says only its agent's state, never "no Work".
 */
export function computerWorkRow(worker: Worker, work: SessionWork | null | undefined): ComputerWorkRow {
  const title = work?.title || shownWorkerName(worker);
  const at = Math.max(worker.updated_at ?? 0, work?.updatedAt ?? 0);
  const base = { sessionId: worker.id, title, at, live: live(worker), remote: Boolean(worker.computer), attempts: 1, ...(work ? { workId: work.workId } : {}) };
  const asks = asksPerson(worker, work ?? undefined);
  if (asks) return { ...base, group: "needs", state: asks === "brain" ? "Brain asks you" : "Its agent asks you", tone: "attention", asks };
  if (live(worker)) {
    const doing = (worker.activity_summary || worker.summary || "").split("\n")[0]?.trim();
    const state = worker.status === "unknown" ? "Not heard from" : worker.status === "blocked" ? "Blocked · Brain is on it" : "Working";
    return { ...base, group: "working", state, tone: worker.status === "unknown" ? "off" : "run", ...(doing ? { doing } : {}) };
  }
  const failed = worker.status === "failed";
  // What its agent did, said apart from the Work's verdict (an agent that finished is not the Work passed).
  const agent = failed ? "agent failed" : "agent finished";
  if (!work) {
    const state = failed ? (work === null ? "Agent failed · no Work" : "Agent failed") : work === null ? "Ended · no Work" : "Agent finished";
    return { ...base, group: failed ? "failed" : "finished", state, tone: failed ? "failed" : "off" };
  }
  if (work.label === "Done" || work.label === "Cancelled") {
    // The Work's end is what counts; a failed agent on the way is said after it.
    return { ...base, group: "finished", state: failed ? `${work.label} · ${agent}` : work.label, tone: work.label === "Done" ? "ok" : "off" };
  }
  if (work.label === "Failed") return { ...base, group: "failed", state: `Failed · ${agent}`, tone: "failed" };
  return { ...base, group: "back", state: `${work.label} · ${agent}`, tone: failed ? "failed" : "off" };
}

const URGENCY: Record<WorkRowGroup, number> = { needs: 0, working: 1, back: 2, failed: 3, finished: 4 };

/**
 * The rows of a computer's Work, grouped, each group newest first: one row per Work (by its id), however many of its
 * Workers ran here. The row is its most pressing Worker's (one that asks, then one that runs, else the newest), with
 * how many tried; each attempt and why one failed are on the Work's page. A Worker with no Work known is its own row.
 */
export function computerWorkRows(workers: readonly Worker[], workOf: (sessionId: string) => SessionWork | null | undefined): Record<WorkRowGroup, ComputerWorkRow[]> {
  const groups: Record<WorkRowGroup, ComputerWorkRow[]> = { needs: [], working: [], back: [], failed: [], finished: [] };
  const byWork = new Map<string, ComputerWorkRow[]>();
  const alone: ComputerWorkRow[] = [];
  for (const worker of workers) {
    const row = computerWorkRow(worker, workOf(worker.id));
    if (!row.workId) alone.push(row);
    else byWork.set(row.workId, [...(byWork.get(row.workId) ?? []), row]);
  }
  for (const rows of byWork.values()) {
    const lead = [...rows].sort((a, b) => URGENCY[a.group] - URGENCY[b.group] || b.at - a.at)[0]!;
    const at = Math.max(...rows.map((r) => r.at));
    alone.push(rows.length === 1 ? lead : { ...lead, at, attempts: rows.length, state: `${lead.state} · ${rows.length} attempts` });
  }
  for (const row of alone) groups[row.group].push(row);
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
