import { computed, platform, safeArea, signal, Storage, untracked, windowSize } from "nsh";
import { LEFT_HIDDEN_KEY, RIGHT_HIDDEN_KEY, storedHidden, type PaneSide } from "../../core/shell/panes";
import { isAvailable as mobile } from "nsh/mobile";
import { railEdge } from "../../core/shell/rail";
import { phoneLayout, touchLayout, type LayoutDevice } from "../../core/shell/capsule";
import { chosenPaneWidth, clampPaneWidth, defaultPaneWidth, MAC_PANE_WIDTH, nextWide, WIDE_MIN_WIDTH, PANE_WIDTH, PANE_WIDTH_KEY, showsListDetail } from "../../core/web/places";
import { isMacApp } from "../mac/app";
import { besideSplit, PREVIEW_BESIDE_MIN_WIDTH, PREVIEW_SHARE_KEY, previewSplit, storedShare } from "../../core/web/beside";

/**
 * The window's width less what the system draws at its sides (the iPhone Duo's 84 pt side bar, a phone's cutout
 * on its side): the room the panes share. The shell pads its row by the same insets.
 */
export const usableWidth = computed(() => windowSize().width - safeArea().left - safeArea().right);

/**
 * The wide layout (soft-final SPEC §14, client/DESIGN.md "The wide layout"): from 1024 pt of usable width, or 760
 * on its side (an open foldable held like a book), the tray is a left pane beside the one stack, on every device:
 * a browser, a tablet in landscape, an open iPhone Duo or Android foldable. One tree either way: crossing the gate
 * (a resize, a turn, a fold) only adds or removes the pane.
 */
let lastWide: { wide: boolean; width: number } | null = null;
export const wide = computed(() => {
  const width = usableWidth();
  // A Mac window is wide from 1024 only (DESIGN-MAC.md §2.3): under it the one column with the capsule header
  // (w-small). The foldable's "760 on its side" is a turned device; a Mac window wider than tall is not one.
  if (isMacApp()) return width >= WIDE_MIN_WIDTH;
  // A height-only shrink at the same width (Android 14 resizing over the keyboard) keeps the pane (core/web/places.ts nextWide).
  const now = nextWide(lastWide, { width, height: windowSize().height });
  lastWide = { wide: now, width };
  return now;
});

const device = (): LayoutDevice => ({ idiom: platform.idiom, desktop: platform.desktop, nativeMobile: mobile });
/** The phone's layout (core/shell/capsule.ts `phoneLayout`): the capsule header, its insets, the floating tray. A phone, native or its browser. */
export const onPhoneLayout = (): boolean => phoneLayout(device());
/** A touch device's pane and split rules (core/shell/capsule.ts `touchLayout`): the native apps and a phone's or a tablet's browser. */
export const onTouchLayout = (): boolean => touchLayout(device());

/**
 * The edge of the system's vertical bar Mewla's buttons sit in (client/DESIGN.md "The side rail"), or null: an
 * iPhone with a side inset of the bar's width on one side (the iPhone Duo's cover screen, its inner screen on its
 * side). Never Android, the web or a phone's cutout. Every page header and the rail itself follow this one value.
 */
export const rail = computed(() => railEdge({ os: platform.os, phone: onPhoneLayout(), safe: safeArea() }));

/** The left pane's widths: the Mac's are narrower (DESIGN-MAC.md §2.3). */
export const paneRange = isMacApp() ? MAC_PANE_WIDTH : PANE_WIDTH;
/** The width the person chose on the handle (dragged or stepped, kept on this device), or null: the default. */
const paneChosen = signal<number | null>(null);
/** The left pane's width: the one chosen, else the default for this window (`defaultPaneWidth`, craft V09). */
export const paneWidth = computed(() => paneChosen() ?? defaultPaneWidth({ usable: usableWidth(), besideMin: onTouchLayout() ? undefined : PREVIEW_BESIDE_MIN_WIDTH }, paneRange));
let paneWidthRead = false;
/** Reads the saved width once (the shell's first render). */
export function loadPaneWidth(): void {
  if (paneWidthRead) return;
  paneWidthRead = true;
  void Storage.getItem(PANE_WIDTH_KEY).then((raw) => paneChosen.set(chosenPaneWidth(raw, paneRange))).catch(() => {});
}
/** The width while the handle moves: shown, not kept until it lets go (`setPaneWidth`). */
export function dragPaneWidth(value: number): void {
  paneChosen.set(clampPaneWidth(value, paneRange));
}
export function setPaneWidth(value: number): void {
  const width = clampPaneWidth(value, paneRange);
  paneChosen.set(width);
  void Storage.setItem(PANE_WIDTH_KEY, String(width)).catch(() => {});
}
/** Back to the window's default (a double click or double tap on the handle): nothing kept. */
export function resetPaneWidth(): void {
  paneChosen.set(null);
  void Storage.removeItem(PANE_WIDTH_KEY).catch(() => {});
}

/**
 * A desktop window or a desktop browser in the wide layout: where the person may hide the left pane and the right
 * column (core/shell/panes.ts). A phone and a tablet keep their navigation as it is.
 */
export const desktopFrame = computed(() => wide() && !onTouchLayout());
/** The person hid the left pane, or the right column (kept on this device; a narrow window never writes them). */
export const leftHidden = signal(false);
export const rightHidden = signal(false);
let paneChoicesRead = false;
/** Reads the kept choices once (the shell's first render). */
export function loadPaneChoices(): void {
  if (paneChoicesRead) return;
  paneChoicesRead = true;
  void Storage.getItem(LEFT_HIDDEN_KEY).then((raw) => leftHidden.set(storedHidden(raw))).catch(() => {});
  void Storage.getItem(RIGHT_HIDDEN_KEY).then((raw) => rightHidden.set(storedHidden(raw))).catch(() => {});
}
/** Hides or shows a pane, and keeps the choice. */
export function setPaneHidden(side: PaneSide, hidden: boolean): void {
  const choice = side === "left" ? leftHidden : rightHidden;
  if (untracked(choice) === hidden) return;
  choice.set(hidden);
  const key = side === "left" ? LEFT_HIDDEN_KEY : RIGHT_HIDDEN_KEY;
  void (hidden ? Storage.setItem(key, "1") : Storage.removeItem(key)).catch(() => {});
}
/** The left pane is laid out: the wide layout, unless the person hid it on a desktop window. */
export const leftShown = computed(() => wide() && !(desktopFrame() && leftHidden()));
/** The right column is hidden by the person (a desktop window): the previews stay beside Brain, not drawn. */
export const rightTucked = computed(() => desktopFrame() && rightHidden());

/** The right pane's width (the whole window on a phone), as laid out: what list + detail follows. */
export const rightPaneWidth = signal(0);
/** The right pane's height, as laid out: what a screen below a preview shares (core/screen/dock.ts). */
export const rightPaneHeight = signal(0);

/** The one stack's width: the right pane as laid out, else the window less the tray's pane. */
export const stackWidth = computed(() => rightPaneWidth() || usableWidth() - (leftShown() ? paneWidth() : 0));

/** How many floating screens are up (0 or 1): while one is, its slot is kept free of the page (ui/shell/screenSlot.ts). */
export const floatsShown = signal(0);

/** A list page shows the item it opens beside it (Git review › diff, Files › file): wide, with a right pane of 880 pt or more. */
export const listDetail = computed(() => showsListDetail({ wide: wide(), paneWidth: stackWidth() }));

/**
 * Beside (core/web/beside.ts): a desktop or browser window with a right pane of 1028 or more splits it while a preview
 * is open, Brain's thread at its left and the preview at its right. Never on iOS or Android: their stack is the system's.
 */
export const beside = computed(() => besideSplit({ desktop: !onTouchLayout(), wide: wide(), rightPane: stackWidth() }));

/** The preview's share of the split (its handle dragged), kept on this device. */
export const previewShare = signal<number>(storedShare(null));
let previewShareRead = false;
/** Reads the saved share once (the shell's first render). */
export function loadPreviewShare(): void {
  if (previewShareRead) return;
  previewShareRead = true;
  void Storage.getItem(PREVIEW_SHARE_KEY).then((raw) => previewShare.set(storedShare(raw))).catch(() => {});
}
export function setPreviewShare(value: number): void {
  previewShare.set(value);
  void Storage.setItem(PREVIEW_SHARE_KEY, String(value)).catch(() => {});
}

/** The room the split shares: the whole right pane (a screen up while a preview shows stands below the preview, ui/shell/screenSlot.ts). */
export const splitRoom = computed(() => stackWidth());

/** The preview split's widths: the thread's and the preview's (core/web/beside.ts previewSplit). */
export const previewWidths = computed(() => previewSplit(splitRoom(), previewShare()));
