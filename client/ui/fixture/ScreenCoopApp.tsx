// An agent's display shared with the person, for client/scripts/shots/screen-coop.js (with --entry): the floating
// window over Brain's thread (the picture alone, then its controls after a tap), the Computer page's Screen row, and
// Screen's stage on the agent's browser window. The computer's Screen and display answers are played here; the viewer
// sockets are fakes (no picture comes, so the window shows its placeholder). Never bundled: App.tsx is the app's
// entry and does not import this.
import "./seed";
import { host } from "nsh";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { installViewerSockets } from "../more/screen/testing/fakeViewerSockets";
import { scenario } from "./scenario";

const daemon = new FakeDaemon({ ...scenario(), admitsInput: { reply: "On it." } });
const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" } });
const display = { id: "flaky", name: "Flaky checkout test", width: 1600, height: 1000, apps: 0, browser: 1, idle_s: 0, page: "github.com" };
// `fixture.mac` turns the computer into a Mac whose own screen an agent uses (Screen's agent card: Watch, Stop).
let mac = false;
host.on("fixture.mac", () => {
  mac = true;
});
const macStatus = { supported: true, platform: "darwin", name: "workbench", disabled: false, approved: true, ready: true, keep_awake: true, permissions: [], video: "webrtc",
  agent: { worker: "flaky", name: "Flaky checkout test", since: "2026-12-08T08:00:00Z" }, agents: [{ worker: "flaky", name: "Flaky checkout test", since: "2026-12-08T08:00:00Z" }] };
const real = platform();
installPlatform({
  ...real,
  openSocket: () => daemon.open(),
  fetch: async (input, init) => {
    const url = String(input);
    if (/\/display(\?|$)/.test(url) && (init?.method ?? "GET") === "GET") return json({ displays: mac ? [] : [display], available: true, video: "webrtc" });
    if (/\/screen\?/.test(url)) return json(mac ? macStatus : { supported: false, platform: "linux", name: "workbench", ready: false, agent_displays: true, video: "webrtc" });
    return real.fetch(input, init);
  },
});
installViewerSockets((url) => url.includes("/display/viewer"));
host.on<Record<string, unknown>>("app.daemonPush", (frame) => daemon.push(frame as { type: string }));
