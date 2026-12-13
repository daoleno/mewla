import { signal, untracked } from "nsh";
import { changeAgentUse, getAgentUse, type AgentUseStatus } from "../../core/settings/computer";
import { grantOf } from "../../core/settings/macGrants";
import { afterCheck, followRestart, restartTryFor, type RestartReading, type RestartResult, type RestartTry } from "../../core/computer/restartFollow";
import type { StoredServer } from "../../core/servers";
import { switches } from "../session";

/**
 * Restart Mewla for a permission waiting for Mewla to start again, from any of its rows (the computer page, Settings ›
 * Computer, Privacy & access, Labs, Screen): asked once per computer at a time (a second press anywhere while one is
 * followed asks nothing), followed to what it did (core/computer/restartFollow), and what it left kept for the row to
 * say and offer next, for that computer, permission and switch only.
 */
export const restartTry = signal<RestartTry | null>(null);

const following = new Set<string>();

/** Whether a restart of `serverId` is being followed now (its rows' buttons wait). */
export const restarting = signal<string[]>([]);

function reading(status: AgentUseStatus, permission: string): RestartReading<AgentUseStatus> {
  return { state: grantOf(status.computer?.permissions, permission)?.state, started: status.computer?.started, status };
}

/** The try that applies to this computer's row for `permission` now (tracked: switches, restartTry). */
export function triedFor(server: StoredServer | null | undefined, permission: string | undefined, status: AgentUseStatus | null | undefined): RestartTry | null {
  if (!server) return null;
  const id = permission ?? "screen_recording";
  return restartTryFor(restartTry(), { serverId: server.id, switches: switches(), permission: id, state: grantOf(status?.computer?.permissions, id)?.state });
}

/**
 * The person's Restart Mewla on `server` for `permission`, followed. `current` says the person is still there (same
 * computer, no switch since, the page there): once not, it ends stale and keeps nothing.
 */
export async function restartAndFollow(
  server: StoredServer,
  permission: string,
  current: () => boolean,
  onBack?: () => void,
): Promise<RestartResult<AgentUseStatus>> {
  if (following.has(server.id)) return { end: "stale" };
  following.add(server.id);
  restarting.set([...following]);
  const at = untracked(switches);
  try {
    const result = await followRestart<AgentUseStatus>({
      request: async () => reading(await changeAgentUse(server, { restart: true }), permission),
      read: async () => reading(await getAgentUse(server), permission),
      current,
      sleep: (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
      now: () => Date.now(),
    }, { onBack });
    keepTry(server.id, at, permission, result);
    return result;
  } finally {
    following.delete(server.id);
    restarting.set([...following]);
  }
}

/** What a followed restart left, kept for the rows of that computer, permission and switch (none once in effect or
 * changed; nothing from a stale one). */
export function keepTry(serverId: string, at: number, permission: string, result: RestartResult<unknown>): void {
  const end = result.end;
  if (end === "stale") return;
  restartTry.set(end === "still_waiting" || end === "unconfirmed" || end === "no_answer" || end === "failed"
    ? { serverId, switches: at, permission, end, ...(result.started ? { started: result.started } : {}),
      ...(end === "failed" ? { reason: result.error instanceof Error ? result.error.message : String(result.error ?? "") } : {}) }
    : null);
}

/** The row's Check again after a try: one reading of the same computer; the try follows it (core afterCheck). */
export async function checkAgain(server: StoredServer, permission: string, current: () => boolean): Promise<AgentUseStatus> {
  const tried = untracked(restartTry);
  const status = await getAgentUse(server);
  if (tried && tried.serverId === server.id && tried.permission === permission && current()) restartTry.set(afterCheck(tried, reading(status, permission)));
  return status;
}
