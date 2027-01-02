import { host } from "nsh";
import type { WebViewRef } from "nsh";
import { installPlatform, platform, type SocketLike } from "../../../../core/platform";
import { RemoteSession } from "../RemoteView";

/**
 * The computer's viewer sockets, played by the test. Each socket
 * the app opens (every one, or those `viewer` picks) posts `app.socketOpened` ({url}) and `app.socketClosed` ({url}) when the
 * app closes it; pings are answered with a pong `host.params.rttMs` old (default 20).
 * `app.socketPush` ({message}) sends a text message to every open socket, `app.socketBytes`
 * ({text}) those bytes as a binary message (what an older computer's RFB stream sends), `app.socketEnd`
 * ({reason}) ends them as the computer would. `app.viewer` ({...message}) is what the
 * viewer page says to every session still connecting or live (`connected`, `stats`). The page says `ready` as a
 * real one does once it loads, unless `host.params.viewerSilent` (a page that never comes up). A socket opens 1 ms
 * after it is made, or `host.params.socketOpenMs` (a slow network, where the page says its size first).
 * With `host.params.recordViewer`, what the app tells the page is posted as `app.viewerSent` ({messages}).
 */
const params = host.params as { rttMs?: number; viewerSilent?: boolean; socketOpenMs?: number; mockDrain?: boolean; recordViewer?: boolean };
const open = new Set<FakeSocket>();

class FakeSocket implements SocketLike {
  readyState = 0;
  onopen: ((event: unknown) => void) | null = null;
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onclose: ((event: { code: number; reason: string }) => void) | null = null;
  onerror: ((event: unknown) => void) | null = null;
  binaryType = "arraybuffer";

  constructor(readonly url: string) {
    open.add(this);
    setTimeout(() => {
      if (this.readyState !== 0) return;
      this.readyState = 1;
      host.post("app.socketOpened", { url: this.url });
      this.onopen?.({});
    }, params.socketOpenMs ?? 1);
  }

  send(data: string): void {
    if (this.readyState !== 1 || typeof data !== "string") return;
    const message = JSON.parse(data) as { type?: string; t?: number };
    if (message.type === "ping" && typeof message.t === "number") {
      const t = message.t - (params.rttMs ?? 20);
      setTimeout(() => this.readyState === 1 && this.onmessage?.({ data: JSON.stringify({ type: "pong", t }) }), 0);
    } else host.post("app.socketSent", { url: this.url, message });
  }

  close(): void {
    if (this.readyState > 1) return;
    this.readyState = 3;
    open.delete(this);
    host.post("app.socketClosed", { url: this.url });
  }

  end(reason: string): void {
    if (this.readyState > 1) return;
    this.readyState = 3;
    open.delete(this);
    this.onclose?.({ code: 1000, reason });
  }
}


host.on("app.socketPush", (data) => {
  const { message } = data as { message: unknown };
  for (const socket of open) if (socket.readyState === 1) socket.onmessage?.({ data: JSON.stringify(message) });
});
host.on("app.socketBytes", (data) => {
  const { text } = data as { text: string };
  const bytes = new TextEncoder().encode(text).buffer;
  for (const socket of open) if (socket.readyState === 1) socket.onmessage?.({ data: bytes });
});
host.on("app.socketEnd", (data) => {
  const { reason } = (data ?? {}) as { reason?: string };
  for (const socket of [...open]) socket.end(reason ?? "");
});

const sessions = new Set<RemoteSession>();
const connect = RemoteSession.prototype.connect;
const attach = RemoteSession.prototype.attach;
RemoteSession.prototype.connect = function (this: RemoteSession, prepare?: boolean) {
  sessions.add(this);
  connect.call(this, prepare);
  if (!params.viewerSilent) this.onViewer(JSON.stringify({ type: "ready" }));
};
if (params.recordViewer) {
  RemoteSession.prototype.attach = function (this: RemoteSession) {
    let attempt = 0;
    attach.call(this, { postMessage: (data: string) => {
      const messages = JSON.parse(data);
      host.post("app.viewerSent", { messages });
      if (params.mockDrain) for (const message of messages) {
        if (message.type === "open") attempt = message.attempt;
        if (message.type === "park") queueMicrotask(() => this.onViewer(JSON.stringify({ type: "parked", attempt, presented: 3, through: 0 })));
      }
    } } as WebViewRef);
  };
}
host.on("app.viewer", (message) => {
  for (const session of sessions) if (session.phase() !== "lost") session.onViewer(JSON.stringify(message));
});

/** The app opens its viewer sockets on the fakes above: every socket, or those `viewer` picks (the rest as before). */
export function installViewerSockets(viewer: (url: string) => boolean = () => true): void {
  const real = platform();
  installPlatform({ ...real, openSocket: (url, protocols) => (viewer(url) ? new FakeSocket(url) : real.openSocket(url, protocols)) });
}
