/**
 * The wide layout's left pane (soft-final SPEC §14.1): its header's state line, the tray's title
 * with its counts, and which row's page is in the right pane. Pure, from the tray model and the
 * stack, so the pane, the phone's tray and the tests agree.
 */
import { stateLineWords, type StateControlModel, type StateDot, type StateKind, type TrayModel, type TrayRequest, type TrayRow, type TrayTarget } from "./model";

/** The line under the computer's name: what goes on there, the connection when it is not there, or Brain's own trouble. */
export interface PaneStateLine {
  words: string;
  /** The dot before the words: filled ink, `ok` green, a soft ring, red, or none. */
  dot: StateDot;
  /** Ink and 600 (Pair again), else soft. */
  ink: boolean;
}

/**
 * "● 11 in progress · 3 need you", "● Online" (green) while nothing goes on, "○ Connecting…", "○ Offline since 06:47 · Relay unreachable", "● Pair
 * again", "Brain is starting", "Brain can't start". What goes on is the phone's line under "Brain" (`stateLineWords`): the chat no
 * longer says it (owner 12-28).
 */
export function paneStateLine(input: { kind: StateKind; state?: StateControlModel; diagnosis?: string; since?: string }): PaneStateLine {
  switch (input.kind) {
    case "none": return { words: "", dot: null, ink: false };
    case "pair": return { words: "Pair again", dot: "seal", ink: true };
    case "connecting": return { words: "Connecting…", dot: "ring", ink: false };
    case "offline": {
      const offline = input.since ? `Offline since ${input.since}` : "Offline";
      return { words: input.diagnosis ? `${offline} · ${input.diagnosis}` : offline, dot: "ring", ink: false };
    }
    case "starting": return { words: "Brain is starting", dot: null, ink: false };
    case "cant_start": return { words: "Brain can't start", dot: "seal", ink: false };
    case "needs": case "running": case "working":
      if (input.state) return { words: stateLineWords(input.state), dot: input.state.dot, ink: false };
    // Nothing goes on: the `ok` dot (SPEC §10.4 state colour), as the computer page's "● Connected".
    default: return { words: "Online", dot: "ok", ink: false };
  }
}

/** A row's page, as the stack names it: `session:<id>`, `work:<id>`, `item:<id>`. */
export function targetKey(target: TrayTarget): string {
  switch (target.open) {
    case "session": return `session:${target.workerId}`;
    case "work": return `work:${target.workId}`;
    case "thing": return `thing:${target.thing}`;
    case "item": return `item:${target.itemId}`;
  }
}

/** The key of a tray row, matched against `paneSelection`. */
export function rowKey(row: Pick<TrayRow, "target">): string {
  return targetKey(row.target);
}

/**
 * The page a Needs you row opens in the right pane, as paneSelection names it, so the row is selected while that
 * page shows; null for a request answered in Brain's thread (its card) or a new device (a dialog).
 */
export function requestPaneKey(request: Pick<TrayRequest, "where" | "workerId" | "workId" | "itemId" | "triggerId">): string | null {
  if (request.where === "session" && request.workerId) return `session:${request.workerId}`;
  if (request.where === "trigger" && request.triggerId) return `trigger:${request.triggerId}`;
  if (request.where === "work" && request.workId) return `work:${request.workId}`;
  if (request.where !== "brain" && request.itemId) return `item:${request.itemId}`;
  return null;
}

/**
 * Which left-pane row owns the right pane's page: the page right above Brain (a row replaces it;
 * what that page pushed keeps its row selected). `brain` with nothing above Brain; `computer`
 * for the cat's page; `calendar` and `all` for the tray's links; null for a page no row opens.
 */
export function paneSelection(routes: readonly { name: string; [key: string]: unknown }[]): string | null {
  const page = routes[1];
  if (!page) return "brain";
  switch (page.name) {
    case "session": return `session:${String(page.workerId)}`;
    case "workDetail": return `work:${String(page.workId)}`;
    case "workThing": return `thing:${String(page.thing)}`;
    case "item": return `item:${String(page.id)}`;
    case "trigger": return `trigger:${String(page.id)}`;
    case "calendar": return "calendar";
    case "allSessions": return "all";
    case "computer": return "computer";
    case "screen": return "screen";
    default: return null;
  }
}

/** The Brain row's line: the last thing Brain said, on one line, without its markdown marks. */
export function brainRowLine(events: readonly { kind: string; seq: number; body?: string; aside?: boolean }[] | null | undefined): string {
  let last: { seq: number; body: string } | null = null;
  for (const event of events ?? []) {
    if (event.aside || event.kind !== "assistant_message" || !event.body?.trim()) continue;
    if (!last || event.seq > last.seq) last = { seq: event.seq, body: event.body };
  }
  if (!last) return "";
  return last.body
    .split("\n")
    .map((line) => line.replace(/^\s*(#{1,6}\s+|[-*+>]\s+|\d+\.\s+)/, "").trim())
    .filter(Boolean)
    .join(" ")
    .replace(/[*_`~]+/g, "")
    .replace(/\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/\s+/g, " ")
    .trim();
}
