import type { GrantState } from "../settings/macGrants";

/**
 * The person's Restart Mewla, for a permission given and waiting for Mewla to start again, followed to an end the page
 * can say (REVIEW-919a184d9): the daemon answers the request first and restarts a moment later (grants RestartNow), so
 * neither its answer nor time passing says the restart happened or the grant counts. Only readings after it do, of the
 * same computer and permission: a new process (`started`) or the daemon away and answering again is the restart; a
 * reading that says granted is in effect. Reads one at a time; asks once; stops without a word once the person moved
 * on (another computer, away and back, the page gone).
 *
 * - `in_effect`: a reading says granted.
 * - `changed`: it reads off or missing now (after an update, not given): the not-allowed row and its guide take over;
 *   `back` says whether that reading came after the restart (only then "Mewla restarted").
 * - `still_waiting`: Mewla restarted and the grant still waits: restarting again alone will not do it (next: System
 *   Settings on its list, where Mewla is turned off and on again, then one restart more).
 * - `unconfirmed`: the daemon answered all along as the same process: no sign it restarted.
 * - `no_answer`: it went away and has not answered again within the bound, or answered since without the permission in
 *   its reading (never "not allowed").
 * - `failed`: the request failed (its reason).
 * - `stale`: the person moved on: nothing to say.
 */
/** What a restart row's button does after a try: System Settings on the list, one reading again, or Restart Mewla. */
export type RestartNext = "settings" | "check" | "restart";

export type RestartEnd = "in_effect" | "changed" | "still_waiting" | "unconfirmed" | "no_answer" | "failed" | "stale";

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
  /** The reading it ended on (to show), where there is one. */
  status?: S;
  /** `started` of the process it ended on. */
  started?: string;
  /** A reading came after the restart (the daemon away and back, or a new process). */
  back?: boolean;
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
  let away = false;
  let backSaid = false;
  let last: RestartReading<S> | null = null;
  while (io.now() <= until) {
    await io.sleep(every);
    if (!io.current()) return { end: "stale" };
    let read: RestartReading<S>;
    try {
      read = await io.read();
    } catch {
      away = true;
      continue;
    }
    if (!io.current()) return { end: "stale" };
    const back = away || (before !== undefined && read.started !== undefined && read.started !== before);
    if (back && !backSaid) {
      backSaid = true;
      options.onBack?.();
    }
    // A reading without the permission (a daemon still starting, its screen not read yet) says nothing of it.
    if (read.state === undefined) continue;
    last = read;
    if (read.state === "granted") return { end: "in_effect", status: read.status, started: read.started, back };
    if (read.state !== "restart") return { end: "changed", status: read.status, started: read.started, back };
    if (back) return { end: "still_waiting", status: read.status, started: read.started, back };
  }
  // Away, or back without a reading of the permission: no word on it. Otherwise the same process all along: no sign
  // it restarted.
  // `started`: the last process it heard from, for Check again to tell a new one.
  const heard = last?.started ?? before;
  if (away || backSaid) return { end: "no_answer", ...(last ? { status: last.status } : {}), ...(heard ? { started: heard } : {}), back: backSaid };
  return { end: "unconfirmed", ...(last ? { status: last.status } : {}), ...(heard ? { started: heard } : {}) };
}

/** What a Restart Mewla left to say on its row, while the grant still waits: kept per computer, permission and switch. */
export interface RestartTry {
  serverId: string;
  switches: number;
  permission: string;
  end: "still_waiting" | "unconfirmed" | "no_answer" | "failed";
  /** The process it ended on, to tell a restart the person made since (quit and opened again). */
  started?: string;
  /** Why the request failed (`failed`). */
  reason?: string;
  /** Still waiting, and the person opened System Settings on its list since: one restart more is the step left. */
  opened?: boolean;
  /** Still waiting after that restart too: no more restarts or System Settings offered; the whole app quit and opened
   * again, or Mewla's entry removed and added again, is what is left (with Check again). */
  again?: boolean;
}

/**
 * The try that still applies to this row: the same computer and permission, still waiting, read from the same Mewla
 * process the try ended on (`started`: a switch away and back keeps it), or, from a daemon that does not name its
 * process, with no switch since.
 */
export function restartTryFor(tried: RestartTry | null, at: { serverId: string; switches: number; permission: string | undefined; state: GrantState | undefined; started?: string }): RestartTry | null {
  if (!tried || at.state !== "restart") return null;
  if (tried.serverId !== at.serverId || tried.permission !== (at.permission ?? "screen_recording")) return null;
  const sameProcess = !!tried.started && tried.started === at.started;
  return sameProcess || tried.switches === at.switches ? tried : null;
}

/** After the row's Check again (one reading): still waiting from a new process is the restart done (the person quit
 * and opened Mewla again, or it restarted itself); anything else but waiting drops the try (the row says it). */
export function afterCheck(tried: RestartTry, reading: { state: GrantState | undefined; started?: string }): RestartTry | null {
  if (reading.state !== "restart") return null;
  if (reading.started && tried.started && reading.started !== tried.started) return { ...tried, end: "still_waiting", started: reading.started, opened: false };
  if (tried.end === "no_answer") return { ...tried, end: "unconfirmed", started: reading.started ?? tried.started };
  return { ...tried, started: tried.started ?? reading.started };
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
        line: `Mewla${on} restarted and macOS still doesn't let it use ${where.permission}. In System Settings${where.thisMac ? "" : " there"}, turn Mewla off and on again, or quit Mewla${where.thisMac ? "" : " there"} and open it again.`,
        // What it opens, on whichever computer: never "Open on", which is the switch to a computer (integration).
        button: "Open System Settings",
        next: "settings",
      };
    case "unconfirmed":
      return { line: `Mewla${on} didn't restart. Quit Mewla${where.thisMac ? "" : " there"} and open it again, then check again.`, button: "Check again", next: "check" };
    case "no_answer":
      return { line: `${where.thisMac ? "This Mac" : where.name} hasn't answered since Mewla restarted. Check again once it's back.`, button: "Check again", next: "check" };
    case "failed": {
      // The daemon's own words name the restart already ("restart Mewla: exit status 1").
      const reason = tried.reason?.replace(/^restart Mewla:\s*/i, "").trim();
      return { line: `Mewla${on} couldn't restart${reason ? ` (${reason})` : ""}. Try again, or quit Mewla${where.thisMac ? "" : " there"} and open it again.`, button: "Try again", next: "restart" };
    }
  }
}
