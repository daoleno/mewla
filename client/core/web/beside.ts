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

/**
 * Mewla for Mac's inspector (client/DESIGN.md "The wide layout", the Mac's inspector; owner 12-16, option 1 of the Mac
 * redesign): the thread stays in the middle and whatever the person opens, a Work, a Session or a preview, stands at
 * its right. Its minimum is narrower than the browser's preview (a 1280 window with the 280 pane has 992 for both), so
 * the owner's own window gets the three columns. Under `INSPECTOR_SPLIT_MIN` the inspector floats over the thread's
 * right side instead.
 */
export const INSPECTOR_SPLIT = { thread: 480, handle: 8, inspector: 440, float: 440 } as const;
export const INSPECTOR_SPLIT_MIN = INSPECTOR_SPLIT.thread + INSPECTOR_SPLIT.handle + INSPECTOR_SPLIT.inspector;

/** A page the Mac's inspector holds besides the previews: a Work, a Session (never Brain's own terminal: its chat is the thread). */
export function isInspectorPage(route: (Page & { brain?: unknown }) | undefined): boolean {
  if (!route) return false;
  if (route.name === "workDetail" || route.name === "workThing") return true;
  return route.name === "session" && !route.brain;
}

/** What opens beside the thread: a preview, and on the Mac (`inspector`) a Work or a Session too. */
export function isBesidePage(route: (Page & { brain?: unknown }) | undefined, inspector = false): boolean {
  return isPreview(route) || (inspector && isInspectorPage(route));
}

/** Where the preview's share of the split is kept on this device (the handle dragged). */
export const PREVIEW_SHARE_KEY = "mewla.wide.previewShare";

type Page = { name: string; file?: unknown; brain?: unknown };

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
export function opensBeside(route: Page | undefined, split = true, inspector = false): boolean {
  return split && isBesidePage(route, inspector);
}

/** Pages opened together stand beside Brain when every one is a preview. */
export function allBeside(routes: readonly Page[], split: boolean, inspector = false): boolean {
  return split && routes.length > 0 && routes.every((route) => isBesidePage(route, inspector));
}

/** The beside pane shows: the split is up, Brain is the page on the stack and a preview is open. */
export function besideShows(split: boolean, mainLength: number, besideLength: number): boolean {
  return split && mainLength === 1 && besideLength > 0;
}

/**
 * Crossing into the split: the previews above Brain move into the beside pane; null when nothing moves (Brain alone,
 * a page that covers both).
 */
export function intoBeside<R extends Page>(main: readonly R[], inspector = false): { main: R[]; beside: R[] } | null {
  if (main.length < 2 || !allBeside(main.slice(1), true, inspector)) return null;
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
export function crossBeside<R extends Page>(split: boolean, main: readonly R[], beside: readonly R[], inspector = false): { main: R[]; beside: R[] } {
  if (split && beside.length > 0 && allBeside(beside, true, inspector)) return { main: [...main], beside: [...beside] };
  const stack = outOfBeside(main, beside) ?? [...main];
  if (!split) return { main: stack, beside: [] };
  return intoBeside(stack, inspector) ?? { main: stack, beside: [] };
}

/**
 * The inspector's page on the whole window (the expand button, ⌥⌘↩): the stack becomes Brain › the inspector's pages,
 * and the inspector is empty. Back to the inspector (contract, Esc) is `intoBeside` of that stack.
 */
export function enlargedBeside<R extends Page>(main: readonly R[], beside: readonly R[]): R[] | null {
  if (beside.length === 0 || main.length !== 1) return null;
  return [main[0]!, ...beside];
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
export function previewSplit(pane: number, share: number, mins: { thread: number; preview: number } = PREVIEW_SPLIT): { thread: number; preview: number } {
  const room = Math.max(0, pane - PREVIEW_SPLIT.handle);
  const most = Math.max(0, room - mins.thread);
  const preview = Math.round(Math.min(most, Math.max(mins.preview, room * clampShare(share))));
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
export function shareOf(pane: number, width: number, mins: { thread: number; preview: number } = PREVIEW_SPLIT): number {
  const room = pane - PREVIEW_SPLIT.handle;
  if (room <= 0) return PREVIEW_SPLIT.share;
  const most = Math.max(mins.preview, room - mins.thread);
  const held = Math.min(most, Math.max(mins.preview, width));
  return clampShare(Math.round((held / room) * 1000) / 1000);
}
