// The computer's phones and apps as it keeps them: a Mac app, an iPhone and a browser this week, twelve older ones, one a
// Session removed (owner 12-20, Sylvan's screenshot; 12-21, the owner's). The computer answers GET, PUT (rename), DELETE (revoke,
// or clear a removed row) and POST (Undo) on /devices and remembers, for client/scripts/shots/device-edit.js (with
// --entry). Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import { host } from "nsh";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario, storage } from "./scenario";
import { minisAgentUse, minisDaemon, minisUpdate } from "./minisScene";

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
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });
const ago = (hours: number) => new Date(Date.now() - hours * 3_600_000).toISOString();
type Device = Record<string, unknown> & { id: string; name: string };
const days = (n: number) => ago(n * 24);
// The shape of a computer used for months (counts only, owner 12-21's screenshot): three devices this week, twelve
// older ones under Earlier (old browsers and a reinstalled phone), one device a Session removed.
const older: Device[] = [
  ...[9, 12, 15, 19, 23, 27, 33].map((n, at) => ({ id: `web-${at}`, name: "Mewla Web", added_at: days(60 + at * 2), last_seen_at: days(n), app_platform: "web", app_version: `0.4.${60 - at * 3}`, paired_from: { ip: "198.51.100.7", via: "remote access", browser: at % 2 ? "Safari on iPhone" : "Firefox on Linux" } })),
  { id: "tablet", name: "Tablet", added_at: days(70), last_seen_at: days(11), app_platform: "android", app_version: "0.4.40" },
  { id: "old-phone", name: "Old Pixel", added_at: days(90), last_seen_at: days(40), app_platform: "android", app_version: "0.4.21" },
  { id: "test-phone", name: "Test phone", added_at: days(20), last_seen_at: days(18), app_platform: "android", app_version: "0.4.66", paired_by: { session: "mh-1", name: "claude" } },
  { id: "web-mac", name: "Mewla Web (Mac OS)", added_at: days(50), last_seen_at: days(48) },
  { id: "web-linux", name: "Mewla Web (Linux)", added_at: days(75), last_seen_at: days(74) },
];
let devices: Device[] = [
  { id: "mac", name: "Mewla for Mac", added_at: days(7), last_seen_at: ago(10), app_platform: "desktop", app_version: "0.4.97" },
  { id: "iphone", name: "iPhone", added_at: days(30), last_seen_at: ago(2), app_platform: "ios", app_version: "0.4.98" },
  { id: "laptop", name: "Chrome on macOS", added_at: ago(5), last_seen_at: ago(0.2), app_platform: "web", app_version: "0.4.98", paired_from: { ip: "203.0.113.9", via: "remote access", user_agent: "Mozilla/5.0", browser: "Chrome on macOS" } },
  ...older,
];
let removed: Record<string, unknown>[] = [{ id: "gone-1", name: "Mac shell proof", removed_at: days(3), removed_by: { session: "mh-1", name: "claude" } }];
let held: Device | null = null;
const fetchBase = platform().fetch;
installPlatform({
  ...platform(),
  openSocket: () => daemon.open(),
  fetch: (input: string, init?: RequestInit) => {
    const path = new URL(input).pathname;
    const method = init?.method ?? "GET";
    if (path === "/devices") {
      const body = init?.body ? (JSON.parse(String(init.body)) as { device_id?: string; name?: string; removed?: boolean }) : {};
      if (method === "PUT") devices = devices.map((d) => (d.id === body.device_id ? { ...d, name: String(body.name) } : d));
      if (method === "DELETE" && body.removed) removed = removed.filter((r) => r.id !== body.device_id);
      if (method === "DELETE" && !body.removed) {
        held = devices.find((d) => d.id === body.device_id) ?? null;
        devices = devices.filter((d) => d.id !== body.device_id);
      }
      if (method === "POST" && held) (devices = [...devices, held], (held = null));
      return Promise.resolve(json(method === "GET" ? { devices, removed } : { ok: true }));
    }
    if (path === "/daemon-update") return Promise.resolve(json(minisUpdate));
    if (path === "/agent-use" && method === "GET") return Promise.resolve(json(minisAgentUse));
    return fetchBase(input, init);
  },
});
host.on<Record<string, unknown>>("app.daemonPush", (frame) => daemon.push(frame as { type: string }));
