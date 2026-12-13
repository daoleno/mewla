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
 * - `changed`: it reads off or missing now (after an update, not given): the not-allowed row and its guide take over.
 * - `still_waiting`: Mewla restarted and the grant still waits: restarting again will not do it (next: its entry in
 *   System Settings, or the whole app quit and opened again).
 * - `unconfirmed`: the daemon answered all along as the same process: no sign it restarted.
 * - `no_answer`: it went away and has not answered again within the bound (never "not allowed").
 * - `failed`: the request failed (its reason).
 * - `stale`: the person moved on: nothing to say.
 */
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
    last = read;
    const back = away || (before !== undefined && read.started !== undefined && read.started !== before);
    if (back && !backSaid) {
      backSaid = true;
      options.onBack?.();
    }
    if (read.state === "granted") return { end: "in_effect", status: read.status, started: read.started };
    if (read.state !== "restart") return { end: "changed", status: read.status, started: read.started };
    if (back) return { end: "still_waiting", status: read.status, started: read.started };
  }
  if (away && !backSaid) return { end: "no_answer", ...(last ? { status: last.status } : {}) };
  return last ? { end: "unconfirmed", status: last.status, started: last.started } : { end: "no_answer" };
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
}

/** The try that still applies to this row: the same computer with no switch since, the same permission, still waiting. */
export function restartTryFor(tried: RestartTry | null, at: { serverId: string; switches: number; permission: string | undefined; state: GrantState | undefined }): RestartTry | null {
  if (!tried || at.state !== "restart") return null;
  return tried.serverId === at.serverId && tried.switches === at.switches && tried.permission === (at.permission ?? "screen_recording") ? tried : null;
}

/** After the row's Check again (one reading): still waiting from a new process is the restart done (the person quit
 * and opened Mewla again, or it restarted itself); anything else but waiting drops the try (the row says it). */
export function afterCheck(tried: RestartTry, reading: { state: GrantState | undefined; started?: string }): RestartTry | null {
  if (reading.state !== "restart") return null;
  if (reading.started && tried.started && reading.started !== tried.started) return { ...tried, end: "still_waiting", started: reading.started };
  if (tried.end === "no_answer") return { ...tried, end: "unconfirmed", started: reading.started ?? tried.started };
  return { ...tried, started: tried.started ?? reading.started };
}

/** The line under a restart row, and what its button does next: never Restart Mewla again but after a failed request. */
export function restartTryWords(tried: RestartTry, where: { thisMac: boolean; name: string }): { line: string; button: string; next: "guide" | "check" | "restart" } {
  const on = where.thisMac ? "" : ` on ${where.name}`;
  switch (tried.end) {
    case "still_waiting":
      return {
        line: where.thisMac
          ? "Mewla restarted and still can't use it. Check Mewla's entry in System Settings, or quit Mewla and open it again."
          : `Mewla on ${where.name} restarted and still can't use it. Check its entry in System Settings there, or quit Mewla there and open it again.`,
        button: where.thisMac ? "Open System Settings" : `Open on ${where.name}`,
        next: "guide",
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
