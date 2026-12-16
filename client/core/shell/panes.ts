/**
 * The desktop window's two side panes, each hidden and shown by the person (client/DESIGN.md "The wide layout",
 * Hiding the panes): the left pane (the tray) and the right column (the previews beside Brain's thread, and an agent's
 * screen in its slot). Pure, so the shell, the keys, the menus and the tests agree.
 *
 * - Hidden is the person's choice, kept on the device. A window too narrow for a pane leaves it out by itself (the
 *   wide gate, the split's gate): that never writes the choice, and the pane comes back as the person left it.
 * - Hiding is not closing: what the pane holds (the tray's scroll, the previews and their stack, a screen) is kept,
 *   and showing it again brings it back as it was. × still closes the previews.
 * - Only the desktops and a desktop browser: a phone and a tablet keep their navigation as it is.
 */

/** Where each choice is kept on this device. */
export const LEFT_HIDDEN_KEY = "mewla.wide.leftHidden";
export const RIGHT_HIDDEN_KEY = "mewla.wide.rightHidden";

/** A kept choice: hidden only when "1" was kept. */
export function storedHidden(raw: string | null | undefined): boolean {
  return raw === "1";
}

export type PaneSide = "left" | "right";

/** What the right column holds while it shows: the previews beside the thread, else an agent's screen in its strip. */
export type RightColumn = "preview" | "screen" | null;

export interface RightColumnInput {
  /** Previews are open beside Brain and Brain is the page (the split is up): `besideShows`. */
  previews: boolean;
  /** An agent's screen is up for the page shown and has a slot on this window (it would not float in a corner). */
  screen: boolean;
}

/** What the right column holds, hidden or not; null when there is nothing for it to show. */
export function rightColumn(input: RightColumnInput): RightColumn {
  if (input.previews) return "preview";
  return input.screen ? "screen" : null;
}

export interface PanesInput {
  /** A desktop window or a desktop browser (not a phone or a tablet): `!touchLayout`. */
  desktop: boolean;
  /** The wide layout (the left pane has room). */
  wide: boolean;
  leftHidden: boolean;
  rightHidden: boolean;
  /** What the right column would hold. */
  right: RightColumn;
  /** The window has room for the left pane (false: a Mac window under 1024, whose pane is the icon rail). Default true. */
  leftRoom?: boolean;
}

export interface Panes {
  /** The left pane is laid out. */
  left: boolean;
  /** The right column is laid out. */
  right: boolean;
  /** The left pane's toggle is drawn (shown or hidden, the pane can come back). */
  leftToggle: boolean;
  /** The right column's toggle is drawn: there is something for it to show. */
  rightToggle: boolean;
}

/** Which panes are laid out, and which toggles are drawn. */
export function panes(input: PanesInput): Panes {
  const own = input.desktop && input.wide;
  const room = input.leftRoom ?? true;
  return {
    left: input.wide && room && !(own && input.leftHidden),
    right: input.right !== null && !(own && input.rightHidden),
    leftToggle: own && room,
    rightToggle: own && input.right !== null,
  };
}

/** The toggle's words: its tooltip, its accessible name and its menu item. */
export function paneToggleLabel(side: PaneSide, hidden: boolean, macApp = false): string {
  // On Mewla for Mac the right column is the inspector (a Work, a Session, a preview beside the thread).
  if (macApp && side === "right") return `${hidden ? "Show" : "Hide"} inspector`;
  return `${hidden ? "Show" : "Hide"} ${side} pane`;
}

/** The keys (nsh/keymap): ⌘\ and ⇧⌘\ on a Mac, Ctrl+\ and Ctrl+Shift+\ elsewhere. Never Ctrl+Alt (AltGr on Windows). */
export const PANE_KEYS: Readonly<Record<PaneSide, string>> = { left: "mod+\\", right: "mod+shift+\\" };

/**
 * Mewla for Mac's inspector (client/DESIGN.md "The wide layout", the Mac's inspector): ⌥⌘0 shows or hides it (Xcode's
 * key for its inspector; the right column's toggle, as ⇧⌘\ is), ⌥⌘↩ puts its page on the whole window, and Esc on
 * that page puts it back.
 */
export const INSPECTOR_KEY = "mod+alt+0";
export const ENLARGE_KEY = "mod+alt+enter";

/** Mewla for Mac's View menu gives the left pane the Mac's own key: ⌃⌘S (Hide/Show Sidebar, DESIGN-MAC.md §2.3); ⌘\ works there too. */
export const MAC_LEFT_PANE_KEY = "ctrl+cmd+s";

/** The key the person is shown for a side (tooltip, palette, shortcuts sheet, menu): on Mewla for Mac the left pane's is ⌃⌘S. */
export function paneKey(side: PaneSide, macApp: boolean): string {
  if (!macApp) return PANE_KEYS[side];
  return side === "left" ? MAC_LEFT_PANE_KEY : INSPECTOR_KEY;
}

/**
 * The room a header leaves at its ends for a pane toggle drawn in it: on a Mac window whose left pane is hidden the
 * traffic lights come into the header too, and the toggle stands after them.
 */
export interface HeaderEdgeInput {
  /** The left toggle is drawn in this header (the left pane is hidden and this is the main stack). */
  left: boolean;
  /** The right toggle is drawn in this header. */
  right: boolean;
  /** The window has the traffic lights' row (a Mac window, not full screen). */
  lights: boolean;
  /** The toggle's size and its margin from the window's edge. */
  size: number;
  margin: number;
  /**
   * The room before the right toggle (default 8). Mewla for Mac's bar leaves it alone in its corner, a clear gap from
   * the page's actions (client/DESIGN.md "Mewla for Mac: chat and inspector", the bar).
   */
  rightGap?: number;
}

/** Where the left toggle stands from the header's left edge: after the traffic lights on a Mac window. */
export function leftToggleX(lights: boolean, margin: number): number {
  return lights ? PANE_TOGGLE_AFTER_LIGHTS : margin;
}

/**
 * Where both toggles stand from the window's top, whatever their panes show: centred in the traffic lights' row on a
 * Mac window, else in the top bar the pages' headers share (their titles sit on its centre line, and so does the left
 * pane's computer name beside the toggle). Never from whether a pane shows: a toggle that moved under the pointer when
 * pressed could not be pressed back.
 */
export function paneToggleY(input: { lightsRow: number; toolbar: number; size: number }): number {
  const row = input.lightsRow > 0 ? input.lightsRow : input.toolbar;
  return (row - input.size) / 2;
}

/** The left toggle's x after the Mac's traffic lights (they end at 68): Finder's and Notes' place. */
export const PANE_TOGGLE_AFTER_LIGHTS = 78;

/** The padding each end of the header takes: the same at both, so a column centred on a wide pane stays over its content. */
export function headerEdge(input: HeaderEdgeInput): number {
  const gap = 8;
  const left = input.left ? leftToggleX(input.lights, input.margin) + input.size + gap : 0;
  const right = input.right ? input.margin + input.size + (input.rightGap ?? gap) : 0;
  return Math.max(left, right);
}
