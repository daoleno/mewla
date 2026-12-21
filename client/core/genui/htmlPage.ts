/**
 * The page a card's `<Html>` part runs in (daemon/genui shell.tsx `Html`), the same on every platform: the app's
 * web view (Android, iOS, the Mac) or a sandboxed frame (a browser) loads this page with the agent's HTML put in place
 * of `CARD_HTML_MARK` (attribute-escaped: `escapeCardHtml`). The page itself is the app's, never the card's:
 *
 * - its policy allows inline script and style, data: and blob: pictures, sound and fonts, and nothing from anywhere:
 *   no fetch, XHR, WebSocket, EventSource, beacon, form, frame, worker or base;
 * - the HTML runs inside a `sandbox="allow-scripts"` frame: an opaque origin, so no storage, no cookies, no reach into
 *   the page around it; a frame it makes is another opaque origin, which cannot hand back a fresh window;
 * - before the HTML, a prelude takes away what a policy does not cover (WebRTC, whose STUN requests are not fetches)
 *   and what is never needed (storage, workers, opening windows);
 * - the hosts add their own walls (no network loads, no navigation, no file access, no bridge to the app).
 */

export const CARD_HTML_MARK = "<!--mewla-card-html-->";

export const CARD_HTML_POLICY = [
  "default-src 'none'",
  "script-src 'unsafe-inline'",
  "style-src 'unsafe-inline'",
  "img-src data: blob:",
  "media-src data: blob:",
  "font-src data:",
  "connect-src 'none'",
  "frame-src 'none'",
  "child-src 'none'",
  "worker-src 'none'",
  "manifest-src 'none'",
  "form-action 'none'",
  "base-uri 'none'",
].join("; ");

/** Takes away what the policy does not cover, in the frame before the agent's HTML runs. */
const PRELUDE = `(() => {
  const gone = (o, k) => { try { Object.defineProperty(o, k, { value: undefined, writable: false, configurable: false }); } catch (e) {} };
  for (const k of ["RTCPeerConnection", "webkitRTCPeerConnection", "RTCDataChannel", "RTCIceCandidate", "RTCSessionDescription",
    "WebSocket", "WebTransport", "EventSource", "XMLHttpRequest", "fetch", "Worker", "SharedWorker", "BroadcastChannel",
    "localStorage", "sessionStorage", "indexedDB", "caches", "open", "openDatabase"]) gone(window, k);
  for (const k of ["sendBeacon", "serviceWorker", "mediaDevices", "geolocation", "clipboard", "credentials", "share"]) gone(navigator, k);
})();`;

export interface CardHtmlTheme {
  background: string;
  foreground: string;
  muted: string;
  card: string;
  primary: string;
  border: string;
  font: string;
}

const attr = (text: string) => text.replace(/&/g, "&amp;").replace(/"/g, "&quot;");

/** The agent's HTML as it goes in place of `CARD_HTML_MARK`. */
export function escapeCardHtml(html: string): string {
  return attr(html);
}

/** The page for a card's HTML parts, in the app's colours and type. */
export function cardHtmlPage(theme: CardHtmlTheme): string {
  const inner =
    `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">` +
    `<script>${PRELUDE}</script>` +
    `<style>:root{--background:${theme.background};--foreground:${theme.foreground};--muted:${theme.muted};--card:${theme.card};` +
    `--primary:${theme.primary};--border:${theme.border};color-scheme:light dark}` +
    `html,body{margin:0;padding:0;background:transparent;color:var(--foreground);font:15px/1.4 ${theme.font}}` +
    `canvas,svg,img,video{max-width:100%}</style></head><body>`;
  return (
    `<!doctype html><html><head><meta charset="utf-8">` +
    `<meta http-equiv="Content-Security-Policy" content="${CARD_HTML_POLICY}">` +
    `<meta name="viewport" content="width=device-width,initial-scale=1">` +
    `<style>html,body{margin:0;padding:0;height:100%;background:transparent;overflow:hidden}iframe{border:0;width:100%;height:100%;display:block}</style>` +
    `</head><body><iframe sandbox="allow-scripts" referrerpolicy="no-referrer" srcdoc="${attr(inner)}${CARD_HTML_MARK}"></iframe>` +
    // In a browser this page is itself a frame: its beat tells the page it still answers (a part that loops forever
    // keeps the frames' thread, and the page removes it).
    `<script>if (parent !== window) setInterval(() => parent.postMessage({ mewlaHtmlBeat: 1 }, "*"), 1000);</script></body></html>`
  );
}
