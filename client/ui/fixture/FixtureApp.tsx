// The app on the soft-final mock's scenario (fixture/scenario.ts), for the fidelity sheet on a device:
//   nsh dev --server-only --port 8790 ui/fixture/FixtureApp.tsx   (from client/), then the dev start link.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import { host } from "nsh";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario } from "./scenario";

const daemon = new FakeDaemon({ ...scenario(), admitsInput: { reply: "On it. I will tell you when the pricing page is ready." } });
// The made-up phone's device key stays in memory: a development host without Mewla's Keychain/Keystore bridge (NSH's iOS
// host, scripts/shots/product-shots.sh ios) shows the fixture as the Dev app does.
const secure = new Map<string, string>();
installPlatform({
  ...platform(),
  secure: { getItem: async (key) => secure.get(key) ?? null, setItem: async (key, value) => void secure.set(key, value), removeItem: async (key) => void secure.delete(key) },
  openSocket: () => daemon.open(),
});
host.on<Record<string, unknown>>("app.daemonPush", (frame) => daemon.push(frame as { type: string }));
