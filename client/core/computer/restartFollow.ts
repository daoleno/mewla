import type { GrantState } from "../settings/macGrants";

/**
 * The person's Restart Mewla, for a permission given and waiting for Mewla to start again, followed to an end the page
 * can say (REVIEW-919a184d9, REVIEW-5b2c3b67d): the daemon answers the request first and restarts a moment later
 * (grants RestartNow), so neither its answer nor time passing says the restart happened or the grant counts. Only
 * readings after it do, of the same computer and permission. The restart is a new process: where the daemon names its
 * process (`started`), a reading from another process than the one that answered the request, and nothing else (a
 * read that failed and the same process answering again is the network, not a restart: it reads on). Where it names
 * none (an older daemon), away and answering again is taken for the restart, but never said to be one (`unsure`). A
 * reading that says granted is in effect, whatever answered it. Reads one at a time; asks once; stops without a word
 * once the person moved on (another computer, away and back, the page gone).
 *
 * - `in_effect`: a reading says granted.
 * - `changed`: it reads off or missing now (after an update, not given): the not-allowed row and its guide take over;
 *   `back` says whether that reading came from a new process (only then "Mewla restarted").
 * - `still_waiting`: a new process and the grant still waits: restarting again alone will not do it (next: System
 *   Settings on its list, where Mewla is turned off and on again, then one restart more). `unsure`: an older daemon
 *   away and back, still waiting: the same step, without saying it restarted.
 * - `unconfirmed`: the same process waiting to the bound: it did not restart (`unsure`: an older daemon, answering
 *   all along: no telling).
 * - `no_answer`: not answering at the bound (no word on the permission, nor on a restart).
 * - `unread`: answering at the bound, but without the permission in its reading (a daemon still starting).
 * - `failed`: the request failed (its reason).
 * - `stale`: the person moved on: nothing to say.
 */
/** What a restart row's button does after a try: System Settings on the list, one reading again, or Restart Mewla. */
export type RestartNext = "settings" | "check" | "restart";

export type RestartEnd = "in_effect" | "changed" | "still_waiting" | "unconfirmed" | "no_answer" | "unread" | "failed" | "stale";

export interface RestartReading<S> {
  /** The permission's state in this reading. */
  state: GrantState | undefined;
  /** The daemon process that answered (`computer.started`); absent from an older daemon. */
  started?: string;
  status: S;
}

export interface RestartIO<S> {
  /** `{restart: true}`: its answer is the reading from before the restart (null where there is none). */
  request(): Promise<RestartReading<S> | null>;
  /** A fresh reading of the same computer. Throws while it is away. */
  read(): Promise<RestartReading<S>>;
  /** Still the same computer, with no switch since, the page still there. */
  current(): boolean;
  sleep(ms: number): Promise<void>;
  now(): number;
}

export interface RestartResult<S> {
  end: RestartEnd;
  /** The reading it ended on (to show), where there is one with the permission. */
  status?: S;
  /** The process a later reading is told against: the new one (still_waiting, in_effect, changed), else the one that
   * answered the request (unconfirmed, no_answer, unread: Check again tells a restart since by it). */
  started?: string;
  /** It ended on a reading from a new process (named): Mewla restarted. */
  back?: boolean;
  /** The daemon names no process: whether it restarted is not known. */
  unsure?: boolean;
  error?: unknown;
}

export async function followRestart<S>(io: RestartIO<S>, options: { every?: number; limit?: number; onBack?: () => void } = {}): Promise<RestartResult<S>> {
  const every = options.every ?? 1_000;
  let before: string | undefined;
  try {
    before = (await io.request())?.started;
  } catch (error) {
    return io.current() ? { end: "failed", error } : { end: "stale" };
  }
  if (!io.current()) return { end: "stale" };
  const until = io.now() + (options.limit ?? 45_000);
  // A read failed since the request; the last one failed; the last reading heard (any); the last with the permission.
  let away = false;
  let gone = false;
  let heard: RestartReading<S> | null = null;
  let seen: RestartReading<S> | null = null;
  let backSaid = false;
  const from = before ? { started: before } : {};
  while (io.now() <= until) {
    await io.sleep(every);
    if (!io.current()) return { end: "stale" };
    let read: RestartReading<S>;
    try {
      read = await io.read();
    } catch {
      away = gone = true;
      continue;
    }
    if (!io.current()) return { end: "stale" };
    gone = false;
    heard = read;
    const named = before !== undefined && read.started !== undefined;
    // Named: another process is the restart, and nothing else. Unnamed: away and back is taken for it, unsaid.
    const restarted = named && read.started !== before;
    const assumed = !named && away;
    if ((restarted || assumed) && !backSaid) {
      backSaid = true;
      options.onBack?.();
    }
    // A reading without the permission (a daemon still starting, its screen not read yet) says nothing of it.
    if (read.state === undefined) continue;
    seen = read;
    const at = { status: read.status, ...(read.started ? { started: read.started } : {}), back: restarted };
    if (read.state === "granted") return { end: "in_effect", ...at };
    if (read.state !== "restart") return { end: "changed", ...at, ...(named ? {} : { unsure: true }) };
    if (restarted) return { end: "still_waiting", ...at };
    if (assumed) return { end: "still_waiting", ...at, unsure: true };
    // The same process still waiting (the restart not yet, or a failed read was the network): read on.
  }
  if (gone || !heard) return { end: "no_answer", ...from, back: false };
  if (heard.state === undefined) {
    return { end: "unread", ...from, back: before !== undefined && heard.started !== undefined && heard.started !== before };
  }
  const named = before !== undefined && seen?.started !== undefined;
  return { end: "unconfirmed", ...(seen ? { status: seen.status } : {}), ...from, ...(named ? {} : { unsure: true }) };
}

/** What a Restart Mewla left to say on its row, while the grant still waits: kept per computer, permission and switch. */
export interface RestartTry {
  serverId: string;
  switches: number;
  permission: string;
  end: "still_waiting" | "unconfirmed" | "no_answer" | "unread" | "failed";
  /** The process a later reading is told against (RestartResult.started): a reading from another is a restart since. */
  started?: string;
  /** The daemon names no process: never say it restarted, or that it did not. */
  unsure?: boolean;
  /** Why the request failed (`failed`). */
  reason?: string;
  /** Still waiting, and the person opened System Settings on its list since: one restart more is the step left. */
  opened?: boolean;
  /** Still waiting after that restart too: no more restarts or System Settings offered; the whole app quit and opened
   * again, or Mewla's entry removed and added again, is what is left (with Check again). */
  again?: boolean;
}

/** A reading from another process than the try's, still waiting: Mewla restarted since (the person quit and opened
 * it, or it restarted itself) and the grant still waits. One rule for the row's own readings and its Check again. */
function restartedSince(tried: RestartTry, started: string): RestartTry {
  const { unsure: _unsure, reason: _reason, ...rest } = tried;
  return { ...rest, end: "still_waiting", started, opened: false };
}

/**
 * The try that applies to this row now: the same computer and permission, still waiting. Where both name a process:
 * the try as it is for the same process (a switch away and back keeps it), and for another one what Check again would
 * make of that reading (restartedSince), so the row never says the old process's end on a new one. Where either names
 * none: the try with no switch since.
 */
export function restartTryFor(tried: RestartTry | null, at: { serverId: string; switches: number; permission: string | undefined; state: GrantState | undefined; started?: string }): RestartTry | null {
  if (!tried || at.state !== "restart") return null;
  if (tried.serverId !== at.serverId || tried.permission !== (at.permission ?? "screen_recording")) return null;
  if (tried.started && at.started) return tried.started === at.started ? tried : restartedSince(tried, at.started);
  return tried.switches === at.switches ? tried : null;
}

/** After the row's Check again (one reading): another process still waiting is the restart done; the same process
 * after no answer, or none read, did not restart; an older daemon (no process named) still waiting after it was told
 * to quit Mewla, or was away, gets System Settings without a word on a restart; anything else but waiting drops the
 * try (the row says it). */
export function afterCheck(tried: RestartTry, reading: { state: GrantState | undefined; started?: string }): RestartTry | null {
  if (reading.state !== "restart") return null;
  if (reading.started && tried.started) {
    if (reading.started !== tried.started) return restartedSince(tried, reading.started);
    return tried.end === "no_answer" || tried.end === "unread" ? { ...tried, end: "unconfirmed" } : tried;
  }
  if (!reading.started && (tried.end === "unconfirmed" || tried.end === "no_answer" || tried.end === "unread")) {
    return { ...tried, end: "still_waiting", unsure: true, opened: false };
  }
  return { ...tried, started: tried.started ?? reading.started };
}

/** System Settings was opened for the try on this reading's row (restartTryFor): one restart more is the step left. */
export function openedOn(tried: RestartTry | null, started: string | undefined): RestartTry | null {
  if (!tried) return null;
  const now = tried.started && started && tried.started !== started ? restartedSince(tried, started) : tried;
  return now.end === "still_waiting" ? { ...now, opened: true } : tried;
}

/**
 * The line under a restart row, and what its button does next: never the same Restart Mewla again but after a failed
 * request, or once System Settings was opened for the step it needed. `settings` opens System Settings on the
 * permission's list through that computer's daemon (`{fix: "open_settings", permission}`), this Mac's too: macOS lists
 * Mewla on there already, so the host's guide has no step to show.
 */
export function restartTryWords(tried: RestartTry, where: { thisMac: boolean; name: string; permission: string }): { line: string; button: string; next: RestartNext } {
  const on = where.thisMac ? "" : ` on ${where.name}`;
  switch (tried.end) {
    case "still_waiting":
      if (tried.again) {
        return {
          line: `Mewla${on} still can't use ${where.permission}. Quit Mewla${where.thisMac ? "" : " there"} and open it again, then check again. If it still waits, remove Mewla from the list in System Settings and add it again.`,
          button: "Check again",
          next: "check",
        };
      }
      if (tried.opened) return { line: `Once Mewla is off and on again in System Settings${on}, restart Mewla.`, button: "Restart Mewla", next: "restart" };
      return {
        line: `${tried.unsure ? `macOS still doesn't let Mewla${on} use ${where.permission}.` : `Mewla${on} restarted and macOS still doesn't let it use ${where.permission}.`} In System Settings${where.thisMac ? "" : " there"}, turn Mewla off and on again, or quit Mewla${where.thisMac ? "" : " there"} and open it again.`,
        // What it opens, on whichever computer: never "Open on", which is the switch to a computer (integration).
        button: "Open System Settings",
        next: "settings",
      };
    case "unconfirmed":
      return { line: `Mewla${on} ${tried.unsure ? "doesn't say whether it restarted" : "didn't restart"}. Quit Mewla${where.thisMac ? "" : " there"} and open it again, then check again.`, button: "Check again", next: "check" };
    case "no_answer":
      return { line: `${where.thisMac ? "This Mac" : where.name} hasn't answered since Mewla was asked to restart. Check again once it's back.`, button: "Check again", next: "check" };
    case "unread":
      return { line: `Mewla${on} hasn't read ${where.permission} yet. Check again in a moment.`, button: "Check again", next: "check" };
    case "failed": {
      // The daemon's own words name the restart already ("restart Mewla: exit status 1").
      const reason = tried.reason?.replace(/^restart Mewla:\s*/i, "").trim();
      return { line: `Mewla${on} couldn't restart${reason ? ` (${reason})` : ""}. Try again, or quit Mewla${where.thisMac ? "" : " there"} and open it again.`, button: "Try again", next: "restart" };
    }
  }
}
