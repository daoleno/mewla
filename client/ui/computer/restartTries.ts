import { signal, untracked } from "nsh";
import { changeAgentUse, getAgentUse, type AgentUseStatus } from "../../core/settings/computer";
import { grantOf } from "../../core/settings/macGrants";
import { afterCheck, followRestart, openedOn, restartTryFor, type RestartReading, type RestartResult, type RestartTry } from "../../core/computer/restartFollow";
import type { StoredServer } from "../../core/servers";
import { switches } from "../session";

/**
 * Restart Mewla for a permission waiting for Mewla to start again, from any of its rows (the computer page, Settings ›
 * Computer, Privacy & access, Labs, Screen): asked once per computer at a time (a press anywhere while one is followed
 * joins it and gets its end, asking nothing), followed to what it did (core/computer/restartFollow), and what it left
 * kept for the row to say and offer next, for that computer and permission (restartTryFor).
 */
export const restartTry = signal<RestartTry | null>(null);

/** Whether a restart of `serverId` is being followed now (its rows' buttons wait). */
export const restarting = signal<string[]>([]);

/** How a page asks for the restart and reads the computer: /agent-use, or Screen's own /screen. `kind` names the
 * reading's shape: a press from a page reading another shape gets the end without the reading, and reads its own. */
export interface RestartWay<S> {
  kind: string;
  request: () => Promise<RestartReading<S> | null>;
  read: () => Promise<RestartReading<S>>;
  every?: number;
  limit?: number;
}

interface Caller {
  current: () => boolean;
  onBack?: () => void;
}

interface Follow {
  kind: string;
  permission: string;
  callers: Caller[];
  done: Promise<RestartResult<unknown>>;
}

/** The restart followed now, per computer. */
const follows = new Map<string, Follow>();

function reading(status: AgentUseStatus, permission: string): RestartReading<AgentUseStatus> {
  return { state: grantOf(status.computer?.permissions, permission)?.state, started: status.computer?.started, status };
}

/** /agent-use: `{restart: true}`, then its readings. */
export function agentUseWay(server: StoredServer, permission: string): RestartWay<AgentUseStatus> {
  return {
    kind: "agent_use",
    request: async () => reading(await changeAgentUse(server, { restart: true }), permission),
    read: async () => reading(await getAgentUse(server), permission),
  };
}

/** The try that applies to this computer's row for `permission` now (tracked: switches, restartTry). */
export function triedFor(server: StoredServer | null | undefined, permission: string | undefined, status: AgentUseStatus | null | undefined): RestartTry | null {
  if (!server) return null;
  const id = permission ?? "screen_recording";
  return restartTryFor(restartTry(), { serverId: server.id, switches: switches(), permission: id, state: grantOf(status?.computer?.permissions, id)?.state, started: status?.computer?.started });
}

/**
 * The person's Restart Mewla on `server` for `permission`, followed. `current` says the press still holds (the
 * computer still paired, no switch since; Permissions does not tie it to its page, so a page opened again joins):
 * once not, this press ends stale and keeps nothing. While one is
 * followed for that computer, a press anywhere joins it: no second request; the same end once it has one (stale for
 * another permission's restart: that row reads again).
 */
export function restartAndFollow<S = AgentUseStatus>(
  server: StoredServer,
  permission: string,
  current: () => boolean,
  onBack?: () => void,
  way: RestartWay<S> = agentUseWay(server, permission) as unknown as RestartWay<S>,
): Promise<RestartResult<S>> {
  const caller: Caller = { current, onBack };
  const running = follows.get(server.id);
  if (running) {
    running.callers.push(caller);
    return running.done.then((result): RestartResult<S> => {
      if (!current() || result.end === "stale" || running.permission !== permission) return { end: "stale" };
      if (running.kind === way.kind) return result as RestartResult<S>;
      const { status: _theirs, ...rest } = result;
      return rest;
    });
  }
  const at = untracked(switches);
  const follow: Follow = { kind: way.kind, permission, callers: [caller], done: Promise.resolve({ end: "stale" }) };
  follows.set(server.id, follow);
  restarting.set([...follows.keys()]);
  // Followed while anyone who pressed is still there; what it says goes to each of them.
  const anyHere = () => follow.callers.some((one) => one.current());
  follow.done = (async () => {
    try {
      const result = await followRestart<S>({
        request: way.request,
        read: way.read,
        current: anyHere,
        sleep: (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
        now: () => Date.now(),
      }, { every: way.every, limit: way.limit, onBack: () => follow.callers.forEach((one) => one.current() && one.onBack?.()) });
      keepTry(server.id, at, permission, result);
      return result as RestartResult<unknown>;
    } finally {
      follows.delete(server.id);
      restarting.set([...follows.keys()]);
    }
  })();
  return follow.done.then((result) => (current() ? result as RestartResult<S> : { end: "stale" }));
}

/** What a followed restart left, kept for the rows of that computer and permission (none once in effect or changed;
 * nothing from a stale one). */
export function keepTry(serverId: string, at: number, permission: string, result: RestartResult<unknown>): void {
  const end = result.end;
  if (end === "stale") return;
  // Still waiting after the restart that followed System Settings (or after the last step already): never round again.
  const prior = untracked(restartTry);
  const again = end === "still_waiting" && !!prior && prior.serverId === serverId && prior.permission === permission
    && prior.end === "still_waiting" && !!(prior.opened || prior.again);
  restartTry.set(end === "still_waiting" || end === "unconfirmed" || end === "no_answer" || end === "unread" || end === "failed"
    ? { serverId, switches: at, permission, end, ...(again ? { again: true } : {}), ...(result.started ? { started: result.started } : {}),
      ...(result.unsure ? { unsure: true } : {}),
      ...(end === "failed" ? { reason: result.error instanceof Error ? result.error.message : String(result.error ?? "") } : {}) }
    : null);
}

/** System Settings was opened for the try that still waits on this row (`started`: the process the row read, so a try
 * the row shows for a new process is the one marked): one restart more is the step left (restartTryWords). */
export function openedFor(serverId: string, permission: string, started?: string): void {
  const tried = untracked(restartTry);
  if (tried && tried.serverId === serverId && tried.permission === permission) restartTry.set(openedOn(tried, started));
}

/** A still-waiting try's step: System Settings on the permission's list, opened by that computer's daemon (this Mac's
 * too: macOS lists Mewla on there, so the host's guide has no step to show). */
export async function openSettingsAfterRestart(server: StoredServer, permission: string, current: () => boolean): Promise<AgentUseStatus> {
  const status = await changeAgentUse(server, { fix: "open_settings", permission });
  if (current()) openedFor(server.id, permission, status.computer?.started);
  return status;
}

/** The row's Check again after a try: one reading of the same computer; the try follows it (core afterCheck). */
export async function checkAgain(server: StoredServer, permission: string, current: () => boolean): Promise<AgentUseStatus> {
  const tried = untracked(restartTry);
  const status = await getAgentUse(server);
  if (tried && tried.serverId === server.id && tried.permission === permission && current()) restartTry.set(afterCheck(tried, reading(status, permission)));
  return status;
}
