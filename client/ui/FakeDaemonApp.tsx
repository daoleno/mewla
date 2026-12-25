// The app on a scripted computer, for `nsh test` only (never bundled: App.tsx is the app's entry).
// The test gives the computer's state as host params: `host: { params: { daemon: {...} } }`.
import { host, signal, Storage } from "nsh";
import type { AppUpdateState } from "../core/update/appUpdate";
import { startApp } from "./App";
import { bindAppUpdate } from "./update/update";
import { newAppLink } from "./update/moved";
import { askWhenItLoses } from "./update/packageUpdate";
import { installPlatform, platform } from "../core/platform";
import { FakeDaemon, type FakeDaemonState } from "./testing/fakeDaemon";
import { setScrollTraceSink } from "../core/timeline/scrollTrace";
import { onTransport } from "./session";
import { seasonShown } from "./season/state";
import { setMermaidRenderSink } from "../core/mermaid/mermaid";

// `params: { christmas: true }`: the app has its Christmas on those days (ui/season); without it a test is the same on any day.
seasonShown.set(Boolean((host.params as { christmas?: boolean }).christmas));

// Each diagram drawn reaches the test as the host post `app.mermaidRender` ({source, maxWidth}).
setMermaidRenderSink((entry) => host.post("app.mermaidRender", entry));

// A chat list's scroll trace reaches the test as the host post `app.scrollTrace` (`app.host.posts()`).
setScrollTraceSink((entry) => host.post("app.scrollTrace", entry));

const daemon = new FakeDaemon(((host.params as { daemon?: FakeDaemonState }).daemon ?? {}) as FakeDaemonState);
// How many connections the app opened, in storage as `fake:sockets` (`app.storage()`).
let opened = 0;
// `host: { params: { refuseSockets: ["quiet-otter", "127.0.0.1:1/"] } }`: a socket to an address containing one of these
// is refused (nothing listens there); `app.host.send("app.refuseSockets", [...])` changes the list (a daemon that came up).
let refuse = (host.params as { refuseSockets?: string[] }).refuseSockets ?? [];
host.on<string[]>("app.refuseSockets", (list) => void (refuse = list ?? []));
// `host: { params: { daemons: { "127.0.0.1:2/": {...} } } }`: another computer of its own, answering a socket to an
// address containing that key (two paired computers with different Sessions); every other address is `daemon`'s.
const others = Object.entries((host.params as { daemons?: Record<string, FakeDaemonState> }).daemons ?? {}).map(([part, state]) => [part, new FakeDaemon({ ...state, tag: part })] as const);
installPlatform({ ...platform(), openSocket: (url: string) => {
  void Storage.setItem("fake:sockets", String(++opened));
  if (refuse.some((part) => url.includes(part))) return daemon.refused();
  return (others.find(([part]) => url.includes(part))?.[1] ?? daemon).open();
} });
// `host: { params: { appUpdate: {...} } }`: this app's update stands so (the event `app.appUpdate` moves it); presses post `app.appUpdatePressed`.
const appUpdateParam = (host.params as { appUpdate?: AppUpdateState }).appUpdate;
if (appUpdateParam) {
  const state = signal<AppUpdateState>(appUpdateParam);
  host.on<AppUpdateState>("app.appUpdate", (next) => state.set(next));
  bindAppUpdate({ state, pending: () => "update" in state(), start: () => {}, press: () => {
    // As update/update.ts: Restart asks first when it would lose something.
    if (state().kind === "packageReady") void askWhenItLoses()().then((yes) => yes && host.post("app.appUpdatePressed"));
    else host.post("app.appUpdatePressed");
  } });
}
// `params: { newApp: "https://…" }`: this is the old app and its new app is real (update/moved.ts).
const newAppParam = (host.params as { newApp?: string }).newApp;
if (newAppParam) newAppLink.set(newAppParam);
// A test sends the computer's own news (a Session's update, a file changed there) with `app.host.send("app.daemonPush", frame)`.
host.on<Record<string, unknown>>("app.daemonPush", (frame) => daemon.push(frame as { type: string }));
// `app.host.send("app.conversation", { worker, upserts?, deletes?, activity?, snapshot? })`: a conversation's news to its followers.
host.on<{ worker: string; upserts?: Record<string, unknown>[]; deletes?: string[]; activity?: Record<string, unknown> | null; snapshot?: boolean }>("app.conversation", (update) => daemon.conversation(update));
// `app.host.send("app.suggest", { worker, suggestion })`: the prompt Claude suggests in that Session now.
host.on<{ worker: string; suggestion: string }>("app.suggest", ({ worker, suggestion }) => daemon.suggest(worker, suggestion));
// `app.host.send("app.daemonDrop")`: every connection drops; the app connects again.
host.on("app.daemonDrop", () => daemon.drop());
// `app.host.send("app.daemonPlan", { type, steps, at? })`: the next requests of that type answer late or fail (FakeDaemon
// `plans`); `at` names a computer of `daemons` by its address part, else the main one.
host.on<{ type: string; steps: { delayMs?: number; fail?: string }[]; at?: string }>("app.daemonPlan", ({ type, steps, at }) => (others.find(([part]) => part === at)?.[1] ?? daemon).plan(type, steps));
// `app.host.send("app.daemonNewsThenDrop", { worker, upserts?, ..., busyMs? })`: a conversation's news (and a `test_busy`
// frame of `busyMs`) and the drop, in one call into the app.
host.on<Parameters<FakeDaemon["newsThenDrop"]>[0]>("app.daemonNewsThenDrop", (update) => daemon.newsThenDrop(update));
// A frame `test_busy {ms}` keeps the call that hands it over busy that long: past 2 s, NSH cuts that call off.
onTransport((transport) => transport.on("test_busy", (frame) => {
  const until = Date.now() + Number(frame.ms ?? 0);
  while (Date.now() < until) {
    // busy
  }
}));
// `app.host.send("app.daemonDown")`: the computer goes offline and stays so.
host.on("app.daemonDown", () => daemon.goDown());
// `app.host.send("app.entryAgain")`: the entry's top level runs again, as a hot patch runs it.
host.on("app.entryAgain", () => startApp());
