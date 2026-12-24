import { View } from "nsh";

/** The pressed well of the row whose page is in the right pane (the wide layout's left pane). */
export function SelectedWell() {
  return <View testID="selected-well" class="absolute inset-0 bg-accent" />;
}
