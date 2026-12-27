import { effect, signal, untracked } from "nsh";
import { currentWorkOf, decodeSessionWorks, type CurrentWorkRef, type SessionWork } from "../../core/computer/computerWork";
import { daemon } from "../more/daemon";
import { brain, connection } from "../session";

/**
 * Which Work each Worker Session serves, as the current computer names it (`brain_session_works`, read only): a
 * Session's page opens its Work with it, finished Works included. Kept for the current computer only; a switch drops
 * it.
 *
 * - `works`: the Sessions it named. A Session it was asked about and did not name has no Work of this Brain.
 * - `answered`: the generation each Session was last answered in. An answer from an older generation is still
 *   shown, but it is asked again before it is trusted.
 * - `unsupported`: the computer answered that it has no such request (one before it); it is not asked again.
 */
export interface SessionWorksState {
  works: Record<string, SessionWork>;
  answered: Record<string, number>;
  unsupported: boolean;
}

const EMPTY: SessionWorksState = { works: {}, answered: {}, unsupported: false };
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

/** The Work a Session serves: Brain's current Work first (it is newest), else what the computer named, if it did. */
export function sessionWorkOf(sessionId: string): SessionWork | undefined {
  return currentWorkOf(current(), sessionId) ?? sessionWorks().works[sessionId];
}

/** The computer that took back the yes with this Session on it, as the computer in use said when asked; "" otherwise. */
export const sessionRefusedBy = (sessionId: string): string => sessionWorks().works[sessionId]?.refusedBy ?? "";

/** Whether the computer answered for this Session since the answers last went stale. */
export function answeredNow(sessionId: string): boolean {
  return sessionWorks().answered[sessionId] === sessionWorksGeneration();
}

/**
 * Asks the current computer which Work a Session serves, unless it answered in this generation (`again`: a page shown
 * again reads afresh). A request already in flight for this generation is waited on, not sent again. It rejects when
 * the request failed (offline, timed out): nothing is then taken as known.
 */
export function askSessionWork(sessionId: string, options: { again?: boolean } = {}): Promise<void> {
  const bound = untracked(daemon);
  const state = untracked(sessionWorks);
  if (!bound) return Promise.reject(new Error("Not connected"));
  if (!sessionId || state.unsupported) return Promise.resolve();
  const generation = untracked(sessionWorksGeneration);
  const flight = asking.get(sessionId);
  if (flight && flight.generation === generation) return flight.promise;
  if (!options.again && state.answered[sessionId] === generation) return Promise.resolve();
  const promise: Promise<void> = bound.request("brain_session_works", { session_ids: [sessionId] }, { reply: "brain_session_works", timeoutMs: 15_000 })
    .then((frame) => {
      // Its answer lands only on the computer it was asked of.
      if (untracked(daemon) !== bound) return;
      const next = untracked(sessionWorks);
      // A later answer for it came first (a reconnect asked again): this one is older, and says nothing new.
      if ((next.answered[sessionId] ?? -1) > generation) return;
      const works = { ...next.works };
      const named = decodeSessionWorks(frame as Record<string, unknown>).find((work) => work.sessionId === sessionId);
      if (named) works[sessionId] = named;
      else delete works[sessionId];
      sessionWorks.set({ works, answered: { ...next.answered, [sessionId]: generation }, unsupported: false });
    }, (error: unknown) => {
      if (untracked(daemon) !== bound) return;
      if ((error as { code?: string })?.code !== "unknown_message_type") throw error;
      sessionWorks.set({ ...untracked(sessionWorks), unsupported: true });
    })
    .finally(() => {
      if (asking.get(sessionId)?.promise === promise) asking.delete(sessionId);
    });
  asking.set(sessionId, { generation, promise });
  return promise;
}
