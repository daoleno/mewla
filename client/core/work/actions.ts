import type { BrainWorkSlip } from "./surface";
import type { BrainWorkUserActionKind } from "./types";

/**
 * What you can do with a Work, by where it stands. One table, read by the
 * slip (the first, primary actions inline) and by its detail sheet (all of
 * them), so a state never offers a dead end. Talking about it is Brain chat's: the page's Ask Brain opens it with the
 * Work attached (owner 12-09), never an action here.
 *
 * - answer: send a choice to Brain as the Work's reply
 * - open: open the Worker Session
 * - close / dismiss / stop: close the Work as the user (done / not needed / stop the Worker)
 * - snooze: hide it from Needs you for an hour
 * - read: mark a closed Work's result read so it leaves
 */
export type BrainWorkActionKind =
  | "answer"
  | "open"
  | "close"
  | "dismiss"
  | "stop"
  | "snooze"
  | "read";

export type BrainWorkAction = {
  kind: BrainWorkActionKind;
  label: string;
  /** For answer: the choice sent as the reply. */
  text?: string;
  primary?: boolean;
  /** For answer: the choice Brain recommends ("Brain's pick"). */
  pick?: boolean;
  /** Ask before doing it; the confirm says what will happen. */
  confirm?: string;
};

export function brainWorkActions(slip: BrainWorkSlip): BrainWorkAction[] {
  if (slip.closed) {
    return [
      { kind: "read", label: "Mark reviewed", primary: true },
    ];
  }
  if (slip.question) {
    // Brain's pick leads when there is one, else the first choice, as before.
    const choices = (slip.choices ?? []).map<BrainWorkAction>((choice, index) => ({
      kind: "answer",
      label: choice,
      text: choice,
      primary: slip.recommended ? choice === slip.recommended : index === 0,
      pick: choice === slip.recommended || undefined,
    }));
    return [
      ...choices,
      { kind: "snooze", label: "Snooze 1 hour" },
      { kind: "dismiss", label: "Not needed anymore", confirm: "Brain stops this Work and won't bring it up again." },
    ];
  }
  if (slip.stuck === "outcome_unknown") {
    return [
      { kind: "close", label: "Close it", confirm: "Close this Work as done. Brain won't check it." },
      { kind: "dismiss", label: "Not needed anymore", confirm: "Brain stops this Work and won't bring it up again." },
    ];
  }
  if (slip.status === "failed") {
    return [
      { kind: "dismiss", label: "Dismiss", confirm: "Brain stops this Work and won't retry it." },
    ];
  }
  if (slip.stuck === "no_decision" || slip.group === "back") {
    return [
      { kind: "close", label: "Accept", primary: true },
      { kind: "dismiss", label: "Not needed anymore", confirm: "Brain stops this Work and won't bring it up again." },
    ];
  }
  if (slip.group === "running") {
    const open: BrainWorkAction[] = slip.sessionId ? [{ kind: "open", label: "Open Worker", primary: true }] : [];
    // The daemon stops only a Work whose Attempt runs in a delegated Worker. Calendar, not Brain, runs a
    // Calendar run's Worker: Stop would cancel Brain's Work and leave the run going.
    const stop: BrainWorkAction[] = slip.stoppable && !slip.calendar
      ? [{ kind: "stop", label: "Stop", confirm: "The Worker is closed and its Work cancelled. Unsaved work in it is lost." }]
      : [];
    // Snoozed, it stays out of Needs you for the hour if it comes to need you (SPEC §11 Work detail).
    return [...open, { kind: "snooze", label: "Snooze 1 hour" }, ...stop];
  }
  if (slip.group === "queued" || slip.group === "waiting") {
    // Nothing here asks for you, so the slip stays quiet; its sheet has these.
    return [
      { kind: "snooze", label: "Snooze 1 hour" },
      { kind: "dismiss", label: "Not needed anymore", confirm: "Brain stops this Work and won't bring it up again." },
    ];
  }
  return [
    { kind: "dismiss", label: "Not needed anymore", confirm: "Brain stops this Work and won't bring it up again." },
  ];
}

/** The daemon action behind a slip action, when there is one. */
export function brainWorkUserAction(kind: BrainWorkActionKind): BrainWorkUserActionKind | null {
  switch (kind) {
    case "answer":
      return "reply";
    case "close":
    case "dismiss":
    case "stop":
    case "snooze":
      return kind;
    default:
      return null;
  }
}

/** Snooze's length: the computer ends it on its own clock (SPEC "Snooze 1 hour"). */
export const BRAIN_WORK_SNOOZE_SECONDS = 3600;
