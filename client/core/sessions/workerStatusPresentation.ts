/** From the Expo app's services/workerStatusPresentation.ts. */
import type { HandedMessage, Worker, WorkerStatus } from './workers';

/** True only for durable active-turn Running from the daemon contract. */
export function isWorkerActivelyRunning(status: WorkerStatus): boolean {
  return status === 'running';
}

/**
 * An agent that may be at its screen: one that runs, or a delegated one whose turn the daemon only knows was handed to it
 * ("unknown" until the turn ends, 12-31: its card stayed without a picture all that while). Whether it is at its screen,
 * the screen's own last use says.
 */
export function mayUseScreen(worker: Pick<Worker, 'status' | 'delegated'> | undefined): boolean {
  return Boolean(worker) && (isWorkerActivelyRunning(worker!.status) || (worker!.status === 'unknown' && worker!.delegated === true));
}

export function workerStatusLabel(status: WorkerStatus): string {
  switch (status) {
    case 'failed':
      return 'Failed';
    case 'blocked':
      return 'Blocked';
    case 'running':
      return 'Running';
    case 'done':
      return 'Done';
    case 'unknown':
      // Backend unknown = no durable activity signal; list rows are live panes.
      return 'Idle';
    default:
      return 'Idle';
  }
}

const RELAUNCH_WORD = { restarting: 'Restarting', waiting: 'Waiting', restarted: 'Restarted', stopped: 'Stopped' } as const;

/** Where the message handed to a Session after its last turn stands, in the words a waiting or lost message has in its chat. */
export const HANDED_WORD: Record<HandedMessage, string> = { waiting: 'Waiting', not_sent: 'Not sent' };

/** The Session header's state word: its agent's restart while that is the news, a message its agent has not taken, that it sleeps, else its status. */
export function sessionStateWord(worker: Pick<Worker, 'status' | 'relaunch' | 'handed' | 'asleep_until'>): string {
  if (worker.relaunch) return RELAUNCH_WORD[worker.relaunch.state];
  if (worker.handed) return HANDED_WORD[worker.handed];
  return worker.status === 'running' && worker.asleep_until ? 'Sleeping' : workerStatusLabel(worker.status);
}

export function buildWorkerSessionAccessibilityLabel({
  title,
  status,
  preview,
  timeLabel,
  brainDelegated,
  fromCalendar = false,
}: {
  title: string;
  status: WorkerStatus;
  preview: string;
  timeLabel: string;
  brainDelegated: boolean;
  fromCalendar?: boolean;
}): string {
  return [
    title,
    fromCalendar ? 'From Calendar' : null,
    brainDelegated ? 'Brain delegated' : null,
    workerStatusLabel(status),
    preview,
    isWorkerActivelyRunning(status) ? null : timeLabel,
  ]
    .filter((part): part is string => Boolean(part))
    .join(', ');
}
