// Settings, or any page a scene names, with what it needs of the computer (scripts/shots/settings-phone.sh, over
// `nsh dev`): the browser that takes the pictures answers the computer's paths a scene has, and says in `scene.json` how
// this app's update stands, which page to open and what the computer replies on its socket.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import { signal } from "nsh";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import type { PhoneKind } from "../../core/phone/data";
import type { AppUpdateState } from "../../core/update/appUpdate";
import { FakeDaemon, type FakeDaemonState } from "../testing/fakeDaemon";
import { phoneDataHere, phoneKinds } from "../phone/data";
import { openPage } from "../shell/nav";
import type { Route } from "../shell/routes";
import { bindAppUpdate } from "../update/update";
import { scenario } from "./scenario";

const base = scenario();
const claude = { id: "claude", provider: "claude", command: "claude", available: true };
type Scene = { update: AppUpdateState; paths: string[]; route?: Route; computer?: Partial<FakeDaemonState>; phone?: PhoneKind[] };
let scene: Scene | undefined;
const computer: FakeDaemonState = { ...base, brain: { ...(base.brain as object), host_executor: claude, executors: [claude] } };
const daemon = new FakeDaemon(computer);
const fetchBase = platform().fetch;
const SCENE = "https://scene.invalid";
const read = fetchBase(`${SCENE}/scene.json`).then(async (answer) => (scene = (await answer.json()) as Scene));
installPlatform({
  ...platform(),
  openSocket: () => daemon.open(),
  fetch: async (input: string, init?: RequestInit) => {
    const { pathname } = new URL(input);
    return fetchBase((scene ?? (await read)).paths.includes(pathname) ? `${SCENE}${pathname}` : input, init);
  },
});
const state = signal<AppUpdateState>({ kind: "hidden" });
bindAppUpdate({ state, pending: () => "update" in state(), start: () => {}, press: () => state.set({ kind: "checking" }) });
void read.then((next) => {
  Object.assign(computer, next.computer, { replies: { ...computer.replies, ...next.computer?.replies } });
  if (next.phone) {
    phoneDataHere.set(true);
    phoneKinds.set(next.phone);
  }
  state.set(next.update);
  if (next.route) openPage(next.route);
  else openPage({ name: "computer" }, { name: "settings" });
}).catch(() => {});
