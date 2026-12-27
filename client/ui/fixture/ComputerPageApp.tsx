// The computers of fixture/computerPageScene.ts, one for each case a computer's page has to read right for, for
// client/scripts/shots/computer-about.js (with --entry) and `nsh dev` of this file on a phone or a Mac.
// Never bundled: App.tsx is the app's entry and does not import this.
import { effect, host, Storage } from "nsh";
import "../App";
import { computersView } from "../computer/computers";
import { connection } from "../session";
import { nav } from "../shell/nav";
import { installPlatform, platform } from "../../core/platform";
import dashboard from "../../core/resources/fixtures/dashboard-v2.json";
import { FakeDaemon } from "../testing/fakeDaemon";
import { pageAgents, pageDaemon, pageStorage } from "./computerPageScene";

for (const [key, value] of Object.entries(pageStorage)) void Storage.setItem(key, value);
// The Mac's host takes no taps from a test: `host.params.devScript.peer` (Mewla Dev's) names a computer's page to open
// once the app is up, by its key. There the computer in use is not this Mac, which has no page of its own. Otherwise the
// app on a Mac joins it as this Mac's own daemon: `app.pairing` answers with its key.
const peer = (host.params as { devScript?: { peer?: string } }).devScript?.peer;
const workbench = (JSON.parse(pageStorage["mewla:v3:servers"]!) as { daemonId: string; daemonPublicKey: string }[])[0]!;
const call = host.call.bind(host);
(host as { call: typeof host.call }).call = ((name: string, ...rest: unknown[]) => name === "app.pairing"
  ? peer ? Promise.reject(new Error("No Mewla on this Mac.")) : Promise.resolve({ expires_at: new Date(Date.now() + 15 * 60_000).toISOString(), daemon_id: workbench.daemonId, daemon_public_key: workbench.daemonPublicKey, phone_address: "Mewla Relay", phone_link: "mewla://settings?p=phone", phone_relay: true, phone_qr: { size: 3, rows: ["101", "010", "101"] } })
  : (call as (...args: unknown[]) => Promise<unknown>)(name, ...rest)) as typeof host.call;

const daemon = new FakeDaemon({
  ...pageDaemon(),
  replies: {
    get get_resource_telemetry() {
      return { type: "resource_telemetry", ...dashboard, sampled_at: new Date().toISOString() };
    },
  } as never,
});
const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" } });
const fetchBase = platform().fetch;
const secure = new Map<string, string>();
installPlatform({
  ...platform(),
  secure: { getItem: async (key) => secure.get(key) ?? null, setItem: async (key, value) => void secure.set(key, value), removeItem: async (key) => void secure.delete(key) },
  openSocket: () => daemon.open(),
  fetch: (input: string, init?: RequestInit) => {
    const url = new URL(input);
    if (url.pathname === "/agent-updates") return Promise.resolve(json({ agents: pageAgents(url.port) }));
    if (url.pathname === "/devices") return Promise.resolve(json({ devices: [], removed: [] }));
    if (url.pathname === "/auth-check") return Promise.resolve(json({}));
    return fetchBase(input, init);
  },
});
host.on<Record<string, unknown>>("app.daemonPush", (frame) => daemon.push(frame as { type: string }));

if (peer) {
  let opened = false;
  effect(() => {
    if (opened || connection() !== "connected" || !computersView()) return;
    opened = true;
    setTimeout(() => {
      nav.push({ name: "computer" });
      nav.push({ name: "peer", key: peer });
    }, 3_000);
  });
}
