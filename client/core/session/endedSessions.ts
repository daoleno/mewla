import type { TerminalRouteSessionHint } from "./sessionRoute";

/**
 * Sessions that ended and left the list, as a Work's Workers name them: a Worker reclaimed after its Work closed
 * (Adam 12-04: "任务结束了，能不能找到"). Opening one from its Work notes what the Work knows of it (its name and
 * agent), so its page reads its conversation, which the computer keeps by the Session's last run, wherever the
 * page is opened from (a row, a link). Kept for this run of the app.
 */
const ended = new Map<string, TerminalRouteSessionHint>();

export function noteEndedSession(sessionId: string, hint: { name?: string; provider?: string }): void {
  if (!sessionId) return;
  ended.set(sessionId, { name: hint.name || undefined, provider: hint.provider || undefined, ended: true });
}

/** What the Work said of a Session that ended, or nothing. */
export function endedSessionHint(sessionId: string): TerminalRouteSessionHint | undefined {
  return ended.get(sessionId);
}
