// A file preview and an agent's Screen open together on a desktop window, for client/scripts/shots/preview-screen.js
// (with --entry): Brain names a Markdown file with a wide table, the person opens it beside the thread while the
// agent's display is up. The left pane is held at 280, as the Mac's, so a 1512 window's right pane is the owner's
// 1224. Never bundled: App.tsx is the app's entry and does not import this.
import "./seed";
import { host, Storage } from "nsh";
import "../App";
import { installPlatform, platform } from "../../core/platform";
import { FakeDaemon } from "../testing/fakeDaemon";
import { installViewerSockets } from "../more/screen/testing/fakeViewerSockets";
import { scenario } from "./scenario";

void Storage.setItem("mewla.wide.paneWidth", "280");

const CUTS = [
  "# Trimmed list (against the full English version, PaymentRouter-Settlement-Design.pdf)",
  "",
  "The full English version runs to 19 pages for a technical and security review; the short one is about 5 to 6 pages, for the product review. What was cut, by kind, so any item can be asked back.",
  "",
  "## 1. Implementation detail the review does not need",
  "",
  "| Cut (where in the English version) | Why |",
  "| --- | --- |",
  "| The table of 10 formal system invariants (Section 3.2, invariants I1 to I10) | Engineering checks; the review reads the promises, not the proof obligations |",
  "| The whole architecture diagram (Figure 1) and component list | Kept as one sentence: router, ledger, settlement worker |",
  "| Contract and code identifiers (PaymentRouter, SettlementLedger, settleBatch) | Names change before launch; the review reads roles |",
  "",
  "## 2. Security analysis kept in the long version",
  "",
  "Threat model, replay protection and key rotation stay in the English version, pages 11 to 16.",
].join("\n");

const scene = scenario();
// Brain's files open once its host runs: the scenario's host has no process.
(scene.brain as { host_worker: Record<string, unknown> }).host_worker.process_id = 4242;
const thread = scene.conversations!["brain-host"] as Record<string, unknown>[];
const at = new Date().toISOString();
thread.push({ id: "cuts-reply", seq: 999, timestamp: at, kind: "assistant_message", role: "assistant", body: "The short version is ready; what it leaves out is in [CUTS.md](/home/me/worklog/pay-design/CUTS.md)." });
const meta = { name: "CUTS.md", path: "/home/me/worklog/pay-design/CUTS.md", relative_path: "/home/me/worklog/pay-design/CUTS.md", kind: "markdown", content_type: "text/markdown", size: CUTS.length,
  modified_at: at, generation: "g1", too_large: false, preview_limit_bytes: 50 * 1024 * 1024 };
scene.replies = {
  ...scene.replies,
  session_file_metadata: { type: "session_file_metadata", metadata: meta },
  session_file_text: { type: "session_file_text", text: { content: CUTS, bytes_read: CUTS.length, truncated: false, generation: "g1" } },
} as typeof scene.replies;

const daemon = new FakeDaemon({ ...scene, admitsInput: { reply: "On it." } });
const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" } });
const display = { id: "flaky", name: "Flaky checkout test", width: 1600, height: 1000, apps: 0, browser: 1, idle_s: 0, page: "console.example.com" };
const real = platform();
installPlatform({
  ...real,
  openSocket: () => daemon.open(),
  fetch: async (input, init) => {
    const url = String(input);
    if (/\/display(\?|$)/.test(url) && (init?.method ?? "GET") === "GET") return json({ displays: [display], available: true, video: "webrtc" });
    if (/\/screen\?/.test(url)) return json({ supported: false, platform: "linux", name: "workbench", ready: false, agent_displays: true, video: "webrtc" });
    return real.fetch(input, init);
  },
});
installViewerSockets((url) => url.includes("/display/viewer"));
host.on<Record<string, unknown>>("app.daemonPush", (frame) => daemon.push(frame as { type: string }));
