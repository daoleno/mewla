import type { GrantState } from "../settings/macGrants";

/**
 * A person's Allow or Fix for a Mac permission (Screen Recording, Accessibility), as Mewla for Mac's host answers it
 * (client/macos permission_flow.rs, `app.permissionGuide`): macOS's own request where Mewla is not in the list yet
 * (`asked`: its dialog leads to System Settings), System Settings on the list where Mewla is in it switched off
 * (`turn_on`) or not in it (`add`: the panel beside it to drag Mewla in), or nothing to do (`granted`). Opening System
 * Settings is never the grant: the row stays until the daemon reads it given.
 */
export type GuideStep = "asked" | "turn_on" | "add" | "granted";

export interface GuideAnswer {
  step: GuideStep;
  /** Where Mewla stood in the list once decided. */
  listed: "granted" | "off" | "missing" | null;
}

const STEPS: readonly GuideStep[] = ["asked", "turn_on", "add", "granted"];
const LISTED = ["granted", "off", "missing"] as const;

/** The host's answer, or null from a host that answers nothing (before this answer existed). */
export function guideAnswer(value: unknown): GuideAnswer | null {
  if (!value || typeof value !== "object") return null;
  const { step, listed } = value as { step?: unknown; listed?: unknown };
  if (typeof step !== "string" || !STEPS.includes(step as GuideStep)) return null;
  return { step: step as GuideStep, listed: LISTED.find((id) => id === listed) ?? null };
}

/** The permissions this Mac's host guides; any other (Chrome's extension) has its own way. */
export function guidedHere(permission: string | undefined): permission is "screen_recording" | "accessibility" {
  return permission === "screen_recording" || permission === "accessibility";
}

/**
 * The one thing left for the person, under the row they pressed, while the grant is not yet in effect. Empty once
 * macOS counts it (the daemon applies it by itself). A host that answered nothing: the list.
 */
export function guideLine(answer: GuideAnswer | null): string {
  switch (answer?.step) {
    case "asked":
      return "Choose Open System Settings in macOS's prompt, then turn on Mewla. No prompt? Press again.";
    case "add":
      return "Drag Mewla from the panel into the list in System Settings.";
    case "granted":
      return "";
    case "turn_on":
    default:
      return "Turn on Mewla in System Settings.";
  }
}

/** Another computer's Mac: its daemon asks macOS there, or opens the list there. */
export function remoteGuideLine(where: string): string {
  return `On ${where}, allow Mewla in macOS's prompt or turn it on in System Settings.`;
}

/** The guide is done once the daemon reads the grant in effect, or given and waiting for the restart it does itself. */
export function guideDone(state: GrantState | undefined): boolean {
  return state === "granted" || state === "restart";
}

/**
 * One guide at a time: each Allow or Fix takes a new turn, and what an earlier one answers late (the host's answer, a
 * daemon read) is dropped. A server switch ends the turn: the old server's grant is not the new one's.
 */
export class GuideTurns {
  private turn = 0;
  private server: string | null = null;

  start(serverId: string): number {
    this.server = serverId;
    return ++this.turn;
  }

  /** Whether `turn` is still the guide in progress, on `currentServerId`. */
  current(turn: number, currentServerId: string | null | undefined): boolean {
    return turn === this.turn && this.server !== null && currentServerId === this.server;
  }

  end(turn: number): void {
    if (turn === this.turn) this.server = null;
  }
}
