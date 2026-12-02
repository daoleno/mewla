import { Text, View } from "nsh";
import { isDevMacApp } from "./app";

/**
 * "Mewla Dev" in the Mac window's title bar, in every window of a test copy (Mewla Dev, a proof build), never in
 * the release: the window is otherwise the same as the person's own Mewla, and a person reached for its Brain
 * thinking it was theirs (12-02). Its own warning colour, not a state.
 */
export function DevBadge() {
  return (
    <If when={isDevMacApp()}>
      <View testID="dev-badge" accessibilityLabel="Mewla Dev, a test copy" class="mr-2 rounded-full bg-warning px-2.5 py-1">
        <Text class="text-caption font-semibold text-foreground">Mewla Dev</Text>
      </View>
    </If>
  );
}
