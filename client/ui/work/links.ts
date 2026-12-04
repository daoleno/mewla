import { noteEndedSession } from "../../core/session/endedSessions";
import type { WorkWorkerLine } from "../../core/work/workers";
import type { WorkLinks } from "./WorkPage";

/** Where Work detail leads outside itself; the notifications module sets it at start. */
export const workLinks: WorkLinks = { openSession: () => {}, openCalendarItem: () => {}, askBrain: () => {} };

/**
 * Opens a Worker of a Work: its Session while the list has it, else, once it ended and left the list, its
 * conversation, read by what the Work knows of it (core/session/endedSessions.ts).
 */
export function openWorkerLine(line: WorkWorkerLine, open: (sessionId: string) => void): void {
  if (!line.listed) noteEndedSession(line.sessionId, { name: line.name, provider: line.provider });
  open(line.sessionId);
}
