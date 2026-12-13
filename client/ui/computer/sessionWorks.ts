import { effect, signal, untracked } from "nsh";
import { currentWorkOf, decodeSessionWorks, workerDestination, type CurrentWorkRef, type SessionWork } from "../../core/computer/computerWork";
import { daemon } from "../more/daemon";
import { brain } from "../session";

/**
 * Which Work each Worker Session serves, as the current computer names it (`brain_session_works`, read only): a
 * computer's page titles its Workers' rows with it and opens each row's Work, finished Works included. Kept for the
 * current computer only; a switch drops it.
 *
 * - `works`: the Sessions it named. A Session asked about and not named has no Work of this Brain (`none`).
 * - `support`: "unsupported" once the computer answered that it has no such request (one before it): rows then
 *   fall back to Brain's current Work and open the Session of one it does not name.
 */
export const sessionWorks = signal<{ works: Record<string, SessionWork>; none: Record<string, true>; support: "unknown" | "yes" | "unsupported" }>({ works: {}, none: {}, support: "unknown" });

/** Requests in flight, by Session. */
const asking = new Map<string, Promise<void>>();

effect(() => {
  daemon();
  untracked(() => {
    asking.clear();
    sessionWorks.set({ works: {}, none: {}, support: "unknown" });
  });
});

const current = () => ((brain()?.current_work ?? []) as CurrentWorkRef[]);

/** The Work a Session serves: Brain's current Work first (it is newest), else what the computer named. */
export function sessionWorkOf(sessionId: string): SessionWork | undefined {
  return currentWorkOf(current(), sessionId) ?? sessionWorks().works[sessionId];
}

/**
 * Asks the current computer about the Sessions it has not named yet (all of them with `again`: a page shown again
 * reads afresh, since a Worker may have moved to another Work). A failure leaves them unknown; the rows keep their
 * own names and a tap asks again.
 */
export function askSessionWorks(sessionIds: readonly string[], options: { again?: boolean } = {}): Promise<void> {
  const bound = untracked(daemon);
  const state = untracked(sessionWorks);
  if (!bound || state.support === "unsupported") return Promise.resolve();
  const wanted = [...new Set(sessionIds)].filter((id) => id && !asking.has(id) && (options.again || (!state.works[id] && !state.none[id])));
  if (!wanted.length) return Promise.all(sessionIds.map((id) => asking.get(id)).filter(Boolean)).then(() => {});
  const ask = bound.request("brain_session_works", { session_ids: wanted }, { reply: "brain_session_works", timeoutMs: 15_000 })
    .then((frame) => {
      if (untracked(daemon) !== bound) return;
      const named = decodeSessionWorks(frame as Record<string, unknown>);
      const next = untracked(sessionWorks);
      const works = { ...next.works };
      const none = { ...next.none };
      for (const id of wanted) {
        delete works[id];
        none[id] = true;
      }
      for (const work of named) {
        works[work.sessionId] = work;
        delete none[work.sessionId];
      }
      sessionWorks.set({ works, none, support: "yes" });
    }, (error: unknown) => {
      if (untracked(daemon) !== bound) return;
      if ((error as { code?: string })?.code === "unknown_message_type") sessionWorks.set({ ...untracked(sessionWorks), support: "unsupported" });
      else throw error;
    })
    .finally(() => wanted.forEach((id) => asking.delete(id)));
  wanted.forEach((id) => asking.set(id, ask.catch(() => {})));
  return ask;
}

/**
 * Where a Worker's row goes: its Work's page, else its Session with the reason. It asks the computer when it has
 * not named the Session yet; a failure to ask (offline, timed out) rejects, and the row says so with a retry.
 */
export async function destinationOf(sessionId: string) {
  let work = untracked(() => sessionWorkOf(sessionId));
  if (!work) {
    await askSessionWorks([sessionId]);
    work = untracked(() => sessionWorkOf(sessionId));
  }
  const support = untracked(sessionWorks).support;
  return workerDestination(sessionId, work, work ? "found" : support === "unsupported" ? "unsupported" : "none");
}
