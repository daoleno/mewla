import { computed, signal, Storage } from "nsh";
import { SCREEN_SHARE_KEY, SCREEN_SLOT, SCREEN_WIDTH_KEY, screenSlot as slotOf, storedScreenShare, storedWidth, type ScreenSlot } from "../../core/screen/dock";
import { isPreview } from "../../core/web/beside";
import { desktopFrame, floatsShown, rightPaneHeight, rightTucked, stackWidth, wide } from "./layout";
import { besideOpen, besideShown, nav } from "./nav";

/** The strip's width the person chose with its handle (kept on this device), or null: the default. */
export const screenWidth = signal<number | null>(null);
/** The share of a preview's column the screen below it takes (its handle moved, kept on this device). */
export const screenShare = signal<number>(SCREEN_SLOT.share);

let read = false;
/** Reads what was kept, once (the shell's first render). */
export function loadScreenSlot(): void {
  if (read) return;
  read = true;
  void Storage.getItem(SCREEN_WIDTH_KEY).then((raw) => screenWidth.set(storedWidth(raw))).catch(() => {});
  void Storage.getItem(SCREEN_SHARE_KEY).then((raw) => screenShare.set(storedScreenShare(raw))).catch(() => {});
}

export function keepScreenWidth(width: number | null): void {
  screenWidth.set(width);
  void (width == null ? Storage.removeItem(SCREEN_WIDTH_KEY) : Storage.setItem(SCREEN_WIDTH_KEY, String(width))).catch(() => {});
}

export function keepScreenShare(share: number): void {
  screenShare.set(share);
  void Storage.setItem(SCREEN_SHARE_KEY, String(share)).catch(() => {});
}

/** A preview is the page the person sees: beside Brain's thread, or on top of the stack. */
export const previewShows = computed(() => {
  if (besideShown()) return true;
  const routes = nav.routes();
  return routes.length > 1 && isPreview(routes.at(-1));
});

/** A preview stands beside Brain (shown, or in the right column the person hid), or is the page on the stack. */
const previewOpen = computed(() => {
  if (besideOpen()) return true;
  const routes = nav.routes();
  return routes.length > 1 && isPreview(routes.at(-1));
});

/** A screen that comes up on this window has a slot of its own (it would not float in a corner): the right column's. */
export const screenDockable = computed(
  () => slotOf({ wide: wide(), shown: true, preview: previewOpen(), pane: stackWidth(), height: rightPaneHeight(), width: screenWidth(), share: screenShare() }) !== null,
);

/** How many screens are up for the page shown, docked or tucked away (ScreenFloatHost counts them). */
export const screensUp = signal(0);
/** One of them asks for the person (Phone use's hand-off): hidden in the right column, its toggle says so. */
export const screenAsking = signal(false);

/**
 * The person hid the right column on a desktop window and a screen would stand in it: it is not drawn (its window
 * waits, not over the thread) until the column shows again. A screen that floats in a corner is not the column's.
 */
export const screenTucked = computed(() => desktopFrame() && rightTucked() && screenDockable());

/** Where an agent's screen stands on this window (core/screen/dock.ts), or null: it floats in a corner. */
export const screenSlot = computed<ScreenSlot | null>(
  () => slotOf({ wide: wide(), shown: floatsShown() > 0, preview: previewShows(), pane: stackWidth(), height: rightPaneHeight(), width: screenWidth(), share: screenShare() }),
  { equals: (a, b) => a === b || (a?.kind === b?.kind && (a?.kind === "strip" ? a.width === (b as typeof a).width : a?.height === (b as { height: number } | null)?.height)) },
);
