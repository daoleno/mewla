import { signal, untracked } from "nsh";
import type { AgentDisplay, DisplayList } from "../../core/screen/screen";
import type { KeptPictures, Still } from "../../core/screen/still";

/**
 * The current computer's agent displays, as the floating screen last read them: empty elsewhere and until the first
 * read. A Worker's display lasts as long as its Session, so a page it left for the person (a sign-in) is here after its
 * turn ends; its Work card offers Screen from it.
 */
export const agentDisplays = signal<AgentDisplay[]>([]);

/** Whose screens have a kept picture (core/screen/still.ts). */
export const keptPictures = signal<readonly KeptPictures[]>([]);

/** The computer gives small pictures of its agents' screens, which the chats show; an older one does not. */
export const picturesGiven = signal(false);
export const standbyGiven = signal(false);

/** The Session whose chat is in front, with a card for its agent's screen: its terminal and a chat that can't be read have none. */
export const sessionChat = signal<string | null>(null);

/** What the computer's display list says, told to everything that shows an agent's screen. */
export function heardDisplays(list: DisplayList): void {
  agentDisplays.set(list.available ? list.displays : []);
  picturesGiven.set(Boolean(list.pictures));
  standbyGiven.set(list.available && list.standby === true);
  const kept = list.kept ?? [];
  if (JSON.stringify(kept) !== JSON.stringify(untracked(keptPictures))) keptPictures.set(kept);
}

/** Another computer: nothing of the last one's stays. */
export function forgetDisplays(): void {
  agentDisplays.set([]);
  keptPictures.set([]);
  picturesGiven.set(false);
  standbyGiven.set(false);
  seen.clear();
}

/** The Worker's display while it has something on it (a browser window or an app), or undefined. */
export function displayOfWorker(list: readonly AgentDisplay[], worker: string | undefined): AgentDisplay | undefined {
  if (!worker) return undefined;
  return list.find((display) => display.id === worker && ((display.browser ?? 0) > 0 || display.apps > 0));
}

/** The last picture seen of each card, so one drawn again shows it from its first frame. */
const seen = new Map<string, Still>();
const SEEN_MAX = 12;

export function seenStill(key: string): Still | null {
  return seen.get(key) ?? null;
}

export function noteStill(key: string, still: Still): void {
  seen.delete(key);
  seen.set(key, still);
  if (seen.size > SEEN_MAX) seen.delete(seen.keys().next().value!);
}
