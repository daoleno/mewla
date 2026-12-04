// The Mac app's Settings › Labs with Friends, for client/scripts/shots/friends-labs-mac.js. Never bundled.
import { mount, View } from "nsh";
import { MacSettings, macSettingsPage } from "../../../mac/MacSettings";
import "./shotsFixture";

macSettingsPage.set("labs");
mount(() => (
  <View class="flex-1 bg-background">
    <MacSettings />
  </View>
));
