import { cleanup, untracked } from "nsh";

/**
 * What a restart of the app's code would lose or cut and the person would notice: text typed in a field, files attached
 * or uploading, a terminal or a screen in use. Whoever keeps such a thing says so here (`holdsApp`), and the app does
 * not start itself again as a newer package meanwhile (client/ui/update/packageUpdate.ts). Drafts are kept across
 * starts too, but a field that comes back without its cursor and keyboard is still in the way. Every file with an
 * `<Input` is checked to say so (client/core/heldFields.test.ts).
 */
interface Holder {
  held: () => boolean;
  /** Kept on the phone and there again after the restart: in the way of one by itself, nothing the person's own loses. */
  kept: boolean;
}
const holders = new Set<Holder>();

/** `held` answers for as long as the component (or effect) that says it lives. */
export function holdsApp(held: () => boolean, options: { kept?: boolean } = {}): void {
  const holder = { held, kept: options.kept === true };
  holders.add(holder);
  cleanup(() => holders.delete(holder));
}

/** Text the person typed and has not sent or cleared; `kept`: a chat's draft. */
export function holdsText(text: () => string | undefined, options: { kept?: boolean } = {}): void {
  holdsApp(() => Boolean(text()?.trim()), options);
}

/** Holds the app until `work` settles: the person is away finishing it (a sign-in in the browser). */
export async function holdingApp<T>(work: Promise<T>): Promise<T> {
  const holder = { held: () => true, kept: false };
  holders.add(holder);
  try {
    return await work;
  } finally {
    holders.delete(holder);
  }
}

export function appHeld(): boolean {
  return untracked(() => [...holders].some((holder) => holder.held()));
}

/** A restart now would lose something for good: an attachment, an unsaved edit, a terminal in use. */
export function restartLoses(): boolean {
  return untracked(() => [...holders].some((holder) => !holder.kept && holder.held()));
}

let cameAt = -Infinity;
/** The app was opened for something: a notification, a link, a shared file (whatsnew/state.ts `openedForSomething`). */
export function cameForSomething(): void {
  cameAt = Date.now();
}
/** The person came back for something, `ms` ago at most. */
export function cameForSomethingWithin(ms: number): boolean {
  return Date.now() - cameAt <= ms;
}
