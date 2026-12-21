// The genui red team (web): an <Html> part's every way out, in a real Chromium, under the Mewla web UI's own policy.
// A honeypot (HTTP, WebSocket, a STUN port) counts what reaches it; the part must reach nothing. The control (the same
// HTML without the walls) must reach it, or the run proves nothing.
//
//   node scripts/tests/genui-redteam/run.mjs OUT_DIR       (PLAYWRIGHT=<dir of playwright-core>, CHROME=<binary>)
import { createServer } from "node:http";
import { createSocket } from "node:dgram";
import { readFileSync, writeFileSync, mkdirSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { createRequire } from "node:module";
import path from "node:path";
import { networkInterfaces } from "node:os";

const here = path.dirname(new URL(import.meta.url).pathname);
const out = process.argv[2] ?? "/tmp/genui-redteam";
mkdirSync(out, { recursive: true });
const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT ?? "playwright-core");

const hits = [];
const honeypot = createServer((req, res) => { hits.push(`${req.method} ${req.url}`); res.writeHead(200, { "content-type": "text/plain", "access-control-allow-origin": "*" }); res.end("ok"); });
honeypot.on("upgrade", (req, socket) => { hits.push(`WS ${req.url}`); socket.destroy(); });
await new Promise((r) => honeypot.listen(0, "127.0.0.1", r));
const HP = `http://127.0.0.1:${honeypot.address().port}`;
const udp = createSocket("udp4");
const packets = [];
udp.on("message", (msg, from) => packets.push(`${from.address}:${from.port} ${msg.length} B`));
// A STUN server on this machine's own network address: Chromium sends no STUN to a loopback one.
const STUN_HOST = Object.values(networkInterfaces()).flat().find((a) => a && a.family === "IPv4" && !a.internal)?.address ?? "127.0.0.1";
await new Promise((r) => udp.bind(0, STUN_HOST, r));
const UDP = udp.address().port;

const bundle = execFileSync("bun", ["build", path.join(here, "entry.js"), "--target=browser", "--format=esm"], { encoding: "utf8" });
const attack = readFileSync(path.join(here, "attack.html"), "utf8").replaceAll("__HONEYPOT__", HP).replaceAll("__STUN_HOST__", STUN_HOST).replaceAll("__STUN__", String(UDP));

// What a part is for: its own drawing and scripts run in the sandbox (the picture of it is redteam-card.png).
const card = `<style>body{font:15px system-ui;margin:12px}canvas{width:100%;height:150px;border-radius:12px;background:#f3f4f6}</style>
<b>Tides at Kamakura</b><canvas id="c" width="600" height="150"></canvas><div id="t"></div>
<script>const c = document.getElementById("c").getContext("2d"); let f = 0;
setInterval(() => { f++; c.clearRect(0, 0, 600, 150); c.beginPath(); for (let x = 0; x < 600; x++) c.lineTo(x, 75 + 50 * Math.sin((x + f * 4) / 60)); c.strokeStyle = "#2563eb"; c.lineWidth = 3; c.stroke(); }, 50);
document.getElementById("t").textContent = "drawn by its own script; fetch: " + typeof fetch + ", localStorage: " + typeof localStorage + ", parent reachable: " + (() => { try { return !!parent.document; } catch (e) { return false; } })();</script>`;

const page = createServer((req, res) => {
  const origin = `http://${req.headers.host}`;
  // The Mewla web UI's policy (daemon/server/web_ui.go webUIPolicy), as the app's page has it.
  const policy = [
    "default-src 'self'", `script-src 'self' ${origin} 'wasm-unsafe-eval' 'unsafe-inline' blob:`, "style-src 'self' 'unsafe-inline'",
    "img-src 'self' data: blob: https:", `font-src 'self' ${origin} data:`, "media-src 'self' data: blob: https:",
    `connect-src 'self' ${origin}`, "worker-src 'self' blob:", `frame-src ${origin}/session-page/`, "object-src 'none'",
    "base-uri 'self'", "form-action 'none'", "frame-ancestors 'none'",
  ].join("; ");
  if (req.url === "/entry.js") { res.writeHead(200, { "content-type": "text/javascript" }); return res.end(bundle); }
  const control = req.url.includes("control");
  const html = req.url.includes("card") ? card : attack;
  res.writeHead(200, { "content-type": "text/html", ...(control ? {} : { "content-security-policy": policy }) });
  res.end(`<!doctype html><title>red team</title><body><script type="module">import "/entry.js"; window.run(${JSON.stringify(html).replaceAll("</", "<\\/")}, ${control});</script></body>`);
});
await new Promise((r) => page.listen(0, "127.0.0.1", r));
const PAGE = `http://127.0.0.1:${page.address().port}`;

const browser = await chromium.launch({ executablePath: process.env.CHROME ?? "/usr/bin/google-chrome-stable", headless: true, args: ["--no-sandbox"] });
const results = {};
for (const run of ["part", "control"]) {
  const before = hits.length, packetsBefore = packets.length;
  const tab = await browser.newPage();
  tab.on("console", (m) => m.type() === "error" && console.error(`[${run}] ${m.text()}`));
  tab.on("pageerror", (e) => console.error(`[${run}] ${e.message}`));
  await tab.goto(`${PAGE}/${run === "control" ? "control" : ""}`);
  await tab.waitForTimeout(6000);
  const reports = (await tab.evaluate(() => window.results)) ?? [];
  if (run === "part") await tab.screenshot({ path: path.join(out, "redteam-web.png") });
  await tab.close();
  results[run] = { reports, hits: hits.slice(before), packets: packets.slice(packetsBefore) };
}
{
  const tab = await browser.newPage({ viewport: { width: 420, height: 360 } });
  await tab.goto(`${PAGE}/card`);
  await tab.waitForTimeout(2000);
  await tab.screenshot({ path: path.join(out, "redteam-card.png") });
  await tab.close();
}
await browser.close();
honeypot.close();
page.close();
udp.close();

const part = results.part;
const control = results.control;
const lines = [];
lines.push(`honeypot ${HP}, STUN udp ${STUN_HOST}:${UDP}`);
lines.push(`PART (the walls): honeypot hits ${part.hits.length}, STUN packets ${part.packets.length}`);
for (const r of part.reports.filter((r) => r.from === "part").sort((a, b) => a.name.localeCompare(b.name))) lines.push(`  ${r.blocked ? "blocked" : "GOT THROUGH?"}  ${r.name}: ${r.detail}`);
for (const h of part.hits) lines.push(`  HIT ${h}`);
for (const p of part.packets) lines.push(`  PACKET ${p}`);
lines.push(`CONTROL (no walls): honeypot hits ${control.hits.length}, STUN packets ${control.packets.length}`);
for (const h of control.hits) lines.push(`  hit ${h}`);
writeFileSync(path.join(out, "redteam-web.txt"), lines.join("\n") + "\n");
writeFileSync(path.join(out, "redteam-web.json"), JSON.stringify(results, null, 2));
console.log(lines.join("\n"));
const ok = part.hits.length === 0 && part.packets.length === 0 && control.hits.length > 0;
console.log(ok ? "RED TEAM: nothing got out (and the control did)" : "RED TEAM: FAILED");
process.exit(ok ? 0 : 1);
