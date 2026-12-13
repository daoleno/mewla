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
  /** The host's id for this guide, to ask how it stands (`{guide}`); null from a host without one. */
  guide: number | null;
}

const STEPS: readonly GuideStep[] = ["asked", "turn_on", "add", "granted"];
const LISTED = ["granted", "off", "missing"] as const;

/** The host's answer, or null from a host that answers nothing (before this answer existed). */
export function guideAnswer(value: unknown): GuideAnswer | null {
  if (!value || typeof value !== "object") return null;
  const { step, listed } = value as { step?: unknown; listed?: unknown };
  if (typeof step !== "string" || !STEPS.includes(step as GuideStep)) return null;
  const { guide } = value as { guide?: unknown };
  return {
    step: step as GuideStep,
    listed: LISTED.find((id) => id === listed) ?? null,
    guide: typeof guide === "number" && Number.isSafeInteger(guide) ? guide : null,
  };
}

/** The permissions this Mac's host guides; any other (Chrome's extension) has its own way. */
export function guidedHere(permission: string | undefined): permission is "screen_recording" | "accessibility" {
  return permission === "screen_recording" || permission === "accessibility";
}

/**
 * The one thing left for the person, under the row they pressed, while the grant is not yet in effect. Empty once
 * macOS counts it (the daemon applies it by itself). A host that answered nothing: the list.
 */
export function guideLine(answer: Pick<GuideAnswer, "step"> | null): string {
  switch (answer?.step) {
    case "asked":
      return "Choose Open System Settings in macOS's prompt, then turn on Mewla.";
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

/**
 * The guide is done only once the daemon reads the grant in effect. Given and waiting for the daemon's own restart
 * (`restart`) is not yet: nothing that needs the grant (Screen's connection, an "allowed") goes ahead on it.
 */
export function guideDone(state: GrantState | undefined): boolean {
  return state === "granted";
}

/** The row's line while macOS counts the grant but this Mewla process cannot use it yet: Mewla restarts in place when
 * quiet (once), or the row's Restart Mewla does it; under a replaced app only a new start will. Never promised here. */
export const RESTARTING_LINE = "Allowed in macOS. It counts once Mewla restarts.";
/** After macOS's request, its prompt went (Deny, or dismissed) and System Settings is not open. */
export const PROMPT_GONE_LINE = "macOS's prompt closed. Open System Settings from Mewla's panel, then turn on Mewla.";
/** System Settings closed before the grant counted. */
export const SETTINGS_CLOSED_LINE = "System Settings closed before Mewla was allowed. Press again to open it.";

/** How the host's guide stands (`app.permissionGuide {guide}`), as it answers. */
export interface HostGuide {
  /** waiting (no panel yet), shown, given, closed (the person closed it, or the app), replaced (another guide), ended
   * (System Settings closed, or 15 minutes). */
  state: "waiting" | "shown" | "given" | "closed" | "replaced" | "ended";
  /** macOS's dialog is on screen. */
  dialog: boolean;
  /** System Settings' window is on screen. */
  settings: boolean;
}

const HOST_STATES: readonly HostGuide["state"][] = ["waiting", "shown", "given", "closed", "replaced", "ended"];

export function hostGuide(value: unknown): HostGuide | null {
  if (!value || typeof value !== "object") return null;
  const { state, dialog, settings } = value as { state?: unknown; dialog?: unknown; settings?: unknown };
  if (typeof state !== "string" || !HOST_STATES.includes(state as HostGuide["state"])) return null;
  return { state: state as HostGuide["state"], dialog: dialog === true, settings: settings === true };
}

/** What a guide's watch reads, each when the last read is back (never two at once). */
export interface GuideReaders<S> {
  /** The daemon's reading of the grant. Throws while the daemon is away (its restart): the watch reads again. */
  grant(): Promise<{ state: GrantState | undefined; status: S }>;
  /** The host's guide, or null where the host does not say. */
  host(): Promise<HostGuide | null>;
  /** Whether this is still the guide in progress: the same press, computer and entry, the entry still there. */
  current(): boolean;
  sleep(ms: number): Promise<void>;
  now(): number;
}

export interface GuideCallbacks<S> {
  /** The row's line changed (only while current). */
  line(text: string): void;
  /** The grant is in effect: once, while current. */
  given(status: S): void;
}

export type GuideEnd = "given" | "closed" | "replaced" | "stale" | "limit";

/**
 * Watches one guide until the daemon reads the grant in effect, then `given`, once. Reads one at a time (a slow read
 * delays the next; none pile up). Stops without a word as soon as it is no longer current (another press, another
 * computer, the entry gone) or the host says the person closed the panel or another guide replaced it: what comes back
 * late then changes nothing. A daemon away (restarting) is read again. The line follows what is on screen: restart
 * pending, macOS's prompt gone without System Settings, System Settings closed.
 */
export async function watchGuide<S>(
  answer: GuideAnswer | null,
  readers: GuideReaders<S>,
  callbacks: GuideCallbacks<S>,
  options: { every?: number; limit?: number } = {},
): Promise<GuideEnd> {
  const every = options.every ?? 1_500;
  const until = readers.now() + (options.limit ?? 15 * 60_000);
  let said = guideLine(answer);
  let dialogSeen = false;
  let settingsSeen = false;
  const say = (text: string) => {
    if (text === said) return;
    said = text;
    callbacks.line(text);
  };
  for (;;) {
    await readers.sleep(every);
    if (!readers.current()) return "stale";
    if (readers.now() > until) return "limit";
    const host = answer?.guide == null ? null : await readers.host().catch(() => null);
    if (!readers.current()) return "stale";
    if (host?.state === "closed" || host?.state === "replaced") return host.state;
    let read: { state: GrantState | undefined; status: S };
    try {
      read = await readers.grant();
    } catch {
      continue;
    }
    if (!readers.current()) return "stale";
    if (guideDone(read.state)) {
      // The read may have been out while the person closed the panel or pressed again: the host says, before anything
      // resumes. A host that names its guides but cannot say now has not said the guide goes on: ask again next time
      // (the limit ends it). An older host, naming none, is not asked: the grant alone, as before.
      if (answer?.guide != null) {
        let now: HostGuide | null;
        try {
          now = await readers.host();
        } catch {
          continue;
        }
        if (!readers.current()) return "stale";
        if (now?.state === "closed" || now?.state === "replaced") return now.state;
        if (!now) continue;
      }
      callbacks.given(read.status);
      return "given";
    }
    if (host?.dialog) dialogSeen = true;
    if (host?.settings) settingsSeen = true;
    if (read.state === "restart") say(RESTARTING_LINE);
    else if (host?.state === "ended" && settingsSeen) say(SETTINGS_CLOSED_LINE);
    else if (host?.settings) say(guideLine({ step: answer?.listed === "missing" && answer.step !== "asked" ? "add" : "turn_on" }));
    else if (answer?.step === "asked" && host && !host.dialog && (dialogSeen || host.state === "shown")) say(PROMPT_GONE_LINE);
  }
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
