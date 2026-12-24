import { effect, signal, untracked } from "nsh";
import { currentWorkOf, decodeSessionWorks, workerDestination, type CurrentWorkRef, type SessionWork } from "../../core/computer/computerWork";
import { daemon } from "../more/daemon";
import { brain, connection } from "../session";

/** The most Sessions one `brain_session_works` names (daemon brain.SessionWorksMax); more are asked in several. */
export const SESSION_WORKS_MAX = 200;

/**
 * Which Work each Worker Session serves, as the current computer names it (`brain_session_works`, read only): a
 * computer's page titles its Workers' rows with it and opens each row's Work, finished Works included. Kept for the
 * current computer only; a switch drops it.
 *
 * - `works`: the Sessions it named. A Session it was asked about and did not name has no Work of this Brain (`none`).
 * - `answered`: the generation each Session was last answered in. An answer from an older generation is still
 *   shown, but a tap asks again before it trusts it.
 * - `failed`: the generation in which asking about a Session last failed (offline, timed out, an error), until it is
 *   answered: its row says it could not be asked, never that it has no Work. A failed chunk marks only its own Sessions.
 * - `support`: "unsupported" once the computer answered that it has no such request (one before it): rows then
 *   fall back to Brain's current Work.
 */
export interface SessionWorksState {
  works: Record<string, SessionWork>;
  none: Record<string, true>;
  answered: Record<string, number>;
  failed: Record<string, number>;
  support: "unknown" | "yes" | "unsupported";
}

const EMPTY: SessionWorksState = { works: {}, none: {}, answered: {}, failed: {}, support: "unknown" };
export const sessionWorks = signal<SessionWorksState>(EMPTY);

/**
 * What the answers are good for: a new one each time the computer is connected again and each time Brain's current
 * Work changes (a Worker took another Work, one closed). Answers from before are stale.
 */
export const sessionWorksGeneration = signal(0);
const bump = () => sessionWorksGeneration.set(untracked(sessionWorksGeneration) + 1);

/** Requests in flight, by Session: the generation each was asked in and its promise, which rejects as the request did. */
const asking = new Map<string, { generation: number; promise: Promise<void> }>();

effect(() => {
  daemon();
  untracked(() => {
    asking.clear();
    sessionWorks.set(EMPTY);
    bump();
  });
});

let wasConnected = false;
let connects = 0;
/** How many times the computer in use has been connected: a tap made before the last time is from another link. */
export const connectCount = () => connects;
effect(() => {
  const now = connection() === "connected";
  untracked(() => {
    if (now && !wasConnected) {
      connects++;
      bump();
    }
    wasConnected = now;
  });
});

const current = () => ((brain()?.current_work ?? []) as CurrentWorkRef[]);
let workShape: string | undefined;
effect(() => {
  const shape = current().map((w) => `${w.work_id}:${w.status}:${w.attempt_session_id ?? ""}:${(w.worker_sessions ?? []).map((s) => s.session_id).join(",")}`).join("|");
  untracked(() => {
    if (workShape !== undefined && shape !== workShape) bump();
    workShape = shape;
  });
});

/**
 * The Work a Session serves: Brain's current Work first (it is newest), else what the computer named; `null` when
 * the computer said it serves none, `undefined` while that is not known.
 */
export function sessionWorkOf(sessionId: string): SessionWork | null | undefined {
  const state = sessionWorks();
  return currentWorkOf(current(), sessionId) ?? state.works[sessionId] ?? (state.none[sessionId] ? null : undefined);
}

/** The computer that took back the yes with this Session on it, as the computer in use said when asked; "" otherwise. */
export const sessionRefusedBy = (sessionId: string): string => sessionWorks().works[sessionId]?.refusedBy ?? "";

/** Whether asking about this Session failed since the answers last went stale, and nothing answered it since. */
export function askFailedNow(sessionId: string): boolean {
  const generation = sessionWorksGeneration();
  return sessionWorks().failed[sessionId] === generation && sessionWorks().answered[sessionId] !== generation;
}

/** Whether the computer answered for this Session since the answers last went stale. */
export function answeredNow(sessionId: string): boolean {
  return sessionWorks().answered[sessionId] === sessionWorksGeneration();
}

function chunks<T>(items: readonly T[], size: number): T[][] {
  const out: T[][] = [];
  for (let i = 0; i < items.length; i += size) out.push(items.slice(i, i + size));
  return out;
}

/** One request for at most SESSION_WORKS_MAX Sessions; its answer lands only on the computer it was asked of. */
function askChunk(bound: NonNullable<ReturnType<typeof daemon>>, ids: string[], generation: number): Promise<void> {
  const promise: Promise<void> = bound.request("brain_session_works", { session_ids: ids }, { reply: "brain_session_works", timeoutMs: 15_000 })
    .then((frame) => {
      if (untracked(daemon) !== bound) return;
      const named = new Map(decodeSessionWorks(frame as Record<string, unknown>).map((work) => [work.sessionId, work] as const));
      const next = untracked(sessionWorks);
      const works = { ...next.works };
      const none = { ...next.none };
      const answered = { ...next.answered };
      const failed = { ...next.failed };
      for (const id of ids) {
        // A later answer for it came first (a reconnect asked again): this one is older, and says nothing new.
        if ((answered[id] ?? -1) > generation) continue;
        answered[id] = generation;
        delete failed[id];
        const work = named.get(id);
        if (work) {
          works[id] = work;
          delete none[id];
        } else {
          delete works[id];
          none[id] = true;
        }
      }
      sessionWorks.set({ works, none, answered, failed, support: "yes" });
    }, (error: unknown) => {
      if (untracked(daemon) !== bound) return;
      if ((error as { code?: string })?.code === "unknown_message_type") sessionWorks.set({ ...untracked(sessionWorks), support: "unsupported" });
      else {
        // These Sessions could not be asked: said on their rows. One answered in this generation or later keeps it.
        const next = untracked(sessionWorks);
        const failed = { ...next.failed };
        for (const id of ids) if ((next.answered[id] ?? -1) < generation) failed[id] = generation;
        sessionWorks.set({ ...next, failed });
        throw error;
      }
    })
    .finally(() => {
      for (const id of ids) if (asking.get(id)?.promise === promise) asking.delete(id);
    });
  for (const id of ids) asking.set(id, { generation, promise });
  return promise;
}

/**
 * Asks the current computer which Work these Sessions serve: those it has not answered for in this generation (all
 * of them with `again`: a page shown again reads afresh). A request already in flight for this generation is
 * waited on, not sent again. It rejects when a request failed (offline, timed out): the caller says so; nothing is
 * marked as having no Work.
 */
export function askSessionWorks(sessionIds: readonly string[], options: { again?: boolean } = {}): Promise<void> {
  const bound = untracked(daemon);
  const state = untracked(sessionWorks);
  if (!bound) return Promise.reject(new Error("Not connected"));
  if (state.support === "unsupported") return Promise.resolve();
  const generation = untracked(sessionWorksGeneration);
  const waits: Promise<void>[] = [];
  const wanted: string[] = [];
  for (const id of new Set(sessionIds)) {
    if (!id) continue;
    const flight = asking.get(id);
    if (flight && flight.generation === generation) waits.push(flight.promise);
    else if (options.again || state.answered[id] !== generation) wanted.push(id);
  }
  for (const ids of chunks(wanted, SESSION_WORKS_MAX)) waits.push(askChunk(bound, ids, generation));
  return Promise.all(waits).then(() => {});
}

/**
 * Where a Worker's row goes: its Work's page, else its Session with the reason. A Session not answered for since the
 * answers went stale is asked about first; a failure to ask rejects, and the row says so with a retry.
 */
export async function destinationOf(sessionId: string) {
  let work: SessionWork | null | undefined = untracked(() => currentWorkOf(current(), sessionId));
  if (!work) {
    if (!untracked(() => answeredNow(sessionId))) await askSessionWorks([sessionId]);
    work = untracked(() => sessionWorkOf(sessionId));
  }
  const support = untracked(sessionWorks).support;
  return workerDestination(sessionId, work ?? undefined, work ? "found" : support === "unsupported" ? "unsupported" : "none");
}
