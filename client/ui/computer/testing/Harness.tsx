import { host, mount, signal, Text, View } from "nsh";
import { NavStack } from "nsh/base";
import { installPlatform } from "../../../core/platform";
import type { BrainSnapshot } from "../../../core/brain";
import type { ConnectionState, Frame } from "../../../core/transport";
import type { StoredServer } from "../../../core/storedServerContract";
import { nshPlatform } from "../../platform";
import { bindDaemon } from "../../more/daemon";
import { MorePageView } from "../../more/Pages";
import { FakeDaemon, testServer } from "../../more/testing/fakeDaemon";
import type { Worker } from "../../../core/sessions/workers";
import { brain, connection, current, problem, servers, workers } from "../../session";
import { nav, pageNav } from "../../shell/nav";
import { ComputerPage } from "../ComputerPage";
import { ComputerDetail } from "../ComputerDetail";

/**
 * The computer page on the one stack, for `nsh test`: home under it (a stand-in), the computer
 * page on top, its children as the app shows them. The test plays the computer as the More
 * harness does (`app.daemon` answers requests; `app.daemonState`, `app.sessionProblem`), names
 * the other computers (`host.params.servers`), Brain's state (`app.brain`) and what it sends unasked (`app.daemonPush`).
 * An answer `{ hold: key }` waits until the test sends `app.release` `{ key, answer }`.
 */
installPlatform(nshPlatform());

const params = host.params as { state?: ConnectionState; server?: Partial<StoredServer>; servers?: StoredServer[]; workers?: Worker[]; brain?: BrainSnapshot };
const held = new Map<string, (answer: Record<string, unknown>) => void>();
host.on("app.release", (message) => {
  const { key, answer } = message as { key: string; answer: Record<string, unknown> };
  held.get(key)?.(answer);
  held.delete(key);
});
const fake = new FakeDaemon({}, testServer(params.server ?? {}), params.state ?? "connected");
fake.request = (async (type: string, body: Record<string, unknown>, options: { reply: string }) => {
  fake.asked.push({ type, body });
  if (fake.state !== "connected") throw new Error("Daemon is not connected.");
  let answer = (await host.call("app.daemon", { type, body })) as Record<string, unknown> | null;
  // `{ hold: key }`: the answer comes when the test sends it (`app.release`), as a slow computer's would.
  if (answer && typeof answer.hold === "string") {
    const key = answer.hold;
    answer = await new Promise<Record<string, unknown>>((resolve) => held.set(key, resolve));
  }
  if (answer && typeof answer.error === "string") throw Object.assign(new Error(answer.error), typeof answer.code === "string" ? { code: answer.code } : {});
  return { type: options.reply, ...(answer ?? {}) };
}) as FakeDaemon["request"];
fake.send = (frame: Frame) => void fake.sent.push(frame);
bindDaemon(fake);
servers.set([fake.server, ...(params.servers ?? [])]);
current.set(fake.server);
connection.set(fake.state);
host.on("app.daemonState", (state) => {
  fake.setState(state as ConnectionState);
  connection.set(state as ConnectionState);
});
host.on("app.sessionProblem", (why) => problem.set(String(why ?? "")));
host.on("app.brain", (snapshot) => brain.set(snapshot as BrainSnapshot));
// The Sessions the computer lists (`worker_session_list`), and Brain's state, from the start or later.
workers.set(params.workers ?? []);
if (params.brain) brain.set(params.brain);
host.on("app.workers", (list) => workers.set(list as unknown as Worker[]));
// The computer sends a frame unasked (a `computers` broadcast).
host.on("app.daemonPush", (frame) => fake.push(frame as Frame));

/** What the page asked its owner to open outside itself. */
const opened = signal("");

nav.setRoutes([{ name: "home" }, { name: "computer" }]);

mount(() => (
  <View class="flex-1 bg-background">
    <NavStack state={nav} style={{ flex: 1 }}>
      {(route) =>
        route.name === "home" ? <View testID="home-stub" class="flex-1" />
          : route.name === "computer" ? <ComputerPage nav={pageNav} onSwitchExecutor={() => opened.set("brain-host")} />
          : route.name === "pair" ? <View testID="pair-stub" class="flex-1" />
          : route.name === "peer" ? <ComputerDetail computerKey={route.key} />
          : route.name === "session" || route.name === "allSessions" || route.name === "feed" || route.name === "feedCard" || route.name === "workDetail" || route.name === "workThing" || route.name === "calendar" || route.name === "item" || route.name === "triggers" || route.name === "trigger" || route.name === "triggerCheck" || route.name === "run" || route.name === "workFile"
            ? <View testID={`stub-${route.name}`} class="flex-1"><Text testID="stub-route">{`${route.name}:${(route as { workId?: string; workerId?: string }).workId ?? (route as { workerId?: string }).workerId ?? ""}`}</Text></View>
            : <MorePageView route={route} nav={pageNav} onPair={() => nav.push({ name: "pair" })} />}
    </NavStack>
    {opened() ? <Text testID={`opened-${opened()}`}>{opened()}</Text> : null}
  </View>
));
