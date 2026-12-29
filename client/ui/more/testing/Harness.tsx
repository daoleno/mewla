import { host, mount, View } from "nsh";
import { createNavStack, NavStack } from "nsh/base";
import { PageStack } from "../../shell/NavPage";
import { installPlatform } from "../../../core/platform";
import type { ConnectionState, Frame } from "../../../core/transport";
import { readAppBuild } from "../../appBuild";
import { nshPlatform } from "../../platform";
import { MenuHost } from "../../kit/Menu";
import { bindDaemon } from "../daemon";
import { openPluginReturn } from "../extensions/plugins";
import { MorePageView } from "../Pages";
import type { MorePage, PageNav } from "../routes";
import { FakeDaemon, testServer } from "./fakeDaemon";
import { connection, current, problem, ready, servers } from "../../session";
import type { StoredServer } from "../../../core/storedServerContract";

/**
 * A More page on its own, for `nsh test`: the test plays the computer. Its host
 * handler `app.daemon` answers each request (`{type, body}` → the reply's fields, or
 * `{error}`), `app.host.send("app.daemonState", "waiting")` changes the connection and
 * `app.host.send("app.daemonPush", frame)` sends a frame. A request sent as a frame
 * (`codedRequest`) is answered by the same handler; its answer names its `reply` type. `host.params.page` is the route.
 */
installPlatform(nshPlatform());
void readAppBuild();
host.on<{ url?: string }>("links.open", ({ url }) => { if (url) openPluginReturn(url); });

const params = host.params as { page?: MorePage; below?: MorePage; pageStack?: boolean; state?: ConnectionState; server?: Partial<StoredServer> };
const fake = new FakeDaemon({}, testServer(params.server ?? {}), params.state ?? "connected");
fake.request = (async (type: string, body: Record<string, unknown>, options: { reply: string }) => {
  fake.asked.push({ type, body });
  if (fake.state !== "connected") throw new Error("Daemon is not connected.");
  const answer = (await host.call("app.daemon", { type, body })) as Record<string, unknown> | null;
  if (answer && typeof answer.error === "string") throw Object.assign(new Error(answer.error), typeof answer.code === "string" ? { code: answer.code } : {});
  return { type: options.reply, ...(answer ?? {}) };
}) as FakeDaemon["request"];
// A request sent as a frame (with a request_id) is answered the same way: the answer's
// `reply` names the frame type that comes back, `{error, code}` comes back as an `error` frame.
function answerSent(daemon: FakeDaemon): FakeDaemon["send"] {
  return (frame: Frame) => {
    daemon.sent.push(frame);
    const { type, request_id: requestId, ...body } = frame;
    if (!requestId) return;
    daemon.asked.push({ type, body });
    void Promise.resolve(host.call("app.daemon", { type, body })).then((raw) => {
      const answer = (raw ?? {}) as Record<string, unknown>;
      if (typeof answer.error === "string") daemon.push({ type: "error", request_id: requestId, message: answer.error, code: answer.code });
      else if (typeof answer.reply === "string") daemon.push({ ...answer, type: answer.reply, request_id: requestId });
    });
  };
}
fake.send = answerSent(fake);
bindDaemon(fake);
// The computers this phone has: the test's one, current, and any others the test names (`host.params.servers`).
servers.set([fake.server, ...((host.params as { servers?: StoredServer[] }).servers ?? [])]);
current.set(fake.server);
// `host.params.ready`: the saved computers are read, which the phone hosts wait for before they are told whom to follow.
if ((host.params as { ready?: boolean }).ready) ready.set(true);
// The session's connection line follows the fake computer's; `app.sessionProblem` says why it fails.
connection.set(fake.state);
host.on("app.daemonState", (state) => {
  fake.setState(state as ConnectionState);
  connection.set(state as ConnectionState);
});
host.on("app.sessionProblem", (why) => problem.set(String(why ?? "")));
host.on("app.daemonPush", (frame) => fake.push(frame as Frame));
// `app.host.send("app.serverRenamed", name)`: the stored computer takes the name it reports, as
// Settings' check does (reloadServers): the session's record changes, the connection stays.
host.on("app.serverRenamed", (name) => {
  const renamed = { ...current()!, name: String(name) };
  servers.set(servers().map((server) => (server.id === renamed.id ? renamed : server)));
  current.set(renamed);
});
host.on("app.daemonSwitch", (server) => {
  const next = new FakeDaemon({}, testServer(server as object), "connected");
  next.request = fake.request;
  next.send = answerSent(next);
  bindDaemon(next);
});

// `host.params.below`: a page under it, so a test can go back from the page.
const nav = createNavStack<MorePage>([...(params.below ? [params.below] : []), params.page ?? { name: "stats" }]);
// `app.host.send("app.navPop")`: the page goes, whatever is open over it (as Android's Back did under a sheet).
host.on("app.navPop", () => nav.pop());
// A page that opens a Work (Stats' Works) asks the test's `app.openWork` handler.
(nav as PageNav).openWork = (workId) => void Promise.resolve(host.call("app.openWork", { workId })).catch(() => {});

mount(() => (
  <View class="flex-1 bg-background">
    {/* `host.params.pageStack`: the app's page stack, as Shell gives it, so a pushed page has Back (and on a phone its capsule). */}
    <PageStack.Provider value={{ canGoBack: () => Boolean(params.pageStack) && nav.routes().length > 1, back: () => nav.pop() }}>
      <NavStack state={nav} style={{ flex: 1 }}>{(route) => <MorePageView route={route} nav={nav} onPair={() => {}} />}</NavStack>
    </PageStack.Provider>
    <MenuHost />
  </View>
));
