// Mewla for Mac's Settings › About, the version row with this app's update in each state, for client/scripts/shots/mac-update.js
// (`shots.sh --entry ui/fixture/MacUpdateShots.tsx scripts/shots/mac-update.js`). The steps move the state
// with the host event `app.appUpdate`. Never bundled.
import { host, mount, signal, View } from "nsh";
import type { AppUpdateState } from "../../core/update/appUpdate";
import { Section } from "../kit/kit";
import mark from "../assets/brand/mark.webp";
import { AboutRow } from "../update/AboutRow";
import "../more/friends/testing/shotsFixture";
import { bindAppUpdate } from "../update/update";

const state = signal<AppUpdateState>({ kind: "current" });
host.on<AppUpdateState>("app.appUpdate", (next) => state.set(next));
bindAppUpdate({ state, pending: () => "update" in state(), start: () => {}, press: () => {} });
mount(() => (
  <View class="flex-1 bg-background pt-6">
    <Section title="About"><AboutRow mark={mark} /></Section>
  </View>
));
