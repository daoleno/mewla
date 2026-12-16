import { Text, View, type ViewRef } from "nsh";
import { Button, Tooltip } from "nsh/base";
import { Icon, type IconName } from "../kit/Icon";

/**
 * One action in Mewla for Mac's page bar (client/DESIGN.md "Mewla for Mac: chat and inspector", the bar): a 44 frame,
 * so every glyph is a 44 pt target and the glyphs sit 44 apart, with a 28 well that shows on hover and press and a
 * 16 glyph in soft, the same for every action and the pane toggle beside them.
 */
export const HEADER_ACTION = { frame: 44, well: 28, icon: 16 } as const;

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
      class="group items-center justify-center rounded-lg disabled:opacity-40 focus-visible:ring-2 focus-visible:ring-ring"
      style={{ width: HEADER_ACTION.frame, height: HEADER_ACTION.frame }}>
      <View class={`items-center justify-center rounded-md ${props.held ? "bg-accent" : "group-hover:bg-accent group-active:bg-accent"}`}
        style={{ width: HEADER_ACTION.well, height: HEADER_ACTION.well }}>
        <Icon name={props.icon} size={HEADER_ACTION.icon} tone="soft" />
      </View>
    </Button>
  );
}
