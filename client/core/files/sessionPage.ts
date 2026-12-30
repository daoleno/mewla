import { browserOrigin } from "../link/browserAddress";
import { serverURLNow } from "../link/pinnedTransport";
import { signedFetch } from "../more/daemon";
import type { StoredServer } from "../storedServerContract";
import type { SessionFileBinaryRequest, SessionFileMetadata } from "./sessionFilePreview";

/**
 * An HTML file a Session wrote, shown as a page: the computer serves it by URL under a grant it signs
 * for the page's folder (daemon/server/session_page.go), sandboxed to an origin of its own, so the
 * page's scripts, its CDN libraries and the files beside it load as a browser would load them.
 */
export interface SessionPage {
  url: string;
  /** Its path on the computer, the same at every address the computer answers on. */
  path: string;
  expiresAtMS: number;
}

const PAGE_PREFIX = "/session-page/";

/** The page's URL on the computer as this client reaches it, or null for a path that is not a page grant's. */
export function sessionPageUrl(serverUrl: string, path: string): string | null {
  if (!path.startsWith(PAGE_PREFIX) || path.includes("?") || path.includes("#") || path.includes("\\")) return null;
  try {
    const url = new URL(serverUrl);
    if (url.protocol === "ws:") url.protocol = "http:";
    if (url.protocol === "wss:") url.protocol = "https:";
    if (url.protocol !== "http:" && url.protocol !== "https:") return null;
    const page = new URL(path, url.origin);
    return page.origin === url.origin && page.pathname === path ? page.toString() : null;
  } catch {
    return null;
  }
}

/**
 * Whether the app's own web view shows the page: in a browser always (a frame of the page's own computer), elsewhere
 * any page on http(s). A host `webview.hosts` grants (nsh.json: `127.0.0.1`, where a computer paired through Mewla
 * Relay and Mewla for Mac's own are reached) shows as it is; the page of a computer paired by its address (Wi-Fi/LAN,
 * Tailscale, an https address) shows under the grant of its own origin, made while the app runs (`sessionPageOrigin`,
 * NSH 0.7's `allowOrigin` with `webview.runtimeOrigin`).
 */
export function sessionPageShowsInApp(url: string, os: string): boolean {
  if (os === "web") return true;
  return sessionPageOrigin(url) !== null;
}

/** The page's origin (`http(s)://host[:port]`), the one more origin its web view is granted; null for anything else. */
export function sessionPageOrigin(url: string): string | null {
  try {
    const page = new URL(url);
    return page.protocol === "http:" || page.protocol === "https:" ? page.origin : null;
  } catch {
    return null;
  }
}

/**
 * Run in the page when Back is pressed on a phone or in the full-screen view: one step back in the page's own history,
 * answered by a message, `{back: true}`, or `{back: false}` when it had none to take. No page can ask whether it can
 * go back (a sandboxed one has no Navigation API), so it goes back and listens for having moved: a step within the
 * document fires at once, one to another document first fires `beforeunload`. Injected and answered by message, not
 * the web view's `evaluate`: that one uses `eval`, which a page's own policy may refuse.
 */
export const SESSION_PAGE_BACK_SCRIPT = `(function () {
  function answer(moved) { window.nsh.postMessage(JSON.stringify({ back: moved })); }
  if (history.length < 2) return answer(false);
  var moves = ["popstate", "hashchange", "beforeunload", "pagehide"];
  var timer = setTimeout(done, 400, false);
  function done(moved) {
    clearTimeout(timer);
    moves.forEach(function (name) { removeEventListener(name, yes, true); });
    answer(moved);
  }
  function yes() { done(true); }
  moves.forEach(function (name) { addEventListener(name, yes, true); });
  history.back();
})()`;

/**
 * Takes Back's steps in a shown page. `take` answers false when there was none (or the page does not answer), and Back
 * goes on to close the file. `hear` is given the page's messages and says which were its answers.
 */
export function sessionPageStepper(wait = 2000) {
  let answered: ((moved: boolean) => void) | null = null;
  return {
    take(web: { injectJavaScript: (script: string) => void }): Promise<boolean> {
      return new Promise((resolve) => {
        const done = (moved: boolean) => {
          clearTimeout(timer);
          answered = null;
          resolve(moved);
        };
        const timer = setTimeout(done, wait, false);
        answered = done;
        web.injectJavaScript(SESSION_PAGE_BACK_SCRIPT);
      });
    },
    hear(data: string): boolean {
      let moved: unknown;
      try {
        moved = (JSON.parse(data) as { back?: unknown } | null)?.back;
      } catch {
        return false;
      }
      if (typeof moved !== "boolean") return false;
      answered?.(moved);
      return true;
    },
  };
}

/** Asks the computer for the page's grant (device-signed) and returns its URL. */
export async function grantSessionPage(server: StoredServer, request: SessionFileBinaryRequest): Promise<SessionPage> {
  const response = await signedFetch(server, "POST", "/session-page-grant", "mewla-session-file", {
    body: { worker_id: request.workerId, process_id: request.processId, started_at: request.startedAt, path: request.path, generation: request.generation },
  });
  if (!response.ok) {
    const error = new Error(sessionPageGrantError(response.status)) as Error & { code?: string };
    if (response.status === 409) error.code = "session_file_changed";
    throw error;
  }
  const answer = (await response.json().catch(() => null)) as { version?: unknown; path?: unknown; expires_at_ms?: unknown } | null;
  const url = answer?.version === 1 && typeof answer.path === "string" ? sessionPageUrl(serverURLNow(server), answer.path) : null;
  const expiresAtMS = typeof answer?.expires_at_ms === "number" ? answer.expires_at_ms : 0;
  if (!url || expiresAtMS <= Date.now()) throw new Error("The computer returned an invalid page link. Refresh and try again.");
  return { url, path: answer!.path as string, expiresAtMS };
}

/**
 * A fresh grant's URL for the system browser. On a phone it is one the browser reaches by itself: `url` there is on
 * the app's own tunnel, which stops with the app (core/link/browserAddress.ts). Elsewhere the app keeps running, so
 * the page's own URL does.
 */
export async function grantSessionPageForBrowser(server: StoredServer, request: SessionFileBinaryRequest, os: string): Promise<string> {
  if (os !== "android" && os !== "ios") return (await grantSessionPage(server, request)).url;
  const [page, origin] = await Promise.all([grantSessionPage(server, request), browserOrigin(server)]);
  const url = sessionPageUrl(origin, page.path);
  if (!url) throw new Error("The computer returned an invalid page link. Refresh and try again.");
  return url;
}

function sessionPageGrantError(status: number): string {
  switch (status) {
    case 404:
      return "This computer runs an older Mewla that cannot show HTML pages. Update it, then refresh.";
    case 409:
      return "The Session or file changed before the page could open. Refresh and try again.";
    case 413:
      return "This page is too big to show here. Download it to open it in a browser.";
    case 415:
      return "This file is not an HTML page.";
    default:
      return `Could not open the page (HTTP ${status}). Refresh and try again.`;
  }
}

/**
 * What the page's message asks the app to open in the system browser: a web address only. The page
 * is untrusted, so anything else (the app's own `mewla:` links, `file:`, `javascript:`) is ignored.
 */
export function sessionPageLinkToOpen(data: string): string | null {
  let value: unknown;
  try {
    value = JSON.parse(data);
  } catch {
    return null;
  }
  const open = value && typeof value === "object" ? (value as { open?: unknown }).open : undefined;
  if (typeof open !== "string" || open.length > 4096) return null;
  try {
    const url = new URL(open);
    return (url.protocol === "https:" || url.protocol === "http:") && !url.username && !url.password ? url.toString() : null;
  } catch {
    return null;
  }
}

/** A file of the page that one of its links saves. */
export interface SessionPageFile {
  url: string;
  name: string;
}

/**
 * What the page's message asks the app to save (a download link in the page, daemon/server/session_page_downloads.js):
 * only a file under the page's own grant, read as an attachment, so it is the file's own bytes. Anything else is ignored.
 */
export function sessionPageDownload(data: string, pageUrl: string): SessionPageFile | null {
  try {
    const value = JSON.parse(data) as { download?: unknown; name?: unknown } | null;
    if (!value || typeof value.download !== "string" || value.download.length > 4096) return null;
    const page = new URL(pageUrl);
    const grant = page.pathname.match(/^\/session-page\/[^/]+\//);
    const file = new URL(value.download);
    if (!grant || file.origin !== page.origin || file.username || file.password || !file.pathname.startsWith(grant[0])) return null;
    const name = typeof value.name === "string" ? value.name.slice(0, 255).trim() : "";
    return { url: `${file.origin}${file.pathname}?disposition=attachment`, name: name || "file" };
  } catch {
    return null;
  }
}

/** The page's file as a download needs it: its size and type, asked of the computer under the page's grant. */
export async function sessionPageFileMetadata(file: SessionPageFile, fetchImpl: typeof fetch = fetch): Promise<SessionFileMetadata> {
  const response = await fetchImpl(file.url, { method: "HEAD" });
  if (response.status === 401) throw new Error("This page's link expired. Open the file again, then download.");
  if (response.status === 403) throw new Error("This page can't reach that file. Ask for the file by its path and download it from there.");
  if (!response.ok) throw new Error(`The computer could not send this file (HTTP ${response.status}).`);
  const length = response.headers.get("content-length");
  const size = length === null ? Number.NaN : Number(length);
  if (!Number.isSafeInteger(size) || size < 0) throw new Error("The computer did not say how large this file is.");
  return {
    name: file.name,
    path: file.name,
    relativePath: file.name,
    kind: "unsupported",
    contentType: response.headers.get("content-type") ?? "",
    size,
    modifiedAt: "",
    generation: "session-page",
    tooLarge: false,
    previewLimitBytes: 0,
  };
}

/**
 * Run in the page by the phones' and the Mac's web view: a link or `window.open` to anywhere but the
 * page's own grant asks the app to open it in the system browser, since the web view navigates only
 * within the app. (A browser's frame opens such links in a tab of its own.)
 */
export const SESSION_PAGE_LINKS_SCRIPT = `(function () {
  if (window.__mewlaPageLinks || !window.nsh || !window.nsh.postMessage) return;
  window.__mewlaPageLinks = true;
  window.__mewlaAppSaves = true;
  var grant = location.pathname.match(/^\\/session-page\\/[^/]+\\//);
  var scope = location.origin + (grant ? grant[0] : "/");
  function away(href) {
    try {
      var url = new URL(href, location.href);
      if ((url.protocol === "http:" || url.protocol === "https:") && url.href.indexOf(scope) !== 0) {
        window.nsh.postMessage(JSON.stringify({ open: url.href }));
        return true;
      }
    } catch (e) {}
    return false;
  }
  document.addEventListener("click", function (event) {
    var link = event.target && event.target.closest ? event.target.closest("a[href]") : null;
    if (link && away(link.href)) event.preventDefault();
  }, true);
  var open = window.open;
  window.open = function (href) {
    if (href && away(String(href))) return null;
    return open.apply(window, arguments);
  };
})();`;
