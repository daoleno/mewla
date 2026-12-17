import { Text, View } from "nsh";
import { Button } from "nsh/base";
import { Spinner } from "../kit/kit";
import { appUpdateButton, appUpdateOwner } from "./update";

/**
 * Mewla for Mac's Update button, the one a desktop app keeps in its title bar, whichever computer is current (it is
 * this app's update): it shows once a newer Mewla is known, and one click installs it and starts the new app. While
 * it installs the button stays, busy ("Updating", its download's share), so the click is seen to work; a failure
 * leaves it as Update, and Settings' version row says why. Nothing before that, and nowhere else but the Mac.
 */
export function UpdateButton() {
  const installing = () => {
    const state = appUpdateOwner().state();
    return state.kind === "installing" ? state : null;
  };
  const label = () => {
    const state = installing();
    if (!state) return "Update";
    return state.progress !== undefined ? `Updating ${Math.floor(state.progress * 100)}%` : "Updating";
  };
  return (
    <If when={appUpdateButton()}>
      <Button testID="update-button" accessibilityLabel={label()} disabled={installing() !== null} onPress={() => appUpdateOwner().press()}
        class="flex-row items-center gap-1.5 rounded-full bg-primary px-3.5 py-1.5 hover:opacity-90 active:opacity-70 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2">
        <If when={installing()}><View testID="update-button-busy"><Spinner size={12} label="Updating" tone="canvas" /></View></If>
        <Text class="text-sub font-medium text-primary-foreground" style={{ fontVariant: ["tabular-nums"] }}>{label()}</Text>
      </Button>
    </If>
  );
}
