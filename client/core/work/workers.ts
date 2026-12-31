/**
 * The Workers of a Work (SPEC §1.2 Work card, §11 Work detail; daemon WIRE §1): every Session that
 * joined it, oldest first. A live one reads its Session as the list has it now (state, what it does,
 * its phase); a finished one, the snapshot's row.
 */
import { elapsedShort, readableSummary, sleepingLine } from "../sessions/activity";
import type { TrayRow } from "../tray/model";
import { listTime, sessionRowModel, withoutSessionId } from "../sessions/listRow";
import type { TerminalFlavor } from "../sessions/terminalFlavor";
import { agentKindFromProvider, typeLabel, workerWhere, type AgentKind, type WorkerWhere } from "../sessions/workerPresentation";
import type { HandedMessage, Worker } from "../sessions/workers";
import { HANDED_WORD } from "../sessions/workerStatusPresentation";
import { projectName } from "./surface";
import type { WorkWorkerSession, WorkWorkerState } from "./types";

export interface WorkWorkerLine {
  sessionId: string;
  /** Its name, else its executor, else "Worker". */
  name: string;
  agent: AgentKind;
  flavor: TerminalFlavor;
  /** "Claude Code": the row's title when the Worker has no name of its own. */
  agentLabel: string;
  state: WorkWorkerState;
  /** What it does now, or its result line. */
  summary: string;
  /** A state the row must say in words: "Needs you", "Failed", "Ended"; none while it runs or once it is done. */
  stateLabel?: string;
  /** Its agent stopped without reading its newest prompt: its end says so where another's says when it finished. */
  notSent?: boolean;
  /** "live" while it works; else when it finished. */
  time: string;
  /** When its current turn began (ms), else when it joined the Work: a live row's end says how long it has worked. */
  since?: number;
  /** The line pushes its Session: a live one, or once it ended and left the list, its conversation. */
  openable: boolean;
  /** Its Session is in the computer's list now; else it ended (`noteEndedSession` before opening it). */
  listed: boolean;
  /** The agent it ran ("claude"), which its ended conversation is read by. */
  provider?: string;
  /** Its Session's project ("perpetuo"), while the list has the Session. */
  project?: string;
  /** "on Mac": the other computer it runs on; with "· not heard from since 14:02" while that computer is away. */
  computer?: string;
  /** That computer, for the computer mark (its card, its row). */
  where?: WorkerWhere;
}

/** The card shows this many; the rest are "N more". */
export const WORK_CARD_WORKERS = 3;

const STATE_LABEL: Partial<Record<WorkWorkerState, string>> = { blocked: "Needs you", failed: "Failed", ended: "Ended" };

const LIVE_STATE: Partial<Record<Worker["status"], WorkWorkerState>> = { running: "running", blocked: "blocked", done: "done", failed: "failed" };

/** A prompt its agent has not read yet waits; one it stopped without is not the last turn's "done". */
const handedState = (handed: HandedMessage): WorkWorkerState => (handed === "waiting" ? "waiting" : "ended");

/**
 * A live Worker's state. Blocked needs you only on what Brain cannot answer, a prompt or an approval on its
 * terminal; blocked on its own report (`--attention user_input`) it waits on Brain, so it still works for the
 * Work (owner 2026-11-13, shot 11).
 */
function liveState(session: Worker): WorkWorkerState | undefined {
  // Started again with nothing running for its task: it waits on Brain, but it does not work.
  if (session.status === "blocked" && session.relaunch?.state === "stopped") return "blocked";
  // Held for its provider: nothing runs, and nothing is asked of the person.
  if (session.relaunch?.state === "waiting") return "waiting";
  if (!session.relaunch && session.handed) return handedState(session.handed);
  if (session.status === "blocked" && session.delegated && !session.prompt && !session.approvals?.length) return "running";
  return LIVE_STATE[session.status];
}

/**
 * A Worker's state with no Session in the list to read: blocked needs you only on a request the list shows, so
 * without one it waits on Brain while it is live, and has ended once it is not.
 */
function unfollowedState(row: WorkWorkerSession): WorkWorkerState {
  if (row.handed) return handedState(row.handed);
  if (row.state !== "blocked") return row.state;
  return row.live ? "running" : "ended";
}

/**
 * A Worker's name without the Session id the daemon appends ("Hello writer (mh-17b3…)" → "Hello writer"):
 * the id is no name to show. Only that exact suffix goes; "Fix (macOS)" stays as it is.
 */
export function workerName(name: string | undefined): string {
  return withoutSessionId(name);
}

export function workWorkerLines(rows: readonly WorkWorkerSession[] | undefined, sessions: ReadonlyMap<string, Worker>, now = new Date()): WorkWorkerLine[] {
  return (rows ?? []).map((row) => {
    const session = sessions.get(row.session_id);
    const model = session ? sessionRowModel(session) : null;
    const following = row.live && session;
    const state = following ? liveState(session) ?? row.state : unfollowedState(row);
    const working = state === "running";
    // What it reported (a live Session's summary only once it reported progress: before, it is the daemon
    // reading the screen); the terminal's footer ("⏵⏵ bypass permissions on…") is never a summary.
    const reported = following && Boolean(session.phase?.trim() || session.event_kind?.trim());
    // Its agent ended and was started again, or not: that, while it is the news.
    const relaunch = following ? session.relaunch : undefined;
    const notSent = !relaunch && (following ? session.handed : row.handed) === "not_sent";
    const summary = relaunch?.line || (following ? sleepingLine(session) : "") || (reported ? readableSummary(session.summary) : "") || readableSummary(row.summary);
    const joined = Date.parse(row.joined_at);
    // A working Session's time counts from its current turn (SPEC §11 Elapsed time), as its tray row and Working line do.
    const turn = following && working && session.running_since ? session.running_since : NaN;
    const at = Date.parse(working ? row.updated_at : row.ended_at ?? row.updated_at);
    const agent = model?.kind ?? agentKindFromProvider(row.provider);
    const flavor = model?.flavor ?? "shell";
    return {
      sessionId: row.session_id,
      name: withoutSessionId(row.name) || model?.title || row.executor_id || "Worker",
      agent,
      flavor,
      agentLabel: typeLabel(agent, flavor),
      state,
      summary,
      // "Stopped after 3 restarts" says it failed.
      stateLabel: relaunch ? undefined : notSent ? HANDED_WORD.not_sent : STATE_LABEL[state],
      notSent: notSent || undefined,
      time: working ? "live" : listTime(Number.isFinite(at) ? at : undefined, now),
      since: Number.isFinite(turn) ? turn : Number.isFinite(joined) ? joined : undefined,
      openable: Boolean(row.session_id),
      listed: Boolean(session),
      provider: session?.provider || row.provider || undefined,
      project: projectName(session?.cwd) || undefined,
      computer: computerLine(session, now),
      where: workerWhere(session),
    };
  });
}

/** Whether two lists of a Work's worker lines say the same: a card made anew for an equal list draws nothing new. */
export function sameWorkWorkerLines(a: readonly WorkWorkerLine[], b: readonly WorkWorkerLine[]): boolean {
  if (a === b) return true;
  if (a.length !== b.length) return false;
  return a.every((line, index) => {
    const other = b[index]!;
    const keys = Object.keys(line) as (keyof WorkWorkerLine)[];
    return keys.length === Object.keys(other).length && keys.every((key) => line[key] === other[key]);
  });
}

/** The Sessions that work for a Work now: the tray shows the Work's row, not theirs. */
export function liveWorkerIds(rows: readonly WorkWorkerSession[] | undefined): string[] {
  return (rows ?? []).filter((row) => row.live).map((row) => row.session_id);
}

/**
 * The project a Work is about, for Work detail's eyebrow (SPEC §11 "Work · {project}"): its live Session's,
 * else the first of its Workers whose Session the list has; none when nothing says.
 */
export function workProject(slipProject: string | undefined, lines: readonly WorkWorkerLine[]): string | undefined {
  return slipProject || lines.find((line) => line.project)?.project;
}

/**
 * A Worker's row on Work detail (SPEC §11 Work detail, Work card): the logo names the agent, so the title is the
 * Worker's task name alone ("Quickstart rewrite"), the agent only when it has none; the line is what it does; the
 * end is its state as a tray row ends: "● 10m" while it works, a red dot and "Needs you" while it waits on you,
 * else when it finished. Failed and Ended say so in the line.
 */
export function workDetailWorkerRow(worker: WorkWorkerLine, now: number, workProject?: string): TrayRow {
  const live = worker.state === "running";
  const needs = worker.state === "blocked";
  const named = worker.name && worker.name !== "Worker";
  const said = needs || worker.notSent ? undefined : worker.stateLabel;
  return {
    key: `worker:${worker.sessionId}`,
    title: named ? worker.name : worker.agentLabel,
    // The project only where the page's eyebrow ("Work · mewla") does not already say it.
    line: [worker.computer, said, worker.summary || (worker.project !== workProject ? worker.project : "")].filter(Boolean).join(" · "),
    end: live ? elapsedShort(worker.since, now) : needs ? "Needs you" : worker.state === "waiting" ? "Waiting" : worker.notSent ? HANDED_WORD.not_sent : worker.time,
    live: live || undefined,
    needs: needs || undefined,
    tile: { kind: "agent", agent: worker.agent, flavor: worker.flavor },
    target: { open: "session", workerId: worker.sessionId },
    done: worker.state === "done" || undefined,
    where: worker.where,
  };
}

/** Where a Work's Worker runs when that is another computer, and since when that computer is not heard from. */
function computerLine(session: Worker | undefined, now: Date): string | undefined {
  if (!session?.computer) return undefined;
  const on = `on ${session.computer}`;
  return session.computer_quiet_since ? `${on} · not heard from since ${listTime(session.computer_quiet_since, now)}` : on;
}
