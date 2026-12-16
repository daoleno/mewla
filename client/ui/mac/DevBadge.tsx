import { Text } from "nsh";
import { isDevMacApp } from "./app";

/**
 * "Mewla Dev" in the Mac window's strip, in every window of a test copy (Mewla Dev, a proof build), never in the
 * release: the window is otherwise the same as the person's own Mewla, and a person reached for its Brain thinking it
 * was theirs (12-02). Quiet (owner 12-17, CHROME-SPEC): caption words (11.5 on the Mac) in the warning tint, no fill, in one place,
 * right after the left toggle (ui/shell/PaneToggles.tsx `DevMark`).
 */
export function DevBadge(props: { onWidth?: (width: number) => void }) {
  return (
    <If when={isDevMacApp()}>
      <Text testID="dev-badge" accessibilityLabel="Mewla Dev, a test copy" class="text-caption font-semibold text-warning"
        onLayout={props.onWidth ? ({ bounds }) => props.onWidth?.(bounds.size.width) : undefined}>Mewla Dev</Text>
    </If>
  );
}
