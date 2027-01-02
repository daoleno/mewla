/**
 * Brain's Work as `brain_snapshot` carries it (daemon brain/lifecycle.go CurrentWork):
 * what Brain is doing for you, each with where it stands. Not the Calendar's items, and
 * not the Markdown Work files (`workItems.ts`).
 */
import type { BrainWorkProgress } from "./judgedProgress";
import type { HandedMessage } from "../sessions/workers";
import type { WorkDeliverable, WorkThreadItem } from "./thread";
export type BrainWorkStatus =
  | "open"
  | "running"
  | "waiting"
  | "needs_input"
  | "done"
  | "cancelled";

export type BrainWorkWake = {
  kind: "session_terminal" | "calendar_result" | "user_input" | "named" | "due_retry";
  until?: string;
  next_attempt_at?: string;
  ref: string;
};

export type BrainWorkProgressMode = "owned" | "waiting" | "ready";

export type BrainSessionFinalization = {
  session_id: string;
  delegated: boolean;
  state: "pending" | "failed" | "complete" | "skipped";
  attempts?: number;
  last_error?: string;
  updated_at: string;
};

export type BrainWorkAttentionState = "queued" | "reserved" | "reviewing";

/** A Worker Session that joined a Work (daemon WIRE §1): oldest first, live or finished. */
/** waiting: held with nothing running (its agent waits for its provider); never the running dot. */
export type WorkWorkerState = "running" | "waiting" | "blocked" | "done" | "failed" | "ended";

export type WorkWorkerSession = {
  session_id: string;
  /** What it was called when it joined, or its live name; absent when never recorded. */
  name?: string;
  executor_id?: string;
  provider?: string;
  state: WorkWorkerState;
  /** Live: what it does now; finished: its result line. */
  summary?: string;
  /** Live only: the Worker's reported phase. */
  phase?: string;
  /** Its newest prompt is not read yet ("waiting"), or never was ("not_sent", with state "ended"). */
  handed?: HandedMessage;
  /** Open and working on this Work. */
  live: boolean;
  joined_at: string;
  ended_at?: string;
  updated_at: string;
};

/** A Work result's next step (daemon WIRE §4): what the result truthfully offers. */
export type ResultAction =
  | { kind: "pull_request"; url: string }
  | { kind: "git_review"; session_id: string; cwd: string }
  /** A file of the Worker's project, `path` relative to `cwd`. */
  | { kind: "file"; session_id: string; cwd: string; path: string }
  /** Brain's workspace, relative to it. */
  | { kind: "brain_file"; path: string }
  | { kind: "brain_folder"; path: string };

/**
 * How a Work reads in the person's list, written by the progress judge in the person's language (daemon
 * brain/shown.go): a short name for the outcome, where it stands, what comes next, its project. A field the person
 * set (`by_person`) is theirs: the judge never writes it again. Absent before the first judgment.
 */
export type BrainWorkShown = {
  title?: string;
  line?: string;
  /** The same in a few words, for the end of a row ("Drafting"). */
  state?: string;
  next?: string;
  project?: string;
  /** What sort of work it is, for Stats (daemon brain/kind_judge.go WorkKinds): named once by the model, or by the person. */
  kind?: string;
  /** Brain's open question, short for one row ("14-day or 7-day trial?"), and the question it shortens (`ask_of`). */
  ask?: string;
  ask_of?: string;
  judged_at?: string;
  /** When what a person sees (title, line or project) last changed. */
  changed_at?: string;
  by_person?: ("title" | "project" | "kind")[];
  /** Where the Work stood when the line was written: "done" says how it ended. */
  status?: "active" | "waiting" | "done";
  /** From a computer before things: the Work the person merged this one into. */
  merged_into?: string;
  /** Detail only: the person's own messages that asked for it, oldest first. */
  asked?: { seq: number; at: string; text: string }[];
  /** Detail only: each line the row read, with when, oldest first. */
  so_far?: { at: string; text: string }[];
  /** Detail only: one step per round of a Worker, the judge's plain line for it, oldest first (daemon brain/shown.go ShownStep). */
  steps?: { at: string; kind: string; text: string; note?: string; session_id?: string }[];
};

/** `brain_work_detail`'s Work: one Work's page, current or closed. */
export type BrainWorkDetail = {
  work_id: string;
  revision: number;
  title: string;
  /** The Work's brief, whole (only the detail carries it); daemons before it omit it. */
  objective?: string;
  status: BrainWorkStatus;
  created_at: string;
  updated_at: string;
  worker_sessions: WorkWorkerSession[];
  /** Its newest result's next steps. */
  result_actions?: ResultAction[];
  /** The judged progress and its outcomes while it is open (`judgedProgress.ts`); none before a judgment. */
  progress?: BrainWorkProgress;
  shown?: BrainWorkShown;
  /** The Work as one thread, oldest first (`thread.ts`); daemons before it omit it. */
  thread?: WorkThreadItem[];
  /** How many older thread items the daemon left out. */
  thread_earlier?: number;
  /** What the Work produced, newest first. */
  deliverables?: WorkDeliverable[];
};

export type BrainCurrentWork = {
  work_id: string;
  revision: number;
  title: string;
  status: BrainWorkStatus;
  progress_mode?: BrainWorkProgressMode;
  attempt_session_id?: string;
  attempt_delegated?: boolean;
  wait_for?: string;
  wake?: BrainWorkWake;
  attention_state?: BrainWorkAttentionState;
  review_delivery?: { exhausted: boolean; last_failed_at: string; retry_at?: string };
  session_finalizations?: BrainSessionFinalization[];
  unread_result: boolean;
  /** One line about the newest outcome; daemons before 0.2.1 omit it. */
  summary?: string;
  updated_at?: string;
  /** What Brain asks you about this Work, with one-tap answers. */
  question?: string;
  choices?: string[];
  /** The choice Brain recommends, one of `choices` (WIRE §10): its button is tagged "Brain's pick". */
  recommended?: string;
  /** When the Work started waiting on a decision; never moves while it waits. */
  attention_since?: string;
  /** The open review's reason, e.g. "turn_lost" for an unknown outcome. */
  attention_reason?: string;
  /** Hidden from Needs you until then; the app compares the time. */
  snoozed_until?: string;
  /** Your newest decision on it, until a newer result comes back. */
  user_action?: BrainWorkUserAction;
  /** The schedule and run a Calendar occurrence's Work came from. */
  calendar?: BrainWorkCalendarRef;
  /** Every Worker Session that joined it; absent until one has. */
  worker_sessions?: WorkWorkerSession[];
  /** The judged progress while it is open (`judgedProgress.ts`); none before a judgment. */
  progress?: BrainWorkProgress;
  shown?: BrainWorkShown;
};

export type BrainWorkCalendarRef = { item_id: string; run_id: string };

/**
 * Unfinished Work outside current_work: no Worker has it yet, or it waits on
 * something that is not live. The Work rail lists it with its state.
 */
export type BrainOpenWork = {
  work_id: string;
  title: string;
  status: BrainWorkStatus;
  progress_mode?: BrainWorkProgressMode;
  wait_for?: string;
  wake?: BrainWorkWake;
  updated_at?: string;
  calendar?: BrainWorkCalendarRef;
  worker_sessions?: WorkWorkerSession[];
  progress?: BrainWorkProgress;
  shown?: BrainWorkShown;
};

export type BrainWorkUserActionKind = "reply" | "close" | "dismiss" | "stop" | "snooze";

export type BrainWorkUserAction = {
  kind: "reply" | "close" | "snooze";
  text?: string;
  at: string;
  /** For a reply: Brain's admission ("accepted", "uncertain"). */
  admission?: string;
};

export type { BrainWorkerRef } from "../brain";
