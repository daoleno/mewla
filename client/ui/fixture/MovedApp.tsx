// The old app on the fixture's computer with its new app ready, for the move shots (client/scripts/shots/moved.js, with --entry):
// the cat's ink dot and the card at the top of Settings.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import { host } from "nsh";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { newAppLink } from "../update/moved";
import { scenario } from "./scenario";

const daemon = new FakeDaemon({ ...scenario(), admitsInput: { reply: "On it." } });
installPlatform({ ...platform(), openSocket: () => daemon.open() });
host.on<Record<string, unknown>>("app.daemonPush", (frame) => daemon.push(frame as { type: string }));

newAppLink.set("https://mewla.ai/get/android");
