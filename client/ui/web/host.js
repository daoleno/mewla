// The browser's host for the web build (nsh.json `web.host`): what the page has and the app's
// QuickJS runtime does not. Plain browser JavaScript, loaded by the page `nsh package --target web`
// writes; `createHost(player)` runs before the app starts and answers its `host.call`s, and sends
// it events with `player.hostEvent(name, payload)`.
//
// - secure.*: the device key, in localStorage under the keys the Expo web app used
//   (`mewla:secure:<key>`), so a browser paired before the switch stays paired.
// - app.legacyStorage / app.legacyStorageCopied: the Expo web app's other entries (its AsyncStorage
//   wrote them to localStorage as they are: computers, drafts, preferences), copied once.
// - app.origin: the page's origin, the computer's address for a browser that asks to join.
// - links.initial: the pairing link `mewla pair` gives browsers (`<origin>/#pair=<link>`), read once
//   and taken out of the address bar and history.
// - web.*: the address bar, the tab title and the browser's Back and Forward
//   (client/ui/shell/webLocation.ts; core/web/history.ts decides what each step does).
// - files.*: M4's Files contract (client/ui/more/files/host.ts) the browser's way: an
//   `<input type=file>` picker, an XHR upload with progress and abort, and a download the browser itself
//   streams to disk (`<a download>` at the signed read as an attachment), and a picked picture's thumbnail. Files
//   dragged onto a conversation are kept as picked ones (`files.dragOver`, `files.dropped`: listenForDrops).
// - links.pluginReturn: how a Plugins sign-in ended, as the computer's callback sent this tab back
//   (`/plugins?connected=<account>` or `?plugin_error=<step>`, with `service=`): read once and taken
//   out of the address bar, so a reload or Back doesn't replay it.
// - links.openHere: opens a sign-in page in this tab ({url}, http or https); its provider returns
//   the tab to `/plugins`.
// - web.visible / web.visibility: whether the tab is in front of the person (the page's visibilityState and
//   focus' absence alike never pause NSH's web lifecycle): a result read by being seen is only read in a tab shown.
// - web.holdMenu: where a piece of Brain's thread was right-clicked, for its own menu (listenForHoldMenu).
// - web.fullscreen: shows a view full size ({testID, label}: the element NSH drew for it), and locks
//   the keyboard where the browser can (Chrome), so ⌘W, Ctrl+T and Esc reach a remote screen; a
//   frame cannot do it itself (NSH's web views are sandboxed frames without fullscreen), and the
//   click's user activation belongs to this page. Leaving full size unlocks the keyboard.
// - web.clipboardText: the clipboard's text for a remote screen the person right-clicked (its own Paste then finds
//   it), or null. Only in a browser that remembers its answer (Chrome asks once per site); one that would ask at
//   every click (Safari, Firefox) is not asked, and ⌘V or Ctrl+V pastes there as everywhere.
// - mewla.genuiCard: an agent's UI card, run in a sandboxed frame of its own with no network and no storage
//   (makeGenuiCard; the frame's side is client/ui/web/card/frame.js).
//
// The web player has no host posts (only calls reach the page), so the app sends `files.cancel`
// and `files.cancelDownload` as calls in the browser.

const SECURE_PREFIX = "mewla:secure:";
const LEGACY_COPIED = "mewla:web-host:legacy-copied";

function storage() {
  try {
    return window.localStorage;
  } catch {
    // Storage off (some private windows): the app keeps working for this page's life.
    return null;
  }
}

function keyOf(args) {
  const key = args && typeof args.key === "string" ? args.key : "";
  if (!key) throw new Error("secure: key is required");
  return SECURE_PREFIX + key;
}

function legacyEntries() {
  const local = storage();
  if (!local || local.getItem(LEGACY_COPIED) === "1") return null;
  const entries = {};
  for (let index = 0; index < local.length; index++) {
    const key = local.key(index);
    if (!key || !key.startsWith("mewla") || key.startsWith(SECURE_PREFIX) || key === LEGACY_COPIED) continue;
    const value = local.getItem(key);
    if (value !== null) entries[key] = value;
  }
  return Object.keys(entries).length ? entries : null;
}

function initialLink() {
  const fragment = new URLSearchParams(window.location.hash.replace(/^#/, ""));
  if (!fragment.has("pair")) return null;
  const link = (fragment.get("pair") || "").trim();
  window.history.replaceState(window.history.state, "", window.location.pathname + window.location.search);
  return link || null;
}

// --- The address bar and history ---------------------------------------------------------------

/** The app's own state in an entry; anything else (NSH's, an old page's) is not the app's. */
function entryState(state) {
  return state && typeof state === "object" && state.mewla && typeof state.mewla === "object" ? state.mewla : null;
}

function here() {
  return window.location.pathname + window.location.search;
}

/**
 * The app owns the history: NSH's player would otherwise push an entry of its own per page of a
 * stack (`history: true` when the app is the top page, which `nsh package` cannot turn off), and
 * the two would step over each other. Its popstate listener stays; it ignores entries without its
 * `nsh` field, which the app's never have.
 */
function takeHistory(player) {
  if (player && "history" in player) player.history = false;
}

function setLocation(args) {
  const path = typeof args.path === "string" && args.path.startsWith("/") ? args.path : "/";
  // Built fresh: never NSH's fields, which would make its listener step back.
  const state = { mewla: args.state ?? null };
  switch (args.mode) {
    case "push":
      window.history.pushState(state, "", path);
      break;
    case "back":
      window.history.back();
      break;
    case "forward":
      window.history.forward();
      break;
    default:
      window.history.replaceState(state, "", path);
  }
  if (typeof args.title === "string" && args.title) document.title = args.title;
  return null;
}

function pageShown() {
  return document.visibilityState === "visible";
}

function listenForVisibility(player) {
  document.addEventListener("visibilitychange", () => player.hostEvent("web.visibility", { visible: pageShown() }));
}

/**
 * A right click on a piece of Brain's thread (chat/hold/Holdable.tsx) opens Mewla's menu for it, at the pointer. The
 * browser's own stays where it is the better one: with words selected, on a link or a picture, in a field.
 */
function listenForHoldMenu(player) {
  window.addEventListener("contextmenu", (event) => {
    const on = event.target instanceof Element ? event.target : null;
    if (!on?.closest('[data-testid="holdable"]') || on.closest("a, img, input, textarea") || !matchMedia("(pointer: fine)").matches) return;
    if (String(window.getSelection() ?? "")) return;
    event.preventDefault();
    event.stopImmediatePropagation();
    player.hostEvent("web.holdMenu", { x: event.clientX, y: event.clientY });
  }, true);
}

function listenForSteps(player) {
  window.addEventListener("popstate", (event) => {
    player.hostEvent("web.popstate", { path: here(), state: entryState(event.state) });
  });
}

// --- Files -------------------------------------------------------------------------------------

/** The files the person picked, by the handle the app holds (`web-file:<n>`): JS never reads them. */
const picked = new Map();
let pickSequence = 0;
const uploads = new Map();

function remember(file) {
  pickSequence += 1;
  const uri = `web-file:${pickSequence}`;
  picked.set(uri, file);
  return { uri, name: file.name || "upload", mimeType: file.type || null, size: file.size };
}

/** `files.pick {maxCount}` → the picked files, `[]` when the picker was closed. */
function pickFiles(args) {
  const maxCount = Math.max(1, Number(args.maxCount) || 1);
  return new Promise((resolve) => {
    const input = document.createElement("input");
    input.type = "file";
    input.multiple = maxCount > 1;
    input.style.display = "none";
    let settled = false;
    const finish = (files) => {
      if (settled) return;
      settled = true;
      input.remove();
      resolve(files);
    };
    input.addEventListener("change", () => finish(Array.from(input.files || []).slice(0, maxCount).map(remember)));
    // Closing the picker (Chrome 113, Firefox 91, Safari 16.4 and later). No focus-based guess:
    // focus can come back before a slow picker reports its files, and the pick would be lost.
    input.addEventListener("cancel", () => finish([]));
    document.body.appendChild(input);
    // Right away, inside the press that asked: browsers open a picker only for a person's gesture.
    input.click();
  });
}

/**
 * `files.upload {uploadId, url, fileUri, expectedSize, headers}` → `{status, body}`: the picked
 * file itself, POSTed with XHR (fetch has no upload progress). `files.uploadProgress` at most
 * every 200 ms, `totalBytes` -1 when unknown, the last one whole.
 */
function upload(player, args) {
  const file = picked.get(args.fileUri);
  if (!file) return Promise.reject(new Error("Choose the file again to upload it."));
  const uploadId = String(args.uploadId || "");
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    uploads.set(uploadId, xhr);
    let reported = 0;
    const progress = (bytesSent, totalBytes) => player.hostEvent("files.uploadProgress", { uploadId, bytesSent, totalBytes });
    const done = () => uploads.delete(uploadId);
    xhr.open("POST", args.url);
    for (const [name, value] of Object.entries(args.headers || {})) xhr.setRequestHeader(name, String(value));
    xhr.upload.onprogress = (event) => {
      const now = Date.now();
      if (now - reported < 200) return;
      reported = now;
      progress(event.loaded, event.lengthComputable ? event.total : -1);
    };
    xhr.onload = () => {
      done();
      progress(file.size, file.size);
      resolve({ status: xhr.status, body: xhr.responseText });
    };
    xhr.onerror = () => {
      done();
      reject(new Error("Upload could not reach Mewla. Check the connection and retry."));
    };
    xhr.onabort = () => {
      done();
      reject(new Error("Attachment upload cancelled."));
    };
    xhr.send(file);
  });
}

function cancelUpload(args) {
  uploads.get(String(args.uploadId || ""))?.abort();
  return null;
}

/**
 * `files.thumbnail {uri, maxPixels}` → `{dataUrl}` or null: a picked picture scaled so its longer
 * side is at most `maxPixels`, as a JPEG; null when it is not a picture this browser decodes.
 */
async function thumbnail(args) {
  const file = picked.get(args.uri);
  const maxPixels = Number(args.maxPixels) || 0;
  if (!file || !String(file.type).startsWith("image/") || maxPixels <= 0) return null;
  let bitmap;
  try {
    bitmap = await createImageBitmap(file, { imageOrientation: "from-image" });
  } catch {
    return null;
  }
  const factor = Math.min(1, maxPixels / Math.max(bitmap.width, bitmap.height, 1));
  const canvas = document.createElement("canvas");
  canvas.width = Math.max(1, Math.round(bitmap.width * factor));
  canvas.height = Math.max(1, Math.round(bitmap.height * factor));
  const context = canvas.getContext("2d");
  // A JPEG has no transparency: what was clear shows white, not black.
  context.fillStyle = "#ffffff";
  context.fillRect(0, 0, canvas.width, canvas.height);
  context.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
  bitmap.close();
  return { dataUrl: canvas.toDataURL("image/jpeg", 0.85) };
}

/** The browser saves where its settings say: there is no folder to choose. */
function pickDirectory() {
  return { token: "browser-downloads", name: "Downloads" };
}

/**
 * `files.download {downloadId, url, names, ...}` → `{bytesWritten, name, handedOff: true}`: the browser's own
 * download of the signed read, which the daemon answers as an attachment. The browser streams it to disk
 * (nothing is held in the page, whatever the size) and shows its progress and Cancel. The size and name checks
 * of the native hosts are the daemon's: it serves exactly the inspected generation.
 */
function download(args) {
  const name = (Array.isArray(args.names) && args.names[0]) || "download";
  const url = String(args.url || "");
  if (!url) throw new Error("Download URL is invalid.");
  const anchor = document.createElement("a");
  anchor.href = url + (url.includes("?") ? "&" : "?") + "disposition=attachment";
  anchor.download = name;
  anchor.rel = "noopener";
  anchor.style.display = "none";
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  return { bytesWritten: typeof args.expectedSize === "number" ? args.expectedSize : 0, name, handedOff: true };
}

/** The browser's download has its own Cancel; the page holds nothing to stop. */
function cancelDownload() {
  return null;
}

/**
 * `files.saveImage {source, name, mimeType}` → `{name}`: a picture a chat shows, downloaded as the
 * browser downloads (client/ui/chat/pictureActions.tsx). `source` is its original: a data URL the computer
 * read whole, or a web address (a site that refuses other pages its bytes fails, and says so).
 */
async function saveImage(args) {
  const url = String(args.source || "");
  if (!/^(data:image\/|https?:)/i.test(url)) throw new Error("No picture to save.");
  let response;
  try {
    response = await fetch(url, { cache: "no-store" });
  } catch {
    throw new Error("The browser could not read the picture (the site may not allow it).");
  }
  if (!response.ok) throw new Error(`The picture did not download (HTTP ${response.status}).`);
  const blob = await response.blob();
  const name = String(args.name || "") || "picture";
  deliver(args.mimeType && blob.type !== args.mimeType ? new Blob([blob], { type: String(args.mimeType) }) : blob, name);
  return { name };
}

// --- Plugins sign-in return -------------------------------------------------------------------

const PLUGIN_RETURN_KEYS = ["connected", "plugin_error", "service"];

function pluginReturn() {
  if (window.location.pathname !== "/plugins") return null;
  const query = new URLSearchParams(window.location.search);
  const connected = query.get("connected") || "";
  const error = query.get("plugin_error") || "";
  if (!connected && !error) return null;
  const service = query.get("service") || "";
  for (const key of PLUGIN_RETURN_KEYS) query.delete(key);
  const rest = query.toString();
  window.history.replaceState(window.history.state, "", window.location.pathname + (rest ? `?${rest}` : "") + window.location.hash);
  const returned = {};
  if (connected) returned.connected = connected;
  if (error) returned.plugin_error = error;
  if (service) returned.service = service;
  return returned;
}

function openHere(args) {
  const url = new URL(String(args && args.url ? args.url : ""));
  if (url.protocol !== "https:" && url.protocol !== "http:") throw new Error("links.openHere: not a web address");
  window.location.assign(url.href);
  return null;
}

/** `web.fullscreen`: the element of the view `testID` (with `label`, when several) full size; then the keyboard locked. */
async function fullscreen(args) {
  const testID = String(args && args.testID ? args.testID : "");
  const label = args && typeof args.label === "string" ? args.label : null;
  if (!testID) throw new Error("web.fullscreen: testID is required");
  const views = Array.from(document.querySelectorAll("[data-testid]")).filter((el) => el.dataset.testid === testID);
  const view = views.find((el) => label === null || el.getAttribute("aria-label") === label) || views[0];
  if (!view || typeof view.requestFullscreen !== "function") throw new Error("web.fullscreen: this browser cannot show it full size");
  await view.requestFullscreen();
  let keyboardLocked = false;
  if (navigator.keyboard && typeof navigator.keyboard.lock === "function") {
    keyboardLocked = await navigator.keyboard.lock().then(() => true, () => false);
  }
  const frame = view.querySelector("iframe");
  if (frame) frame.focus();
  return { keyboardLocked };
}

function unlockKeyboardOnExit() {
  document.addEventListener("fullscreenchange", () => {
    if (!document.fullscreenElement && navigator.keyboard && typeof navigator.keyboard.unlock === "function") navigator.keyboard.unlock();
  });
}

/** A drop place's testID starts so (client/ui/chat/FileDrop.tsx: Brain's thread, a Session's chat, a Work). */
const DROP_PLACE = '[data-testid^="file-drop-"]';

/**
 * Files dragged into the page from the system (FileDrop.tsx: the app keeps its own web drop, see there): over a drop place
 * the page says which (`files.dragOver {target}`, `target` null once they leave it) and takes the drop
 * (`files.dropped {target, files}`, each file kept as a picked one is, so it uploads and shows as one); anywhere
 * else the drop is refused, so a drop that misses never opens the file in place of the app. Folders are left out.
 * Text and links dragged in are the page's own, as before.
 */
function listenForDrops(player) {
  let over = null;
  let said = 0;
  let leaving = 0;
  const hasFiles = (event) => Array.from(event.dataTransfer?.types || []).includes("Files");
  const placeAt = (event) => {
    const element = event.target instanceof Element ? event.target : null;
    return element?.closest(DROP_PLACE)?.getAttribute("data-testid") ?? null;
  };
  // Said again every half second while it lasts: a place made again during the drag (the page it is on came
  // back) hears where the files are too.
  const say = (target) => {
    if (target === over && (target === null || Date.now() - said < 500)) return;
    over = target;
    said = Date.now();
    player.hostEvent("files.dragOver", { target });
  };
  const moving = (event) => {
    if (!hasFiles(event)) return;
    event.preventDefault();
    clearTimeout(leaving);
    const target = placeAt(event);
    event.dataTransfer.dropEffect = target ? "copy" : "none";
    say(target);
  };
  window.addEventListener("dragenter", moving, true);
  window.addEventListener("dragover", moving, true);
  // A leave is followed by the next element's enter; only one with none after it left the page.
  window.addEventListener("dragleave", (event) => {
    if (!hasFiles(event)) return;
    clearTimeout(leaving);
    leaving = setTimeout(() => say(null), 80);
  }, true);
  window.addEventListener("drop", (event) => {
    if (!hasFiles(event)) return;
    event.preventDefault();
    clearTimeout(leaving);
    const target = placeAt(event);
    say(null);
    if (!target) return;
    const items = Array.from(event.dataTransfer.items || []);
    const files = Array.from(event.dataTransfer.files || []).filter((file, index) => !items[index]?.webkitGetAsEntry?.()?.isDirectory);
    if (files.length) player.hostEvent("files.dropped", { target, files: files.map(remember) });
  }, true);
}

// --- The page's scale ---------------------------------------------------------------------------
// A window wider than a laptop's (client/DESIGN.md "Scale") is the same app, larger: the page's root is zoomed by
// one number, so type, spacing, icons, radii and hit targets keep their proportions and the layout lays out in the
// zoomed pixels (a 3440 window is a 2293 one at 1.5). CSS `zoom` on the root, not on <html> or <body>: NSH measures
// its text on a hidden span in <body> and reads the root's own size, and NSH undoes a CSS zoom in every pointer
// position it reads; a zoom on the page would measure every word at the zoomed width.

/** The widest window the app draws at its own size: a 1440 laptop. */
const SCALE_FROM = 1440;
/** The window width where the scale reaches its top (a 34" ultrawide), and the top. */
const SCALE_TO = 3440;
const SCALE_TOP = 1.5;
/** The layout is never shorter than this once scaled: nothing overflows a short window. */
const SCALE_MIN_HEIGHT = 720;

/**
 * The scale of a window of `width` x `height` CSS pixels (the page's own, so the browser's zoom is counted): 1 up to
 * 1440, growing linearly to 1.5 at 3440 and held there, bounded by the height so the scaled layout keeps 720 of it,
 * in steps of 0.05 (a window dragged wider does not lay out at every pixel). Never under 1.
 */
export function pageScale(width, height) {
  if (!(width > SCALE_FROM)) return 1;
  const byWidth = 1 + (SCALE_TOP - 1) * Math.min(1, (width - SCALE_FROM) / (SCALE_TO - SCALE_FROM));
  const byHeight = height > 0 ? height / SCALE_MIN_HEIGHT : 1;
  return Math.max(1, Math.round(Math.min(byWidth, byHeight) * 20) / 20);
}

/** Keeps the root zoomed by `pageScale` of the window, as the window changes. Before the app starts, so it lays out at the scale from its first frame. */
function keepPageScale() {
  const root = document.getElementById("app");
  // Only where NSH can read the zoom the standard way (`currentCSSZoom`: Chrome 128, Edge, Firefox 126): a browser
  // with the old non-standard `zoom` reports pointer positions its own way, and keeps the app at its size.
  if (!root || !("currentCSSZoom" in Element.prototype)) return;
  let applied = 1;
  const apply = () => {
    const scale = pageScale(window.innerWidth, window.innerHeight);
    if (scale === applied) return;
    applied = scale;
    if (scale === 1) root.style.removeProperty("zoom");
    else root.style.zoom = String(scale);
  };
  apply();
  window.addEventListener("resize", apply);
}

// --- The clipboard -------------------------------------------------------------------------------------------------

async function clipboardText() {
  try {
    const answer = await window.navigator.permissions.query({ name: "clipboard-read" });
    if (answer.state === "denied") return null;
    return (await window.navigator.clipboard.readText()) || null;
  } catch {
    return null;
  }
}

// --- An agent's UI card (`mewla.genuiCard`, client/ui/chat/genui/contract.ts) --------------------------------------
// A card's code runs on the browser's own JavaScript engine here, not in an engine of its own as on the phone and the
// Mac, so the frame it runs in is the boundary: `sandbox="allow-scripts"` (an opaque origin: no storage, cookies or
// access to this page) with a policy of its own (cardFramePage: no network, no frames, images only from data: and
// blob:). The frame imports NSH's web runtime from this origin; the page fetches the card runtime (an NSH runtime
// linked with all of `nsh`, `nsh/base` and `nsh/base/plot`: client/genui-web) once, when the first card shows, and
// posts each frame its bytes. client/ui/web/card/frame.js is the frame's side of the bridge.

/** The card runtime (scripts/build-web-ui.sh) and the frame's script, at the page's origin. */
const CARD_RUNTIME = "/card/runtime.wasm";
const CARD_FRAME = "/card/frame.js";
/** As long as a card may take to show once its engine is up, and the height it has until it says (GenuiCard.kt's LOAD_MS, PLACEHOLDER). */
const CARD_LOAD_MS = 5000;
/** As long as the engine may take to start (the runtime's 5 MB on a slow link): not the card's time. */
const CARD_ENGINE_MS = 60000;
const CARD_PLACEHOLDER = 120;
/** The tallest a card may say it is: a card, not a page. */
const CARD_MAX_HEIGHT = 4000;
/** How long a shown card's frame may go without its beat (frame.js, each second) while the page is in view. */
const CARD_SILENT_MS = 8000;

/**
 * Cards run in no browser for now: every browser shows a card's title and that the Mewla app runs it, and its agent is
 * never told it failed there. The apps, whose engines cap a card (64 MB, a time limit), are where cards run. What would
 * let a browser run them again (switch WEB_CARDS on, and build the web UI with MEWLA_WEB_CARDS=1 so it carries the card
 * runtime, scripts/build-web-ui.sh):
 * - cards served from a site of their own (another host name), so the browser gives each its own process. Chromium
 *   groups a site's sandboxed frames in one process: a card that loops forever shares it with the Session's terminal
 *   frame, which stays frozen until the page is reloaded (the watchdog below removes the card, not the process).
 * - a real memory cap for a card's frame: a page cannot measure its frame's memory, and a card grew to 14 GB.
 * The frame, its bridge and its watchdog below are kept for then.
 */
export const WEB_CARDS = false;

export function cardsRunInBrowser(navigator_) {
  return WEB_CARDS && framesIsolated(navigator_);
}

/**
 * Whether this browser gives a sandboxed frame a process of its own, so a card that loops forever stops only its frame.
 * Desktop Chromium does. Safari's WebKit runs the frame on the page's thread (such a card freezes the page). In Firefox
 * NSH's runtime cannot start in the frame at all (its import map comes after a module load). Chrome on a phone isolates
 * only some sites.
 */
export function framesIsolated(navigator_) {
  const data = navigator_?.userAgentData;
  return !!data && Array.isArray(data.brands) && data.mobile === false;
}

/**
 * The card frame's document (its `srcdoc`) for a page at `origin`. Its policy applies with this page's, which the
 * frame inherits: the stricter of each holds. Scripts only from this origin (the frame's script and NSH's runtime),
 * blob: and inline (NSH's runtime makes the card's modules and their import map that way), no connections at all.
 */
export function cardFramePage(origin) {
  const policy = [
    "default-src 'none'",
    `script-src ${origin} blob: 'unsafe-inline' 'wasm-unsafe-eval'`,
    "style-src 'unsafe-inline'",
    "img-src data: blob:",
    "font-src data:",
    "connect-src 'none'",
    "frame-src 'none'",
    "worker-src 'none'",
    "form-action 'none'",
    "base-uri 'none'",
  ].join("; ");
  return `<!doctype html><html><head><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="${policy}">` +
    `<style>html,body{margin:0;background:transparent;color-scheme:light dark;overflow:hidden}#card{position:relative;width:100%;height:100vh}</style>` +
    `</head><body><div id="card"></div><script src="${origin}${CARD_FRAME}"></script></body></html>`;
}

/**
 * What a card frame's message asks of the page, checked as the native hosts check it: `{event, data}` for the
 * component, or `{failed}`, or null for anything else. The card can post whatever the frame can, so nothing but the
 * four `genui.*` messages of these shapes gets through.
 */
export function cardHostMessage(message) {
  if (!message || typeof message !== "object") return null;
  if (message.type === "beat") return { beat: true };
  if (message.type === "started") return { started: true };
  if (message.type === "failed") {
    const failed = { failed: String(message.message ?? "the card failed").slice(0, 2000) };
    return message.host === true ? { ...failed, host: true } : failed;
  }
  if (message.type !== "host") return null;
  const args = message.args && typeof message.args === "object" && !Array.isArray(message.args) ? message.args : {};
  switch (message.name) {
    case "genui.size": {
      const height = Number(args.height);
      if (!Number.isFinite(height) || height < 0) return null;
      return { event: "size", data: { height: Math.min(Math.ceil(height), CARD_MAX_HEIGHT) } };
    }
    case "genui.send":
      return { event: "send", data: { label: String(args.label ?? "").slice(0, 200), context: args.context && typeof args.context === "object" && !Array.isArray(args.context) ? args.context : {} } };
    case "genui.state":
      return args.state && typeof args.state === "object" && !Array.isArray(args.state) ? { event: "state", data: { state: args.state } } : null;
    case "genui.error":
      return { failed: String(args.message ?? "the card failed").slice(0, 2000) };
  }
  return null;
}

let cardRuntime = null;
/** The card runtime's bytes, fetched once; a failed fetch is tried again by the next card. */
function cardRuntimeBytes() {
  cardRuntime ??= fetch(CARD_RUNTIME).then((response) => {
    if (!response.ok) throw new Error(`the card runtime could not be loaded (HTTP ${response.status})`);
    return response.arrayBuffer();
  });
  cardRuntime.catch(() => { cardRuntime = null; });
  return cardRuntime;
}

/** `mewla.genuiCard` on the web, as GenuiCard.kt is on Android: one frame per card bundle. */
function makeGenuiCard(ctx) {
  const element = document.createElement("div");
  element.style.position = "relative";
  let source = null, params = null, scheme = "light", answered = null;
  let loaded = null, frame = null, timer = 0, watch = 0, beat = 0, ready = false, up = false, started = 0, sent = null;
  const clear = () => {
    clearTimeout(timer);
    clearInterval(watch);
    window.removeEventListener("message", onMessage);
    document.removeEventListener("visibilitychange", onVisible);
    frame?.remove();
    frame = null;
  };
  const failed = (message, host, stopped) => {
    clear();
    ctx.emit("error", { message, ...(host ? { host: true } : {}), ...(stopped ? { stopped: true } : {}) });
  };
  // A hidden page's timers are slowed (to once a minute in Chrome): its frames' beats are not missed then.
  function onVisible() {
    beat = performance.now();
  }
  const post = (message, transfer) => frame?.contentWindow?.postMessage(message, "*", transfer ?? []);
  function onMessage(event) {
    if (!frame || event.source !== frame.contentWindow) return;
    if (event.data?.type === "loaded" && !sent) {
      sent = { scheme, answered };
      cardRuntimeBytes().then((bytes) => {
        const copy = bytes.slice(0);
        post({ type: "start", runtime: cardRuntimeURL(), wasm: copy, code: source, params: { scheme, params: params ?? {} } }, [copy]);
      }, (error) => failed(String(error?.message ?? error)));
      return;
    }
    const asked = cardHostMessage(event.data);
    if (!asked) return;
    if (asked.beat) {
      beat = performance.now();
      return;
    }
    if (asked.started) {
      if (up) return;
      up = true;
      // The card's own time starts now: one that never says its size (it spins from its first line) is stopped.
      clearTimeout(timer);
      timer = setTimeout(() => { if (!ready) failed(`the card did not show within ${CARD_LOAD_MS / 1000} s`, false, true); }, CARD_LOAD_MS);
      return;
    }
    if (asked.failed) return failed(asked.failed, asked.host);
    if (asked.event === "size") {
      ctx.setSize(0, asked.data.height);
      if (!ready) {
        ready = true;
        clearTimeout(timer);
        // A card that keeps its frame's thread (a loop that never ends) stops its beats: it is stopped as one that
        // never showed is, its frame removed, which ends its process.
        beat = performance.now();
        watch = setInterval(() => {
          if (document.visibilityState !== "hidden" && performance.now() - beat > CARD_SILENT_MS) failed(`the card stopped responding for ${CARD_SILENT_MS / 1000} s`, false, true);
        }, 1000);
        ctx.emit("ready", { ms: Math.round(performance.now() - started) });
        // What changed while it started.
        if (sent.scheme !== scheme) post({ type: "event", name: "genui.scheme", payload: scheme });
        if (JSON.stringify(sent.answered) !== JSON.stringify(answered)) post({ type: "event", name: "genui.answered", payload: answered });
      }
      frame.style.height = `${asked.data.height}px`;
    }
    ctx.emit(asked.event, asked.data);
  }
  const load = () => {
    if (source == null || params == null) return;
    if (!cardsRunInBrowser(window.navigator)) return failed("cards run in the Mewla app, not in this browser", true);
    const key = JSON.stringify([source, params]);
    if (key === loaded) return;
    loaded = key;
    clear();
    ready = false;
    up = false;
    sent = null;
    started = performance.now();
    frame = document.createElement("iframe");
    frame.setAttribute("sandbox", "allow-scripts");
    frame.setAttribute("title", "Card");
    // The frame and its document take the same color-scheme, or the browser paints an opaque backdrop behind the card.
    frame.style.cssText = "display:block;width:100%;border:0;background:transparent;color-scheme:light dark";
    frame.style.height = `${CARD_PLACEHOLDER}px`;
    frame.srcdoc = cardFramePage(window.location.origin);
    window.addEventListener("message", onMessage);
    document.addEventListener("visibilitychange", onVisible);
    element.replaceChildren(frame);
    ctx.setSize(0, CARD_PLACEHOLDER);
    // An engine that never starts (its runtime never came) is the browser's failure, not the card's: the agent is not
    // told and the card may run another time. Removing the frame ends it.
    timer = setTimeout(() => { if (!up) failed(`the card engine did not start within ${CARD_ENGINE_MS / 1000} s`, true); }, CARD_ENGINE_MS);
  };
  return {
    element,
    setProp(name, value) {
      switch (name) {
        case "source": source = typeof value === "string" && value ? value : null; break;
        case "params": params = value && typeof value === "object" ? value : null; break;
        case "scheme":
          scheme = value === "dark" ? "dark" : "light";
          if (ready) post({ type: "event", name: "genui.scheme", payload: scheme });
          return;
        case "answered":
          answered = value ?? null;
          if (ready) post({ type: "event", name: "genui.answered", payload: answered });
          return;
        default:
          return;
      }
      load();
    },
    destroy: clear,
  };
}

/** How long a card's HTML part may go without its page's beat (core/genui/htmlPage.ts) while the page is in view. */
const HTML_SILENT_MS = 8000;
const HTML_MARK = "<!--mewla-card-html-->";

/**
 * `mewla.cardHtml` (client/ui/chat/genui/contract.ts `CardHtmlView`): an answer's `<Html>` part in a browser, which runs
 * no card engine. The page is the app's (core/genui/htmlPage.ts `cardHtmlPage`: no connections, the HTML in a frame of
 * its own), loaded as this frame's document in a `sandbox="allow-scripts"` frame: an opaque origin, nothing of this
 * page's reachable. A part that keeps its frames' thread stops their beat and is removed (`error {stopped}`).
 */
export function makeCardHtml(ctx) {
  const element = document.createElement("div");
  element.style.position = "relative";
  let html = null, page = null, height = 240, frame = null, watch = 0, beat = 0, shown = "";
  const onMessage = (event) => {
    if (frame && event.source === frame.contentWindow && event.data?.mewlaHtmlBeat === 1) beat = performance.now();
  };
  const onVisible = () => { beat = performance.now(); };
  const clear = () => {
    clearInterval(watch);
    window.removeEventListener("message", onMessage);
    document.removeEventListener("visibilitychange", onVisible);
    frame?.remove();
    frame = null;
  };
  const load = () => {
    if (html == null || !page) return;
    const doc = page.replace(HTML_MARK, html.replace(/&/g, "&amp;").replace(/"/g, "&quot;"));
    if (doc === shown) return;
    shown = doc;
    clear();
    frame = document.createElement("iframe");
    frame.setAttribute("sandbox", "allow-scripts");
    frame.setAttribute("referrerpolicy", "no-referrer");
    frame.setAttribute("title", "Part of the answer");
    frame.style.cssText = `display:block;width:100%;height:${height}px;border:0;background:transparent;color-scheme:light dark`;
    frame.srcdoc = doc;
    window.addEventListener("message", onMessage);
    document.addEventListener("visibilitychange", onVisible);
    beat = performance.now();
    watch = setInterval(() => {
      if (document.visibilityState !== "hidden" && performance.now() - beat > HTML_SILENT_MS) {
        clear();
        ctx.emit("error", { message: `the part stopped responding for ${HTML_SILENT_MS / 1000} s`, stopped: true });
      }
    }, 1000);
    element.replaceChildren(frame);
    ctx.setSize(0, height);
  };
  return {
    element,
    setProp(name, value) {
      if (name === "html") html = typeof value === "string" ? value : null;
      else if (name === "htmlPage") page = typeof value === "string" ? value : null;
      else if (name === "height") {
        height = Math.max(40, Math.min(2000, Number(value) || 240));
        if (frame) frame.style.height = `${height}px`;
        ctx.setSize(0, height);
        return;
      } else return;
      load();
    },
    destroy: clear,
  };
}

/** NSH's web runtime this page runs (the page's `#nsh-app`), which the card frames import too. */
function cardRuntimeURL() {
  const app = JSON.parse(document.getElementById("nsh-app")?.textContent ?? "{}");
  return new URL(app.runtime ?? "", window.location.origin).href;
}

export function createHost(player) {
  // `nsh test` loads this module outside a browser: the page's objects are only touched in one.
  if (typeof window !== "undefined") {
    if (player?.registerComponent) player.registerComponent("mewla.genuiCard", makeGenuiCard);
    if (player?.registerComponent) player.registerComponent("mewla.cardHtml", makeCardHtml);
    keepPageScale();
    takeHistory(player);
    if (player) listenForSteps(player);
    if (player) listenForVisibility(player);
    if (player) listenForDrops(player);
    if (player) listenForHoldMenu(player);
    unlockKeyboardOnExit();
  }
  const handlers = {
    "secure.get": (args) => storage()?.getItem(keyOf(args)) ?? null,
    "secure.set": (args) => {
      storage()?.setItem(keyOf(args), String(args.value ?? ""));
      return null;
    },
    "secure.remove": (args) => {
      storage()?.removeItem(keyOf(args));
      return null;
    },
    "app.legacyStorage": () => legacyEntries(),
    "app.legacyStorageCopied": () => {
      storage()?.setItem(LEGACY_COPIED, "1");
      return null;
    },
    "app.origin": () => window.location.origin,
    "web.cardsRun": () => cardsRunInBrowser(window.navigator),
    "links.initial": () => initialLink(),
    "web.initialPath": () => ({ path: here(), state: entryState(window.history.state) }),
    "web.setLocation": (args) => setLocation(args),
    "web.visible": () => pageShown(),
    "files.pick": (args) => pickFiles(args),
    "files.upload": (args) => upload(player, args),
    "files.cancel": (args) => cancelUpload(args),
    "files.pickDirectory": () => pickDirectory(),
    "files.download": (args) => download(args),
    "files.cancelDownload": (args) => cancelDownload(args),
    "files.canSaveImage": () => true,
    "files.saveImage": (args) => saveImage(args),
    "files.thumbnail": (args) => thumbnail(args),
    "links.pluginReturn": () => pluginReturn(),
    "links.openHere": (args) => openHere(args),
    "web.fullscreen": (args) => fullscreen(args),
    "web.clipboardText": () => clipboardText(),
  };
  return {
    call(name, args) {
      const handler = handlers[name];
      if (!handler) throw new Error(`${name} is not available in the browser`);
      return handler(args ?? {});
    },
  };
}
