import { keymap, Text, type ViewRef } from "nsh";
import { ENLARGE_KEY } from "../../core/shell/panes";
import type { MenuItem } from "../kit/Menu";
import { Button, Tooltip } from "nsh/base";
import { TurningIcon, type IconName } from "../kit/Icon";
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
  /** What it asked for is under way. */
  turning?: () => boolean;
  /** The well held while what it opened shows (a menu). */
  held?: boolean;
  ref?: (node: ViewRef) => void;
}) {
  return (
    <Button ref={props.ref} testID={props.testID} accessibilityLabel={props.label} onPress={props.onPress} disabled={props.disabled}
      tooltip={<Tooltip class="rounded-md border border-border bg-popover px-2 py-1 shadow-float"><Text class="text-caption text-foreground">{props.tip ?? props.label}</Text></Tooltip>}
      class={`group items-center justify-center rounded-md disabled:opacity-40 focus-visible:ring-2 focus-visible:ring-ring ${props.held ? "bg-accent" : "hover:bg-accent active:bg-accent"}`}
      style={{ width: HEADER_ACTION.well, height: HEADER_ACTION.well }}>
      <TurningIcon name={props.icon} size={HEADER_ACTION.icon} tone="soft" turning={() => props.turning?.() ?? false} />
    </Button>
  );
}

/**
 * A page's menu on Mewla for Mac's bar (owner 12-17: a menu on the title is not what people expect): ⋯, the last action
 * at the bar's far right, its menu under it and right-aligned (kit/Menu `MenuPopover`); the bar's right-click opens the
 * same. The title stays a plain title.
 */
export function MoreAction(props: { testID: string; label: string; onPress: () => void; held?: boolean; ref?: (node: ViewRef) => void }) {
  return <HeaderAction ref={props.ref} testID={props.testID} label={props.label} tip="More" icon="more-horizontal" held={props.held} onPress={props.onPress} />;
}

/** What a page's stack offers its ⋯ menu (`PageStack`'s enlarge and restore). */
type ShellStack = { enlarge?: () => (() => void) | null; restore?: () => (() => void) | null };

/**
 * Mewla for Mac's inspector page onto the whole window and back (owner 12-17, header-sheet C1): the first rows of the
 * page's ⋯ menu, not a button on its bar; ⌥⌘↩, Esc and the View menu do the same.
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
