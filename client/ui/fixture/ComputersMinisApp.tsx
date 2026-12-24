// Two Mac minis of one name the computer in use reaches, Brain's Workers on one, their finished Works, and This Mac's
// phones and browsers (fixture/minisScene.ts), for client/scripts/shots/computers-minis.js (with --entry), the computer
// page's before/after pictures and `nsh dev --target web` of it as a live demo. Never bundled: App.tsx is the app's
// entry and does not import this.
import "./seed";
import { host } from "nsh";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario, storage } from "./scenario";
import { agentVersions } from "./agentVersionsScene";
import { minisAgentUse, minisDaemon, minisDevices, minisUpdate } from "./minisScene";

// On the Mac (platform macos) the computer in use is this Mac's own daemon: `app.pairing` answers with its key (as
// fixture/MacFixtureApp.tsx does), so its page is This Mac with its phones and browsers.
const workbench = (JSON.parse(storage["mewla:v3:servers"] ?? "[]") as { daemonId: string; daemonPublicKey: string }[])[0];
const call = host.call.bind(host);
(host as { call: typeof host.call }).call = ((name: string, ...rest: unknown[]) => name === "app.pairing"
  ? Promise.resolve({ expires_at: new Date(Date.now() + 15 * 60_000).toISOString(), daemon_id: workbench?.daemonId ?? "", daemon_public_key: workbench?.daemonPublicKey ?? "", phone_address: "Mewla Relay", phone_link: "mewla://settings?p=phone", phone_relay: true, phone_qr: { size: 3, rows: ["101", "010", "101"] } })
  : (call as (...args: unknown[]) => Promise<unknown>)(name, ...rest)) as typeof host.call;

const base = scenario();
const scene = minisDaemon();
const daemon = new FakeDaemon({ ...base, ...scene, brain: { ...(base.brain as Record<string, unknown>), ...(scene.brain as Record<string, unknown>) } });
const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" } });
const fetchBase = platform().fetch;
installPlatform({
  ...platform(),
  openSocket: () => daemon.open(),
  // The computer's own HTTP answers: its phones and browsers, its Mewla, what agents may use there.
  fetch: (input: string, init?: RequestInit) => {
    const path = new URL(input).pathname;
    if (path === "/devices") return Promise.resolve(json(minisDevices()));
    if (path === "/daemon-update") return Promise.resolve(json(minisUpdate));
    if (path === "/agent-updates") return Promise.resolve(json({ agents: agentVersions }));
    if (path === "/agent-use" && (init?.method ?? "GET") === "GET") return Promise.resolve(json(minisAgentUse));
    return fetchBase(input, init);
  },
});
host.on<Record<string, unknown>>("app.daemonPush", (frame) => daemon.push(frame as { type: string }));
