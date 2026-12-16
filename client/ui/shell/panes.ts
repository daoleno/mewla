import { computed, platform, signal, untracked, type Signal } from "nsh";
import { panes, rightColumn, type PaneSide } from "../../core/shell/panes";
import { STRIP } from "../../core/mac/strip";
import { desktopFrame, leftHidden, macNarrow, rightHidden, setPaneHidden, wide } from "./layout";
import { besideOpen } from "./nav";
import { screenDockable, screensUp } from "./screenSlot";

/**
 * The desktop window's side panes as the person left them (core/shell/panes.ts): which are laid out and which
 * toggles are drawn. The left pane's own gate is `leftShown` (ui/shell/layout.ts), the beside pane's `besideShown`
 * (ui/shell/nav.ts) and the screen's `screenTucked` (ui/shell/screenSlot.ts); this joins them for the toggles.
 *
 * What the right column holds (shown or hidden) comes first: where its toggle stands, in the preview's header or over
 * the strip. (A computed is read when it is made, so the one it reads is defined above it.)
 */
export const rightHolds = computed(() => rightColumn({ previews: besideOpen(), screen: screensUp() > 0 && screenDockable() }));

export const paneState = computed(() =>
  panes({ desktop: desktopFrame(), wide: wide(), leftHidden: leftHidden(), rightHidden: rightHidden(), right: rightHolds(), leftRoom: !macNarrow() }),
);

/** The top bar's height the toggles share with the pages' headers: the Mac window's strip (core/mac/strip.ts), else 52. */
export const toolbarHeight = (): number => (platform.os === "macos" ? STRIP.height : 52);

/** Whether the keyboard focus is in each pane (their onFocusIn / onFocusOut). */
export const focusIn: Record<PaneSide, Signal<boolean>> = { left: signal(false), right: signal(false) };
/**
 * Whether the keyboard focus is in the agent's screen window (its title, Hide, Open, ⋯). It is the right column's
 * only while the screen stands in the column's slot (`screenDockable`): hidden with it, the focus goes to the toggle.
 * A window floating in a corner stays, and the focus stays in it.
 */
export const screenFocused = signal(false);
/** A toggle had the focus when it acted: the toggle drawn next (it moves between headers) takes it. */
export const toggleFocused: Record<PaneSide, Signal<boolean>> = { left: signal(false), right: signal(false) };
/** The side whose toggle takes the focus once it is drawn: its pane went with the focus in it, or its toggle moved. */
export const focusToggle = signal<PaneSide | null>(null);

/** Hides or shows a pane (its toggle, its key, its menu item, the palette). The focus never stays in a pane that went. */
export function togglePane(side: PaneSide): void {
  const state = untracked(paneState);
  if (side === "left" ? !state.leftToggle : !state.rightToggle) return;
  const hiding = side === "left" ? state.left : state.right;
  const inScreen = side === "right" && untracked(screenFocused) && untracked(screenDockable);
  const hadFocus = untracked(toggleFocused[side]) || (hiding && (untracked(focusIn[side]) || inScreen));
  setPaneHidden(side, hiding);
  if (hadFocus) focusToggle.set(side);
}
