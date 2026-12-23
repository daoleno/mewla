// Runs on the clean CI Mac, with the signed app's pairing dialog already open.
import { execFileSync, spawnSync } from "node:child_process";
import { copyFileSync, existsSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { homedir, networkInterfaces } from "node:os";
import { join } from "node:path";
import { buildAuthorizationHeader } from "../../core/auth";
import { confirmPairedDevice } from "../../core/pairing";
import { pairWith, readPairingLink } from "../../core/pairFlow";
import { installMemoryPlatform } from "../../core/testing/memoryPlatform";
import { authSubprotocol } from "../../core/webSocketAuth";

const [vision, out] = process.argv.slice(2);
const privateDir = mkdtempSync(join(process.env.RUNNER_TEMP!, "private-phone-"));
const screen = join(privateDir, "display.png");
const cli = "/Applications/Mewla.app/Contents/Helpers/mewla";
const ips = Object.values(networkInterfaces()).flat().filter((entry) => entry?.family === "IPv4" && !entry.internal).map((entry) => entry!.address);
if (!ips.length) throw new Error("CI Mac has no LAN interface");
const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
async function until(label: string, condition: () => boolean | Promise<boolean>, seconds = 60) {
  const end = Date.now() + seconds * 1000;
  while (Date.now() < end) {
    if (await condition()) return;
    await wait(500);
  }
  throw new Error(label);
}
function snap() {
  execFileSync("screencapture", ["-x", "-D", "1", screen], { timeout: 10_000 });
}
function inspect(mode: string, arg?: string) {
  snap();
  return spawnSync(vision, [screen, mode, ...(arg ? [arg] : [])], { encoding: "utf8", timeout: 12_000 });
}
function osa(script: string) {
  execFileSync("osascript", ["-e", script], { timeout: 20_000, stdio: "ignore" });
}
function pressButton(window: string, id: string) {
  return execFileSync("osascript", [join(import.meta.dir, "lan-button.applescript"), window, id],
    { timeout: 20_000, encoding: "utf8" }).trim();
}
const esc = () => osa('tell application "System Events" to key code 53');
const fromFile = () => osa('tell application "System Events" to tell process "Mewla" to click menu item "Pair a Phone…" of menu "File" of menu bar item "File" of menu bar 1');
async function httpLAN() {
  for (const ip of ips) {
    try {
      const res = await fetch(`http://${ip}:9876/health`, { signal: AbortSignal.timeout(1500) });
      if (res.ok && (await res.json()).daemon_id) return true;
    } catch { /* The default TLS-only listener refuses plain HTTP. */ }
  }
  return false;
}
async function proveOff(label: string) {
  const response = await fetch("http://127.0.0.1:9876/health", { signal: AbortSignal.timeout(3000) });
  if (!response.ok || await httpLAN()) throw new Error(label);
  console.log(label);
}
function startupChoice() {
  try {
    const { choice } = JSON.parse(readFileSync(join(homedir(), ".mewla", "startup-choice.json"), "utf8"));
    return ["later", "lan", "remote", "own"].includes(choice) ? choice : "unknown";
  } catch { return "unavailable"; }
}
async function probe(host: string) {
  const start = performance.now();
  let result: string;
  try {
    const response = await fetch(`http://${host}:9876/health`, { signal: AbortSignal.timeout(1500) });
    if (response.ok) {
      result = (await response.json()).daemon_id ? "healthy" : "unexpected-body";
    } else {
      const tlsOnly = response.status === 400 && (await response.text()).includes("HTTP request to an HTTPS server");
      result = tlsOnly ? "TLS-only" : `HTTP-${response.status}`;
    }
  } catch (error) {
    result = error instanceof Error && error.name === "TimeoutError" ? "timeout" : "unavailable";
  }
  return { result, ms: Math.round(performance.now() - start) };
}
async function observeOff(label: string) {
  const [local, ...lan] = await Promise.all(["127.0.0.1", ...ips].map(probe));
  const choice = startupChoice();
  console.log(`Off check ${label}: ` + JSON.stringify({ local, lan, choice }));
  return choice === "later" && local.result === "healthy" && lan.every((r) => ["unavailable", "TLS-only"].includes(r.result));
}
/** The words on Settings' page ("" while its Connections group is not there). */
function connections() {
  const result = spawnSync("osascript", [join(import.meta.dir, "lan-words.applescript")], { timeout: 60_000, encoding: "utf8" });
  if (result.status !== 0) console.log("Mewla's words were not read: " + (result.stderr || result.error?.message || "").trim().slice(0, 200));
  return result.status === 0 && result.stdout.split("\n").includes("Connections") ? result.stdout : "";
}
function captureSettings(label: string) {
  const words = connections();
  // Its values are this Mac's addresses: only which rows there are goes to the log.
  console.log(`Connections ${label}: ` + (["Anywhere", "This Wi\u2011Fi", "Trusted LAN access", "Turn off LAN", "Turning off"].filter((row) => words.includes(row)).join(", ") || "not there"));
  // The group is under the fold: turn the page until the picture has it.
  for (let turn = 0; turn < 12 && inspect("text", "This Wi").status !== 0; turn++) spawnSync(vision, [screen, "wheel"], { timeout: 12_000 });
  if (inspect("qr").status !== 0) copyFileSync(screen, join(out, `connections-${label}.png`));
}
async function phoneSocket(url: string, daemonId: string) {
  const auth = await buildAuthorizationHeader({ daemonId, purpose: "mewla-connect" });
  const socket = new WebSocket(url, [authSubprotocol(auth)]);
  await until("phone WebSocket did not open", () => socket.readyState === WebSocket.OPEN, 10);
  return socket;
}
async function roundTrip(socket: WebSocket, id: string) {
  let received = false;
  socket.onmessage = ({ data }) => {
    if (typeof data !== "string") return;
    const frame = JSON.parse(data);
    if (frame.type === "link_pong" && frame.request_id === id) received = true;
  };
  socket.send(JSON.stringify({ type: "link_ping", request_id: id }));
  await until("no authenticated phone pong: " + id, () => received, 10);
}

try {
  await proveOff("Fresh install answers locally with LAN off.");
  await observeOff("fresh install");
  // Anywhere first: a Mac that is not signed in offers the sign-in, never a code a phone off this Wi‑Fi cannot use.
  await until("Anywhere did not offer the sign-in from the cat menu", () => inspect("sign-in").status === 0);
  copyFileSync(screen, join(out, "06-pair-anywhere.png"));
  console.log(pressButton("Mewla", "pair-phone-way-wifi"));
  await until("no trusted LAN consent under This Wi-Fi", () => inspect("consent").status === 0);
  copyFileSync(screen, join(out, "06-pair-consent.png"));
  console.log(pressButton("Mewla", "pair-phone-close"));
  await until("Close left the sheet open", () => inspect("closed").status === 0);
  await proveOff("Closing kept LAN off.");
  fromFile();
  await until("File did not open Pair a phone", () => inspect("sign-in").status === 0);
  console.log(pressButton("Mewla", "pair-phone-way-wifi"));
  await until("File did not reach trusted LAN consent", () => inspect("consent").status === 0);
  console.log(pressButton("Mewla", "pair-lan-allow"));
  await until("LAN listener did not open", httpLAN, 120);
  const decodedFile = join(privateDir, "decoded");
  await until("no short-lived scannable code after consent", () => {
    const result = inspect("scan", decodedFile);
    return result.status === 0 && existsSync(decodedFile);
  });
  const scanned = readFileSync(decodedFile, "utf8");
  execFileSync(vision, [screen, "redact", join(out, "06-pair-redacted.png")]);
  installMemoryPlatform({ deviceName: () => "Simulated LAN phone", fetch: (input, init) => fetch(input, init) });
  const target = readPairingLink(scanned);
  if (!target) {
    const url = URL.canParse(scanned) ? new URL(scanned) : null;
    const payload = url?.searchParams.get("p") ?? "";
    const bytes = Buffer.from(payload, "base64url");
    const addressLength = bytes.length >= 3 ? bytes.readUInt16BE(1) : -1;
    console.log(`Decoded QR: url=${!!url}, characters=${scanned.length}, bytes=${bytes.length}, declaredAddressBytes=${addressLength}, version=${bytes[0]}`);
    await until("Copy link unavailable", () => inspect("click", "Copy link").status === 0);
    await wait(500);
    const copied = execFileSync("pbpaste", { encoding: "utf8" }).trim();
    execFileSync("pbcopy", { input: "" });
    throw new Error(`QR rejected: url=${!!url}, bytes=${bytes.length}, declaredAddressBytes=${addressLength}, version=${bytes[0]}, matchesClipboard=${copied === scanned}, clipboardParses=${!!readPairingLink(copied)}`);
  }
  const host = new URL(target.url).hostname;
  if (!ips.includes(host)) throw new Error("Displayed QR hostname " + host + " differs from LAN interfaces " + ips.join(", "));
  const phone = await pairWith(target);
  const socket = await phoneSocket(phone.url, phone.daemonId);
  await roundTrip(socket, "before-dismiss");
  // The code is used: the dialog gives way to the news of the phone, and one Escape leaves nothing open.
  await until("New device paired did not take the dialog's place", () => inspect("notice").status === 0, 20);
  copyFileSync(screen, join(out, "06-new-device.png"));
  esc();
  await until("one Escape left a dialog open", () => inspect("closed").status === 0, 15);
  await roundTrip(socket, "after-dismiss");
  console.log("Bun phone client paired through the displayed LAN QR. The same authenticated WebSocket answered after dismissal.");
  fromFile();
  // Not signed in: Anywhere offers the sign-in again; the LAN code is This Wi-Fi's, at once (no second consent).
  await until("File did not open Pair a phone on Anywhere's sign-in", () => inspect("sign-in").status === 0);
  console.log(pressButton("Mewla", "pair-phone-way-wifi"));
  await until("existing phone route did not show its QR directly", () => inspect("qr").status === 0);
  esc();
  socket.close();
  const daemonJob = `gui/${process.getuid!()}/ai.mewla.daemon`;
  execFileSync("launchctl", ["kickstart", "-k", daemonJob], { timeout: 60_000 });
  const known = { serverUrl: phone.url, daemonId: phone.daemonId, daemonPublicKey: phone.daemonPublicKey };
  await until("old phone did not authenticate after restart", async () => !!(await confirmPairedDevice(known).catch(() => null)), 90);
  const resumed = await phoneSocket(phone.url, phone.daemonId);
  await roundTrip(resumed, "after-restart");
  console.log("Restart retained LAN and the original paired phone authenticated again.");
  osa('tell application "System Events" to keystroke "," using command down');
  try {
    await until("Connections is not in Settings", () => connections().includes("Trusted LAN access"));
    console.log("Settings showed the phone routes in its Connections group.");
    captureSettings("before");
    await observeOff("before click");
    if (startupChoice() !== "lan") throw new Error("expected saved LAN consent before opt-out");
    console.log(pressButton("Mewla", "mac-lan-off"));
    const start = performance.now();
    await until("off action did not persist and recover both listeners", async () => {
      const ok = await observeOff(`${Math.round(performance.now() - start)}ms`);
      if (!ok) await wait(1500);
      return ok;
    }, 100);
    await until("Connections still offers Turn off LAN", () => { const words = connections(); return words !== "" && !words.includes("Turn off LAN"); });
    captureSettings("after-off");
  } catch (error) {
    captureSettings("at-failure");
    throw error;
  }
  await proveOff("Turn off LAN closed the plain HTTP route.");
  execFileSync("launchctl", ["kickstart", "-k", daemonJob], { timeout: 60_000 });
  await until("LAN setting or listener failed to recover after restart", () => observeOff("after restart"));
  await proveOff("LAN remained off after restart.");
  if (!execFileSync(cli, ["devices", "list"], { encoding: "utf8" }).includes("Simulated LAN phone")) throw new Error("turning off LAN lost phone pairing");
} finally {
  rmSync(privateDir, { recursive: true, force: true });
}
