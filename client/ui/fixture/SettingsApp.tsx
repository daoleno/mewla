// Settings with what its scenes need of the computer and of this app's update (scripts/shots/settings-phone.mjs, over
// `nsh dev`): the browser that takes the pictures answers the computer's /feed, /usage, /genui and /comics, and says in
// `scene.json` how this app's update stands. Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import { signal } from "nsh";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import type { AppUpdateState } from "../../core/update/appUpdate";
import { FakeDaemon } from "../testing/fakeDaemon";
import { openPage } from "../shell/nav";
import { bindAppUpdate } from "../update/update";
import { scenario } from "./scenario";

const base = scenario();
const claude = { id: "claude", provider: "claude", command: "claude", available: true };
const daemon = new FakeDaemon({ ...base, brain: { ...(base.brain as object), host_executor: claude, executors: [claude] } });
const fetchBase = platform().fetch;
const SCENE = "https://scene.invalid/";
installPlatform({
  ...platform(),
  openSocket: () => daemon.open(),
  fetch: (input: string, init?: RequestInit) => {
    const path = new URL(input).pathname;
    return fetchBase(["/feed", "/usage", "/genui", "/comics"].includes(path) ? `${SCENE}${path.slice(1)}?method=${init?.method ?? "GET"}` : input, init);
  },
});
const state = signal<AppUpdateState>({ kind: "hidden" });
bindAppUpdate({ state, pending: () => "update" in state(), start: () => {}, press: () => state.set({ kind: "checking" }) });
void fetchBase(`${SCENE}scene.json`).then(async (answer) => {
  state.set(((await answer.json()) as { update: AppUpdateState }).update);
  openPage({ name: "computer" }, { name: "settings" });
}).catch(() => {});
