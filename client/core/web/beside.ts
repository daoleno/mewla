/**
 * Beside (client/DESIGN.md "The wide layout"): on a desktop or browser window the right pane splits while a preview is
 * open. Brain's thread has the pane until a preview opens (a file a chat names, a Work file, a file of Brain's
 * workspace); the preview then stands beside the thread, the person keeps reading and typing, and closing it gives the
 * thread its width back. Pure, so the shell, the URL and the tests agree.
 */

/**
 * The preview split (11-27, the owner: "use the right side for previews"): Brain's thread keeps at least 480 (a
 * phone's column and its margins), the handle between them 8, the preview at least 540 (a PDF page or a page's
 * narrow layout still reads). A new split gives the preview 55 % of the room; the handle moves it in steps of 16.
 */
export const PREVIEW_SPLIT = { thread: 480, handle: 8, preview: 540, share: 0.55, step: 16 } as const;

/** From this right pane the preview opens beside the thread: a 1366 browser window (1046), a Mac window from 1308 with its 280 pane. */
export const PREVIEW_BESIDE_MIN_WIDTH = PREVIEW_SPLIT.thread + PREVIEW_SPLIT.handle + PREVIEW_SPLIT.preview;

/** Where the preview's share of the split is kept on this device (the handle dragged). */
export const PREVIEW_SHARE_KEY = "mewla.wide.previewShare";

type Page = { name: string; file?: unknown };

/** A preview: a file a chat names, a Work file, or one file of Brain's workspace (a Work result's file). Not a folder's list. */
export function isPreview(route: Page | undefined): boolean {
  if (!route) return false;
  if (route.name === "files-workspace") return typeof route.file === "string" && route.file !== "";
  return route.name === "files-preview" || route.name === "workFile";
}

/** The split: a desktop or browser window (never a phone or a tablet's native stack), wide, with a right pane of 1028 or more. */
export function besideSplit(input: { desktop: boolean; wide: boolean; rightPane: number }): boolean {
  return input.desktop && input.wide && input.rightPane >= PREVIEW_BESIDE_MIN_WIDTH;
}

/** Whether a page opens beside Brain in this split: a preview. Everything else (a Session, a Work, Settings, Calendar, the computer page) covers both. */
export function opensBeside(route: Page | undefined, split = true): boolean {
  return split && isPreview(route);
}

/** Pages opened together stand beside Brain when every one is a preview. */
export function allBeside(routes: readonly Page[], split: boolean): boolean {
  return split && routes.length > 0 && routes.every(isPreview);
}

/** The beside pane shows: the split is up, Brain is the page on the stack and a preview is open. */
export function besideShows(split: boolean, mainLength: number, besideLength: number): boolean {
  return split && mainLength === 1 && besideLength > 0;
}

/**
 * Crossing into the split: the previews above Brain move into the beside pane; null when nothing moves (Brain alone,
 * a page that covers both).
 */
export function intoBeside<R extends Page>(main: readonly R[]): { main: R[]; beside: R[] } | null {
  if (main.length < 2 || !allBeside(main.slice(1), true)) return null;
  return { main: [main[0]!], beside: main.slice(1) };
}

/**
 * Leaving the split: what the beside pane holds goes back on the one stack above Brain, as a phone would have it;
 * null when it holds nothing. A page already over Brain (Settings) keeps the stack: the beside pages close.
 */
export function outOfBeside<R extends Page>(main: readonly R[], beside: readonly R[]): R[] | null {
  if (beside.length === 0) return null;
  if (main.length > 1) return null;
  return [main[0]!, ...beside];
}

/**
 * The window crosses the gate (a resize, the left pane's handle): the stack over Brain and the beside pages after it.
 * Previews stand beside while the split is up; leaving it puts them on the stack over Brain, and entering it moves the
 * previews over Brain beside it.
 */
export function crossBeside<R extends Page>(split: boolean, main: readonly R[], beside: readonly R[]): { main: R[]; beside: R[] } {
  if (split && beside.length > 0 && allBeside(beside, true)) return { main: [...main], beside: [...beside] };
  const stack = outOfBeside(main, beside) ?? [...main];
  if (!split) return { main: stack, beside: [] };
  return intoBeside(stack) ?? { main: stack, beside: [] };
}

/** The same place: a preview opened again is not a second entry. */
export function samePage(a: unknown, b: unknown): boolean {
  return JSON.stringify(a) === JSON.stringify(b);
}

/**
 * What the beside pane holds once `opened` opens in it from Brain, a card, a row or the palette: a preview over a
 * preview goes on top, so Back returns to the first (the same one again changes nothing); anything else replaces what
 * stands there.
 */
export function openedBeside<R extends Page>(beside: readonly R[], opened: readonly R[]): R[] {
  const top = beside.at(-1);
  if (opened.length === 1 && top && isPreview(top) && isPreview(opened[0])) {
    return samePage(top, opened[0]) ? [...beside] : [...beside, opened[0]!];
  }
  return [...opened];
}

/** The routes a URL, the tab title and the left pane's selection read: Brain › what stands beside it, or the stack. */
export function shownRoutes<R extends Page>(main: readonly R[], beside: readonly R[], split: boolean): readonly R[] {
  return split && main.length === 1 && beside.length > 0 ? [main[0]!, ...beside] : main;
}

/**
 * The preview split's two widths in a right pane of `pane` (less a docked screen's strip): the preview takes `share`
 * of the room, never less than 540 or more than leaves the thread 480; a pane too small for both is the thread's
 * minimum and what is left.
 */
export function previewSplit(pane: number, share: number): { thread: number; preview: number } {
  const room = Math.max(0, pane - PREVIEW_SPLIT.handle);
  const most = Math.max(0, room - PREVIEW_SPLIT.thread);
  const preview = Math.round(Math.min(most, Math.max(PREVIEW_SPLIT.preview, room * clampShare(share))));
  return { thread: room - preview, preview };
}

/** A share kept or dragged to: between 10 % and 90 % (the widths' own limits apply at layout); the default when it is not a number. */
export function clampShare(share: number): number {
  if (!Number.isFinite(share)) return PREVIEW_SPLIT.share;
  return Math.min(0.9, Math.max(0.1, share));
}

/** The share a saved value gives: the default when nothing (or nothing numeric) was saved. */
export function storedShare(raw: string | null | undefined): number {
  const value = raw == null || raw.trim() === "" ? NaN : Number(raw);
  return clampShare(value);
}

/** The share a preview `width` makes of a right pane of `pane`, held to the widths the split allows (the handle dragged or stepped). */
export function shareOf(pane: number, width: number): number {
  const room = pane - PREVIEW_SPLIT.handle;
  if (room <= 0) return PREVIEW_SPLIT.share;
  const most = Math.max(PREVIEW_SPLIT.preview, room - PREVIEW_SPLIT.thread);
  const held = Math.min(most, Math.max(PREVIEW_SPLIT.preview, width));
  return clampShare(Math.round((held / room) * 1000) / 1000);
}
