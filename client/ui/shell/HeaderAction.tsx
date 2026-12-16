import { keymap, Text, View, type JSX, type ViewRef } from "nsh";
import { ENLARGE_KEY } from "../../core/shell/panes";
import type { MenuItem } from "../kit/Menu";
import { Button, Tooltip } from "nsh/base";
import { Icon, type IconName } from "../kit/Icon";
import { STRIP } from "../../core/mac/strip";

/**
 * One action in Mewla for Mac's strip (client/DESIGN.md "The strip", core/mac/strip.ts): its 28 well is its hit box and
 * its hover and press fill, the glyph 16 in soft, the same for every action and the pane toggles; actions of one group
 * sit `STRIP.gap` apart.
 */
export const HEADER_ACTION = { well: STRIP.well, icon: 16 } as const;

export function HeaderAction(props: {
  testID: string;
  label: string;
  icon: IconName;
  onPress: () => void;
  /** The tooltip's text, with its shortcut; the label when absent. */
  tip?: string;
  disabled?: boolean;
  /** The well held while what it opened shows (a menu). */
  held?: boolean;
  ref?: (node: ViewRef) => void;
}) {
  return (
    <Button ref={props.ref} testID={props.testID} accessibilityLabel={props.label} onPress={props.onPress} disabled={props.disabled}
      tooltip={<Tooltip class="rounded-md border border-border bg-popover px-2 py-1 shadow-float"><Text class="text-caption text-foreground">{props.tip ?? props.label}</Text></Tooltip>}
      class={`group items-center justify-center rounded-md disabled:opacity-40 focus-visible:ring-2 focus-visible:ring-ring ${props.held ? "bg-accent" : "hover:bg-accent active:bg-accent"}`}
      style={{ width: HEADER_ACTION.well, height: HEADER_ACTION.well }}>
      <Icon name={props.icon} size={HEADER_ACTION.icon} tone="soft" />
    </Button>
  );
}

/** The title's hover well: as tall as a control's, 8 past the text at each end. */
export const TITLE_WELL = STRIP.well;

/**
 * A page's title on Mewla for Mac's bar as its menu (owner 12-17, header-sheet H1b; macOS's title menus): the title
 * and a small chevron, one button that opens what ⋯ held; the bar's right-click opens the same. Without a menu, the
 * title alone.
 */
export function TitleMenu(props: {
  testID: string;
  label: string;
  /** Opens the menu; null when the page has none (the title is plain text). */
  open: (() => void) | null;
  held?: boolean;
  ref?: (node: ViewRef) => void;
  children: JSX.Element;
}) {
  return (
    <If when={props.open} else={<View class="min-w-0 shrink flex-row items-center">{props.children}</View>}>
      <Button ref={props.ref} testID={props.testID} accessibilityLabel={props.label} onPress={() => props.open?.()}
        tooltip={<Tooltip class="rounded-md border border-border bg-popover px-2 py-1 shadow-float"><Text class="text-caption text-foreground">More</Text></Tooltip>}
        class={`group -ml-2 min-w-0 shrink flex-row items-center gap-1 rounded-md px-2 focus-visible:ring-2 focus-visible:ring-ring ${props.held ? "bg-accent" : "hover:bg-accent active:bg-accent"}`}
        style={{ height: TITLE_WELL }}>
        {props.children}
        <View class="shrink-0"><Icon name="chevron-down" size={12} tone="soft" /></View>
      </Button>
    </If>
  );
}

/** What a page's stack offers its title menu (`PageStack`'s enlarge and restore). */
type ShellStack = { enlarge?: () => (() => void) | null; restore?: () => (() => void) | null };

/**
 * Mewla for Mac's inspector page onto the whole window and back (owner 12-17, header-sheet C1): the first rows of the
 * page's title menu, not a button on its bar; ⌥⌘↩, Esc and the View menu do the same.
 */
export function shellMenuItems(stack: ShellStack): MenuItem[] {
  if (stack.restore?.()) return [{ id: "shell:restore", label: "Back to Inspector", value: "Esc" }];
  if (stack.enlarge?.()) return [{ id: "shell:enlarge", label: "Show on Whole Window", value: keymap.label(ENLARGE_KEY) }];
  return [];
}

/** Does what a `shellMenuItems` row asks; false for any other row. */
export function runShellMenuItem(stack: ShellStack, id: string | null): boolean {
  if (id === "shell:restore") return void stack.restore?.()?.(), true;
  if (id === "shell:enlarge") return void stack.enlarge?.()?.(), true;
  return false;
}
