import type { TerminalRouteSessionHint } from "../../core/session/sessionRoute";
import type { CalendarRoute } from "../calendar/routes";
import type { MorePage } from "../more/routes";

/**
 * Every page of the one stack (soft-final SPEC §3). Home is Brain's thread and always the first
 * page; everything else is pushed on it, so Back always has somewhere to go and the page under
 * keeps its scroll, its open tray and its draft.
 */
export type Route =
  | { name: "home" }
  /** A Session (with what the list knew, before the Session is on it); `brain`: Brain's own Session, on its terminal. */
  | { name: "session"; workerId: string; hint?: TerminalRouteSessionHint; brain?: boolean; from?: SessionCameFrom }
  /** Every Session of the computer, by folder (the tray's "All Sessions"). */
  | { name: "allSessions" }
  /** The Feed (Labs): the stream the person's own agent makes; at `card` when a scheduled action's result opened it. */
  | { name: "feed"; card?: string }
  /** One card of it, on its own page. */
  | { name: "feedCard"; card: string }
  /** The cat: this computer, the other computers and everything rare. */
  | { name: "computer" }
  /** Another computer the current one uses, seen from here: its state, load and Workers there. */
  /** One computer's page, by its key (core/computer/reach.ts `serverKey`: its daemon id, else `server:<id>`). */
  | { name: "peer"; key: string }
  /** Pair a computer (the computer page's "Pair a computer"). */
  | { name: "pair" }
  /** A Work's page; `process` its Process, the whole thread (one tap from the page). */
  | { name: "workDetail"; workId: string; process?: boolean }
  /** Several Works for one thing (core/work/list.ts). */
  | { name: "workThing"; thing: string }
  | CalendarRoute
  | MorePage;

/**
 * Where an "Open on …" came from: the computer this app used before it switched (by its stored id, never a name) and
 * the Work that named the Worker there, so a Session with nothing to read here leads back to them.
 */
export interface SessionCameFrom {
  serverId: string;
  workId?: string;
}
