// Settings › Permissions of the computer in use, for client/scripts/shots/permissions.js and
// scripts/shots/permissions-phone.mjs (with --entry / `nsh dev`): workbench online, Screen recording off and
// Accessibility allowed, Chrome ready; laptop waits for the person's yes to run Workers here, studio has it.
// Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { scenario, storage } from "./scenario";

const stored = JSON.parse(storage["mewla:v3:servers"] ?? "[]") as { name: string; daemonId: string }[];
const id = (name: string) => stored.find((server) => server.name === name)?.daemonId ?? "";
const grants: Record<string, string> = { screen_recording: "off", accessibility: "granted" };
const agentUse = () => ({
  enabled: true,
  browser: { state: "ready", summary: "" },
  computer: {
    state: grants.screen_recording === "granted" ? "ready" : "permission", summary: "",
    ...(grants.screen_recording === "granted" ? {} : { fix: "open_settings", permission: "screen_recording" }),
    permissions: Object.entries(grants).map(([grant, state]) => ({ id: grant, name: grant, state })),
    started: "p1",
  },
});
const peers = [
  { name: "laptop", daemon_id: id("laptop") || "c".repeat(64), device_id: "computer-laptop", direction: "inbound", online: true, allowed: false },
  { name: "studio", daemon_id: id("studio") || "d".repeat(64), device_id: "computer-studio", direction: "inbound", online: true, allowed: true },
];

const daemon = new FakeDaemon(scenario());
const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" } });
const fetchBase = platform().fetch;
installPlatform({
  ...platform(),
  openSocket: () => daemon.open(),
  // The computer's own HTTP answers: what agents may use there, and who runs Workers there.
  fetch: (input: string, init?: RequestInit) => {
    const path = new URL(input).pathname;
    const method = init?.method ?? "GET";
    if (path === "/agent-use" && method === "GET") return Promise.resolve(json(agentUse()));
    if (path === "/computers" && method === "GET") return Promise.resolve(json({ computers: peers }));
    return fetchBase(input, init);
  },
});
