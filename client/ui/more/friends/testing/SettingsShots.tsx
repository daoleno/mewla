// Settings with Labs › Friends, for client/scripts/shots/friends-labs.js (a browser on the computer, a phone's width). Never bundled.
import { mount, View } from "nsh";
import { createNavStack, NavStack } from "nsh/base";
import { Settings } from "../../settings/Settings";
import type { MorePage } from "../../routes";
import { FriendsSettings } from "../FriendsSettings";
import "./shotsFixture";

const nav = createNavStack<MorePage>([{ name: "settings" }]);
mount(() => (
  <View class="flex-1 bg-background">
    <NavStack state={nav} style={{ flex: 1 }}>
      {(route) => (route.name === "settings-friends" ? <FriendsSettings nav={nav} /> : <Settings nav={nav} />)}
    </NavStack>
  </View>
));
