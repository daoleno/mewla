import { cleanup, Clipboard, effect, host, Keyboard, keyboardFrame, lifecycle, platform, Scroll, signal, Text, untracked, View, WebView } from "nsh";
import { Input } from "nsh/base";
import type { InputRef, WebViewRef } from "nsh";
import { Button } from "nsh/base";
import { ScreenConnection, type ScreenRoute } from "../../../core/screen/screen";
import { activeModifiers, COMMIT_SETTLE_MS, FIELD_RESET_MS, FieldTyping, fieldNeedsReset, KEYBOARD_SENTINEL, NO_MODIFIERS, spendModifiers, tapModifier, typingKeyboardStep, type ModifierState } from "../../../core/screen/screenPageModel";
import { startLiveDeadline, LIVE_DEADLINE_REASON } from "../../../core/screen/screenLiveDeadline";
import { viewerErrorReason, watchViewer } from "../../../core/screen/viewerWatch";
import { parseScreenViewerMessage, type PasteWhy, type ScreenHostMessage, type ScreenKey, type ScreenModifier } from "../../../core/screen/screenViewerProtocol";
import type { ScreenStreamStats } from "../../../core/screen/screenStream";
import { keyboardLift } from "../../../core/shell/belowStack";
import { belowSections } from "../../shell/below";
import { echoLine, echoNextChange, fitMessage, NO_REFLOW, pushEcho, RESHAPE_SETTLE_MS, shapeMessage, shapeTurned, shouldFit, type EchoEntry, type StageReflow, type StageSize } from "../../../core/screen/stage";
import type { StoredServer } from "../../../core/storedServerContract";
import { SCREEN_VIEWER_SOURCE } from "./viewerSource";
import { screenWebViewScrolls } from "../../../core/screen/viewerHost";
import { viewerBaseUrl } from "../../viewerBase";
import { keepPicture } from "./lastPicture";
import { writeClipboard } from "../../kit/clipboard";
import { showAlert } from "../../shell/alert";
import { haptic } from "../../shell/haptics";
import { currentTransport } from "../../session";
import { screenUnopenedReport } from "../../../core/screen/screenUnopened";
import { holdsApp } from "../../shell/held";

export interface RemoteModifier {
  key: ScreenModifier;
  label: string;
  name: string;
}

export const LINUX_MODIFIERS: RemoteModifier[] = [
  { key: "Control", label: "Ctrl", name: "Control" },
  { key: "Option", label: "Alt", name: "Alt" },
  { key: "Shift", label: "Shift", name: "Shift" },
];
/** Windows' own: Command is the Windows key there. */
export const WINDOWS_MODIFIERS: RemoteModifier[] = [...LINUX_MODIFIERS, { key: "Command", label: "Win", name: "Windows key" }];
export const MAC_MODIFIERS: RemoteModifier[] = [
  { key: "Command", label: "⌘", name: "Command" },
  { key: "Control", label: "⌃", name: "Control" },
  { key: "Option", label: "⌥", name: "Option" },
  { key: "Shift", label: "⇧", name: "Shift" },
];
/** The keys a phone keyboard lacks, in the bar docked above it: editing first, then the arrows. */
const EDIT_KEYS: { key: ScreenKey; label: string; name: string }[] = [
  { key: "BackSpace", label: "⌫", name: "Backspace" },
  { key: "Return", label: "↵", name: "Return" },
  { key: "Tab", label: "Tab", name: "Tab" },
  { key: "Escape", label: "Esc", name: "Escape" },
];
const KEYS: { key: ScreenKey; label: string; name: string }[] = [
  { key: "Left", label: "←", name: "Left arrow" },
  { key: "Up", label: "↑", name: "Up arrow" },
  { key: "Down", label: "↓", name: "Down arrow" },
  { key: "Right", label: "→", name: "Right arrow" },
];

export function modifiersFor(os: string | undefined): RemoteModifier[] {
  return os === "darwin" || os === "macos" ? MAC_MODIFIERS : os === "windows" ? WINDOWS_MODIFIERS : LINUX_MODIFIERS;
}

/**
 * Whether there is a soft keyboard to bring up (a hidden field, the key bar and a keyboard button): on a phone or a
 * tablet. A desktop, Mewla for Mac as much as a browser, has a keyboard of its own. Whatever keyboard a device has,
 * a click or a tap gives the picture its keys: the viewer sends every one, shortcuts and paste included.
 */
export function needsSoftKeyboard(): boolean {
  return !platform.desktop;
}

/** "Full size" is offered where the page host can do it: a browser with a keyboard of its own (parity #29). */
export function canShowFullSize(): boolean {
  return platform.os === "web" && platform.desktop && host.available();
}

/** The viewer shows its own pointer over the picture, so the computer leaves its cursor out: everywhere but a desktop browser. */
function drawsPointer(): boolean {
  return platform.os !== "web" || !platform.desktop;
}

/** What this device's clipboard holds, for the computer: its text, else its picture as a data URL. */
async function localClipboard(why: PasteWhy): Promise<{ text?: string; image?: string }> {
  // A right click is not a paste yet: a browser is asked only where it can answer without a question at every click.
  if (why === "menu" && platform.os === "web") {
    const text = await host.call("web.clipboardText").catch(() => null);
    return typeof text === "string" && text ? { text } : {};
  }
  const text = await Clipboard.readText().catch(() => "");
  if (text || why === "menu") return text ? { text } : {};
  // Android's clipboard gives an app text only.
  const picture = await Clipboard.readImage().catch(() => null);
  if (!picture) return {};
  // A page may not fetch the data: address it was handed (its content policy); it holds the picture already.
  if (picture.url.startsWith("data:")) return { image: picture.url };
  const answer = await fetch(picture.url);
  const type = answer.headers.get("content-type") || "image/png";
  return { image: `data:${type};base64,${Buffer.from(await answer.arrayBuffer()).toString("base64")}` };
}

/** The viewer document: it plays the computer's video over WebRTC; the app carries its signalling. */
export function viewerHtml(): string {
  const source = SCREEN_VIEWER_SOURCE.replace(/<\/(script)/gi, "<\\/$1");
  return `<!doctype html><html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1,user-scalable=no">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data: blob:; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'none'; form-action 'none'; base-uri 'none'">
<style>html,body{margin:0;width:100%;height:100%;background:black;overflow:hidden}</style>
</head><body><script type="module">${source}</script></body></html>`;
}

let html: string | null = null;

/** "paused": the app went away; the view keeps its last picture and connects again when the app comes back. */
export type RemotePhase = "connecting" | "live" | "paused" | "lost";

/**
 * How long a view coming back shows its last picture, kept still, before it also shows that it is still connecting.
 * A view on the same network is live again well within it; one through Mewla Relay takes about two seconds, and the
 * wait then shows.
 */
export const STILL_QUIET_MS = 1_500;

/** How long after the picture lost the keyboard the app knows whether it went away itself. */
const KEYS_SETTLE_MS = 300;

/** What the viewer page measures of the stream, once a second. */
export interface ViewerStats {
  fps: number;
  kbps: number;
  inputMs: number | null;
}

/** How often the computer hears what the phone saw of the picture (`RemoteSession.tellSeen`). */
const SEEN_EVERY_MS = 5_000;

/**
 * One live view of a remote screen: the socket to the computer, the viewer in
 * its WebView, and what passes between them: the WebRTC signalling both ways
 * and the control messages. The picture and the input go peer to peer.
 */
export class RemoteSession {
  readonly phase = signal<RemotePhase>("connecting");
  /** The viewer shows the last picture, still, until this connection's first frame (paused, or coming back). */
  readonly still = signal(false);
  /** Connecting has taken longer than STILL_QUIET_MS. */
  private readonly overdue = signal(false);
  private overdueTimer: ReturnType<typeof setTimeout> | null = null;
  /** The viewer shows a picture: the stream's, or the last one kept still. A close that does not keep it drops it. */
  private pictured = false;
  readonly reason = signal<string | null>(null);
  readonly locked = signal(false);
  /** Every pong is a sample, even one as long as the last. */
  readonly rtt = signal<number | null>(null, { equals: false });
  readonly stats = signal<ScreenStreamStats | null>(null);
  readonly viewerStats = signal<ViewerStats | null>(null);
  /** Why the person's input does not reach what the agent display shows ("" when it does). */
  readonly inputProblem = signal("");
  /** Why the computer's own screen is not laid out for this phone ("layout", "asleep"), or "". */
  readonly shapeProblem = signal("");
  /** How an agent display's browser window is shown: laid out for this view (reflow sessions). */
  readonly reflow = signal<StageReflow>(NO_REFLOW, { equals: (a, b) => a.on === b.on && a.host === b.host });
  /** The view's size as the viewer measured it. */
  readonly viewSize = signal<StageSize | null>(null);
  /** The shape the computer's own screen was last asked to be laid out in (when this view opened, or after a turn). */
  private shaped: { width: number; height: number } | null = null;
  private reshapeTimer: ReturnType<typeof setTimeout> | null = null;
  /** The size the window was last laid out for. */
  private fitted: StageSize | null = null;
  private connection: ScreenConnection | null = null;
  private web: WebViewRef | null = null;
  private viewerReady = false;
  private outbox: ScreenHostMessage[] = [];
  private stopDeadline: (() => void) | null = null;
  /** Watches for the viewer page to come up (watchViewer), until it says it is ready. */
  private stopViewerWatch: (() => void) | null = null;
  private attempt = 0;
  private standby = false;
  private parking = false;
  private presented = 0;
  private written = 0;
  private parkTimeout?: ReturnType<typeof setTimeout>;
  private generation = 0;
  idle = false;

  /** Only a foreground, visible card may call this. The server has a
   * separate authenticated door which cannot start a view before reveal. */
  prepare(): void {
    this.connect(true);
  }

  reveal(): void {
    if (!this.idle) return;
    this.idle = false;
    // A late frame is never allowed to open the next view. With a missing
    // receipt or dropped frames use the usual fresh view, after disposal.
    if (!this.standby || !this.connection || this.parking || this.presented !== this.written) return this.connect();
    this.openedAt = Date.now();
    this.firstMs = this.socketMs = this.seenAt = 0;
    this.phase.set("connecting");
    const attempt = this.attempt;
    this.stopDeadline?.();
    this.stopDeadline = startLiveDeadline(() => {
      if (attempt === this.attempt) this.lose(LIVE_DEADLINE_REASON);
    });
    if (!this.parking && this.connection.wasOpen) this.beginView();
  }

  private beginView(): void {
    this.post([{ type: "reveal" }]);
    if (!this.connection?.control({ type: "reveal", presented: this.presented })) return this.connect();
    this.fitIfNeeded();
  }

  park(): void {
    if (this.idle) return;
    this.idle = true;
    this.generation++;
    this.stopDeadline?.();
    this.stopDeadline = null;
    this.pictured = false;
    this.still.set(false);
    this.phase.set("paused");
    this.laidOut(NO_REFLOW);
    this.fitted = null;
    this.hasKeys = false;
    if (!this.standby || !this.connection?.wasOpen || !this.firstMs) return this.disconnect("left");
    this.parking = true;
    this.written = -1;
    this.post([{ type: "park" }]);
    this.parkTimeout = setTimeout(() => {
      if (!this.parking) return;
      if (this.idle) this.disconnect("left");
      else this.connect();
    }, 250);
  }

  constructor(
    private readonly server: StoredServer,
    private readonly options: {
      watch?: boolean;
      /** Time spent checking access before the viewer could connect. */
      beforeMs?: number;
      /** The phone's view in points, when the computer may lay its screen out in that shape (its own screen, taken). */
      shape?: () => { width: number; height: number } | null;
      worker?: string;
      route?: ScreenRoute;
      align: "top" | "center" | "across";
      /** The computer ended the socket; true when the page takes it from here (the watched agent finished) instead of showing it lost. */
      onSocketClosed?: (reason: string | null) => boolean;
      /** An agent display: its display takes this view's shape while the view lasts. */
      reflow?: boolean;
      /** The viewer's own controls (pointer handle, zoom button); false in the floating window. */
      controls?: boolean;
      /** How long the view keeps one size before the display is laid out for it (the floating window, while a finger resizes it). */
      fitSettleMs?: number;
      /** A shorter view is laid out for too (a desktop's screen in its slot: no keyboard takes the height). */
      fitShrink?: boolean;
    },
  ) {
    this.align = options.align;
  }

  private align: "top" | "center" | "across";

  attach(web: WebViewRef): void {
    this.web = web;
  }

  /** Everything the viewer says. */
  onViewer(raw: string): void {
    const message = parseScreenViewerMessage(raw);
    if (!message) return;
    if (this.idle && !["ready", "signal", "parked", "size", "disconnected"].includes(message.type)) return;
    switch (message.type) {
      case "parked":
        if (message.attempt !== this.attempt || !this.idle || !this.standby) return;
        this.presented = message.presented;
        if (!this.parking) return;
        clearTimeout(this.parkTimeout);
        this.parking = false;
        this.connection?.control({ type: "park", through: message.through, presented: message.presented });
        return;
      case "ready":
        this.viewerReady = true;
        this.stopViewerWatch?.();
        this.stopViewerWatch = null;
        this.post([{ type: "align", align: this.align }, { type: "computer", mac: this.mac }, { type: "others", on: this.others }, { type: "controls", on: this.hasControls }], true);
        this.flush();
        return;
      case "signal":
        this.connection?.signal(message.signal);
        return;
      case "timing": {
        if (message.attempt !== this.attempt || !Number.isFinite(message.ms) || message.ms < 0) return;
        const elapsed = Math.max(1, Date.now() - this.openedAt);
        const ms = Math.round(message.ms);
        // Only these durations go back over this view's authenticated socket.
        switch (message.stage) {
          case "ready": this.connection?.control({ type: "seen", ready_ms: elapsed }); break;
          case "tap": this.connection?.control({ type: "seen", tap_ms: elapsed, tap_wait_ms: ms }); break;
          case "change": this.connection?.control({ type: "seen", tap_change_ms: ms }); break;
          case "redraw": this.connection?.control({ type: "seen", tap_redraw_ms: ms }); break;
        }
        return;
      }
      case "connected":
        if (this.parking || (message.attempt !== undefined && message.attempt !== this.attempt)) return;
        this.stopDeadline?.();
        this.stopDeadline = null;
        this.pictured = true;
        this.stopOverdue();
        this.still.set(false);
        if (!this.firstMs) {
          this.firstMs = Math.max(1, Math.round(Date.now() - this.openedAt));
          // A short view may end before even the first periodic stats report.
          this.connection?.control({
            type: "seen", before_ms: this.options.beforeMs, open_ms: this.socketMs, first_ms: this.firstMs,
            decode_ms: Number.isFinite(message.decodeMs) ? message.decodeMs : undefined,
            receive_ms: Number.isFinite(message.receiveMs) ? message.receiveMs : undefined,
          });
        }
        this.phase.set("live");
        return;
      case "stats":
        this.viewerStats.set({ fps: message.fps, kbps: message.kbps, inputMs: message.inputMs });
        this.tellSeen(message);
        return;
      case "still":
        // What the viewer really kept: without a picture to show, the wait shows at once.
        this.pictured = message.on;
        if (untracked(this.phase) !== "live") this.still.set(message.on);
        return;
      case "field":
        this.onField?.(message.on);
        return;
      case "haptic":
        // A hold took (a right click, or a drag about to start): the finger feels it before the picture shows it.
        haptic.impact();
        return;
      case "picture":
        if (untracked(this.phase) === "live") keepPicture(this.server.id, message.image);
        return;
      case "keys":
        this.keysMoved(message.on);
        return;
      case "paste":
        void this.giveClipboard(message.why);
        return;
      case "pasteFailed":
        void showAlert({ title: "Couldn't paste this picture", description: "It may be too large.", actions: [{ id: "ok", label: "OK" }] });
        return;
      case "clipboard":
        // What the person copied on the computer. A picture stays there where this device's clipboard takes text only.
        if (message.text) writeClipboard(message.text).catch(() => undefined);
        else if (message.image) Clipboard.writeImage(message.image).catch(() => undefined);
        return;
      case "size":
        this.viewSize.set({ width: message.width, height: message.height, dpr: message.dpr });
        this.fitIfNeeded();
        return;
      default:
        return;
    }
  }

  /** The person's own tap landed in a field of the page that takes text, or left it (the view that shows it listens). */
  onField: ((on: boolean) => void) | null = null;

  /** When this connect began, how long until its socket opened and the first picture showed (0 until then), and when the computer was last told. */
  private openedAt = 0;
  private socketMs = 0;
  private firstMs = 0;
  private seenAt = 0;

  /**
   * Tells the computer, every few seconds, what the phone saw of the picture: the time from the tap to the first
   * picture, the decoder's freezes and the pair the phone sends over. It logs them in its one line for the view
   * (numbers and kinds of path only).
   */
  private tellSeen(stats: { fps: number; freezes?: number; freezeMs?: number; dropped?: number; pair?: string }): void {
    const now = Date.now();
    if (!this.connection || now - this.seenAt < SEEN_EVERY_MS) return;
    this.seenAt = now;
    this.connection.control({
      type: "seen",
      open_ms: this.socketMs,
      first_ms: this.firstMs,
      fps: Math.round(stats.fps * 10) / 10,
      freezes: stats.freezes ?? 0,
      freeze_ms: stats.freezeMs ?? 0,
      dropped: stats.dropped ?? 0,
      pair: typeof stats.pair === "string" ? stats.pair.slice(0, 64) : "",
    });
  }

  /** The view's wait shows: connecting with no picture, or with the last one for longer than STILL_QUIET_MS. */
  waits(): boolean {
    return this.phase() === "connecting" && (!this.still() || this.overdue());
  }

  private stopOverdue(): void {
    if (this.overdueTimer) clearTimeout(this.overdueTimer);
    this.overdueTimer = null;
    this.overdue.set(false);
  }

  /**
   * The app went away (another app in front, a hidden window or tab): nothing streams, and the view keeps its last
   * picture for when it comes back (`connect`). An agent display is told first, so it keeps its layout for this view
   * a while instead of putting the page back at once: what the agent works on does not change for a glance away.
   */
  pause(): void {
    const phase = untracked(this.phase);
    if (phase === "paused" || phase === "lost") return;
    if (this.options.reflow) this.connection?.control({ type: "away" });
    this.disconnect("away", null, true);
    this.still.set(this.pictured);
    this.phase.set("paused");
  }

  /** The person closed the view and may open it again in a moment: an agent display keeps its layout for it, as for one that went away. */
  leave(): void {
    if (this.options.reflow) this.connection?.control({ type: "away" });
    this.disconnect("left");
  }

  /** Time before this connection, and to the app starting to uncover its video. */
  revealed(pressedAt: number): void {
    this.connection?.control({
      type: "seen",
      before_ms: Math.max(1, this.openedAt - pressedAt),
      reveal_ms: Math.max(1, Date.now() - this.openedAt),
    });
  }

  connect(prepare = false): void {
    // A picture showing (live, or kept still while away) stays until the new connection's first frame.
    const held = this.pictured;
    this.disconnect("again", null, true);
    this.idle = prepare;
    this.standby = prepare;
    const attempt = ++this.attempt;
    this.openedAt = Date.now();
    this.socketMs = 0;
    this.firstMs = 0;
    this.seenAt = 0;
    this.phase.set("connecting");
    this.still.set(held);
    this.stopOverdue();
    if (held) {
      this.overdueTimer = setTimeout(() => {
        this.overdueTimer = null;
        if (attempt === this.attempt) this.overdue.set(true);
      }, STILL_QUIET_MS);
    }
    this.reason.set(null);
    this.fitted = null;
    this.inputProblem.set("");
    this.shapeProblem.set("");
    this.rtt.set(null);
    this.stats.set(null);
    this.viewerStats.set(null);
    if (!prepare) this.stopDeadline = startLiveDeadline(() => {
      if (attempt === this.attempt) this.lose(LIVE_DEADLINE_REASON);
    });
    // The page that draws the picture not coming up is said soon, for what it is.
    if (!this.viewerReady) {
      this.stopViewerWatch = watchViewer({
        available: () => WebView.available(),
        fail: (reason) => {
          if (attempt === this.attempt && !this.viewerReady) this.lose(reason);
        },
      });
    }
    const shaped = this.options.shape?.() ?? null;
    this.shaped = shaped;
    const connection = new ScreenConnection(
      this.server,
      {
        open: () => {
          if (attempt !== this.attempt) return;
          this.socketMs ||= Math.max(1, Date.now() - this.openedAt);
          this.post([{ type: "open", attempt, ...(prepare ? { standby: true } : {}) }]);
          if (prepare) {
            if (!this.idle) this.beginView();
          } else this.fitIfNeeded();
        },
        signal: (signal) => attempt === this.attempt && this.post([{ type: "signal", signal }]),
        parked: (written) => {
          if (prepare && attempt === this.attempt && this.idle) this.written = written;
        },
        ready: (clipboard) => {
          if (prepare && clipboard && attempt === this.attempt && !this.idle) this.post([{ type: "enableClipboard" }]);
        },
        rtt: (ms) => attempt === this.attempt && this.rtt.set(ms),
        locked: (locked) => attempt === this.attempt && this.locked.set(locked),
        reflow: (state) => attempt === this.attempt && !this.idle && this.laidOut(state),
        agent: (point) => attempt === this.attempt && untracked(this.reflow).on && this.post([{ type: "agent", ...point }]),
        field: (on) => attempt === this.attempt && this.post([{ type: "field", on }]),
        inputProblem: (problem) => attempt === this.attempt && this.inputProblem.set(problem),
        shapeProblem: (problem) => attempt === this.attempt && this.shapeProblem.set(problem),
        streamStats: (stats) => attempt === this.attempt && this.stats.set(stats),
        closed: (reason, outdated) => {
          if (attempt !== this.attempt) return;
          if (!outdated && this.options.onSocketClosed?.(reason)) this.disconnect("socket", reason);
          else this.lose(reason);
        },
      },
      this.options.watch,
      this.options.worker,
      prepare && this.options.route ? { ...this.options.route, path: "/display/standby" } : this.options.route,
      drawsPointer(),
      shaped,
    );
    this.connection = connection;
    // Signing or opening the socket failed: say why now, not after the deadline.
    connection.connect().catch((error: unknown) => {
      if (attempt === this.attempt) this.lose(error instanceof Error && error.message ? error.message : String(error));
    });
  }

  /**
   * The phone turned: a Mac's own screen, laid out in the view's shape, is laid out again in the new one, in this
   * same view (the computer puts the old desktop back and makes the new one; the picture goes on in the new size).
   * It waits for the window to keep its shape a moment, so a phone turned back and forth lays out what it ends in.
   * Another computer shows its screen as it is, so a turn tells it nothing.
   */
  reshape(): void {
    if (this.reshapeTimer) clearTimeout(this.reshapeTimer);
    this.reshapeTimer = setTimeout(() => {
      this.reshapeTimer = null;
      const now = this.options.shape?.() ?? null;
      if (!this.mac || !this.connection || !now || !shapeTurned(this.shaped, now)) return;
      this.shaped = now;
      this.connection.control(shapeMessage(now));
    }, RESHAPE_SETTLE_MS);
  }

  /** The web view could not show the viewer page (not granted, no web views, a load error). */
  viewerFailed(error: { code?: unknown; message?: unknown }): void {
    if (this.viewerReady || !this.connection) return;
    this.lose(viewerErrorReason(error));
  }

  /** A socket is open or opening. */
  get connected(): boolean {
    return this.connection !== null;
  }

  /** Ends the view and says why (`null`: no reason given, or the person chose to). */
  lose(reason: string | null): void {
    if (this.idle) {
      this.disconnect("unused");
      this.phase.set("paused");
      return;
    }
    if (this.standby && !this.firstMs) return this.connect();
    this.disconnect("lost", reason);
    this.reason.set(reason);
    this.phase.set("lost");
  }

  /** This attempt's picture showed. */
  get wentLive(): boolean {
    return this.firstMs > 0;
  }

  /**
   * A view that ends before its picture shows tells the computer how (`client_diagnostic` `screen_unopened`): the
   * computer sees only its socket drop, and what the phone saw stays on the phone (11-30: a Dev app's view of an
   * agent display dropped at once, twice, with nothing to say why).
   */
  private reportUnopened(connection: ScreenConnection, cause: string, reason: string | null): void {
    if (this.firstMs || !this.openedAt) return;
    const report = screenUnopenedReport({
      cause,
      reason,
      ms: Date.now() - this.openedAt,
      opened: connection.wasOpen,
      ending: connection.ending,
      viewerReady: this.viewerReady,
      lifecycle: lifecycle(),
      route: this.options.route?.path ?? (this.options.watch ? "watch" : "screen"),
    });
    try {
      currentTransport()?.send(report);
    } catch {
      // A report that cannot go is not worth a failure of its own.
    }
  }

  /**
   * Ends the view; `cause` says who ended it, for the report of a view that ends before its picture shows. `hold`
   * keeps the viewer's last picture (pause, connect); otherwise the picture goes.
   */
  disconnect(cause = "closed", reason: string | null = null, hold = false): void {
    this.generation++;
    this.standby = this.parking = false;
    this.written = this.presented = 0;
    clearTimeout(this.parkTimeout);
    if (this.connection && !this.idle) this.reportUnopened(this.connection, cause, reason);
    this.attempt++;
    this.stopOverdue();
    if (!hold) {
      this.pictured = false;
      this.still.set(false);
    }
    if (this.reshapeTimer) clearTimeout(this.reshapeTimer);
    this.reshapeTimer = null;
    if (this.fitTimer) clearTimeout(this.fitTimer);
    this.fitTimer = null;
    this.stopDeadline?.();
    this.stopDeadline = null;
    this.stopViewerWatch?.();
    this.stopViewerWatch = null;
    const connection = this.connection;
    this.connection = null;
    connection?.close();
    // The layout rides on the socket: closing it puts the agent's window back.
    if (hold) this.reflow.set(NO_REFLOW); // the picture held still stays as it was
    else this.laidOut(NO_REFLOW);
    this.fitted = null;
    this.rtt.set(null);
    if (connection || !hold) this.post([{ type: "close", hold }]);
  }

  private others = false;

  /** The person has other computers to go to: the view keeps their keys out of the remote and tells what it shows. */
  setOthers(on: boolean): void {
    if (on === this.others) return;
    this.others = on;
    this.post([{ type: "others", on }]);
  }

  private mac = false;

  /** The computer is a Mac (an older one's video carries the cursor without saying so). */
  /**
   * The viewer's own controls: the pointer's handle, zoom and paste. A page that fills the view is a page: it is read
   * and pressed as it is (pinch still zooms), with nothing over it.
   */
  private get hasControls(): boolean {
    return this.options.controls !== false && !untracked(this.reflow).on;
  }

  private laidOut(state: StageReflow): void {
    const had = this.hasControls;
    this.reflow.set(state);
    if (this.hasControls !== had) this.post([{ type: "controls", on: this.hasControls }]);
  }

  setMac(on: boolean): void {
    if (on === this.mac) return;
    this.mac = on;
    this.post([{ type: "computer", mac: on }]);
  }

  /**
   * On the stage, the agent's display takes this view's shape: once the socket is open, and again when the view turns
   * or grows (never for the keyboard). The computer puts the window back when the view closes.
   */
  private fitIfNeeded(): void {
    const settle = this.options.fitSettleMs ?? 0;
    if (settle <= 0) return this.fitNow();
    if (this.fitTimer) clearTimeout(this.fitTimer);
    this.fitTimer = setTimeout(() => {
      this.fitTimer = null;
      this.fitNow();
    }, settle);
  }

  private fitTimer: ReturnType<typeof setTimeout> | null = null;

  private fitNow(): void {
    const size = untracked(this.viewSize);
    if (this.idle || this.parking || !this.options.reflow || !this.connection || !size || !shouldFit(this.fitted, size, this.options.fitShrink)) return;
    // The viewer can say its size before the socket opens (on Android it usually does): then it is asked again on open.
    if (this.connection.control(fitMessage(size))) this.fitted = size;
  }

  /** A short picture sits at the top, or in the middle (sideways, where it owns the display). */
  setAlign(align: "top" | "center" | "across"): void {
    if (align === this.align) return;
    this.align = align;
    this.post([{ type: "align", align }]);
  }

  /**
   * Full size, with the keyboard locked where the browser allows it (⌘W and Ctrl+T reach the remote),
   * as the Expo web app's menu did. The page host does it (`web.fullscreen`): the picture's frame
   * cannot, and the click's user activation is the page's. `label` picks this picture's view.
   */
  fullSize(label: string): Promise<boolean> {
    return host.call<{ keyboardLocked?: boolean } | null>("web.fullscreen", { testID: "remote-view", label })
      .then(() => true, () => false);
  }

  /** The picture has the keyboard. It still does while the whole app is behind another: its next view takes it again. */
  hasKeys = false;
  private keysTimer: ReturnType<typeof setTimeout> | null = null;

  private keysMoved(on: boolean): void {
    if (this.keysTimer) clearTimeout(this.keysTimer);
    this.keysTimer = null;
    if (on) this.hasKeys = true;
    else {
      // A window going behind another takes the focus a moment before the app hears of it.
      this.keysTimer = setTimeout(() => {
        this.keysTimer = null;
        if (untracked(lifecycle) === "active") this.hasKeys = false;
      }, KEYS_SETTLE_MS);
    }
  }

  /** Reads this device's clipboard for the viewer, which asked; what it read. */
  private async giveClipboard(why: PasteWhy): Promise<string> {
    const generation = this.generation;
    if (this.idle) return "";
    const content = await localClipboard(why).catch(() => ({}) as { text?: string; image?: string });
    if (generation !== this.generation || this.idle) return "";
    // A locked Mac takes no paste (its password field): there it is typed.
    if (why === "button" && content.text && untracked(this.locked)) this.text(content.text, []);
    else this.post([{ type: "clipboard", why, ...content }]);
    return content.text ?? "";
  }

  /** Pastes what this device copied, as the computer's own paste does; the text, for the echo. */
  paste(): Promise<string> {
    return this.giveClipboard("button");
  }

  /** The app's own keyboard field has the keys (the phone's keyboard is up), or gave them back to the picture. */
  setTyping(on: boolean): void {
    this.post([{ type: "typing", on }]);
  }

  /** The person is back at the picture (its menu closed, Reconnect pressed): it takes the keyboard again. */
  takeKeys(): void {
    this.post([{ type: "keys" }]);
  }

  key(key: ScreenKey, mods: ScreenModifier[]): void {
    this.post([{ type: "key", key, mods }]);
  }

  text(text: string, mods: ScreenModifier[]): void {
    this.post([{ type: "text", text, mods }]);
  }

  private post(messages: ScreenHostMessage[], front = false): void {
    if (front) this.outbox.unshift(...messages);
    else this.outbox.push(...messages);
    this.flush();
  }

  private flush(): void {
    if (!this.viewerReady || !this.web || !this.outbox.length) return;
    const batch = this.outbox;
    this.outbox = [];
    this.web.postMessage(JSON.stringify(batch));
  }
}

/**
 * The picture of a remote screen, which is also its input surface (touchControl: a tap clicks,
 * a drag scrolls, a hold right-clicks or drags, the pointer's handle points precisely, two fingers move the view), and while the
 * keyboard is up a slim bar of the keys a phone keyboard lacks.
 */
export function RemoteView(props: { session: RemoteSession; label: string; modifiers: RemoteModifier[]; typing: boolean; onTypingChange: (on: boolean) => void; class?: string }) {
  const mods = signal<ModifierState>(NO_MODIFIERS);
  const value = signal(KEYBOARD_SENTINEL);
  // What the person typed, shown above the key bar: each character for a second, then a dot (it may be a password).
  const echo = signal<EchoEntry[]>([]);
  const now = signal(Date.now());
  let echoTimer: ReturnType<typeof setTimeout> | null = null;
  const tickEcho = () => {
    if (echoTimer) clearTimeout(echoTimer);
    echoTimer = null;
    const at = Date.now();
    now.set(at);
    const next = echoNextChange(untracked(echo), at);
    if (next !== null) echoTimer = setTimeout(tickEcho, next - at + 10);
  };
  const echoed = (edit: { kind: "text"; text: string } | { kind: "backspace"; count: number }) => {
    echo.set(pushEcho(untracked(echo), edit, Date.now()));
    tickEcho();
  };
  cleanup(() => echoTimer && clearTimeout(echoTimer));
  // Typing ends: the echo goes with it.
  effect(() => {
    if (!props.typing) untracked(() => echo().length && echo.set([]));
  });
  holdsApp(() => !props.session.idle);
  let input: InputRef | null = null;
  const soft = needsSoftKeyboard();
  html ??= viewerHtml();
  effect(() => props.session.setMac(props.modifiers === MAC_MODIFIERS));
  if (soft) {
    let told = false;
    effect(() => {
      if (props.typing === told) return;
      told = props.typing;
      props.session.setTyping(told);
    });
    // The person's own tap in a field of an agent's page brings the keyboard up, as on a page of their own; one beside it puts it away.
    const session = untracked(() => props.session);
    session.onField = (on) => { if (on !== untracked(() => props.typing)) props.onTypingChange(on); };
    cleanup(() => { session.onField = null; });
  }

  // What the field holds as it last reported it; each change is diffed against that, not against the
  // sentinel: a key that lands before a reset reaches the field extends what it held (screen [67] kept every
  // key in the field; resetting on each key sent a fast key twice). The field goes back to the sentinel once
  // typing pauses, or at once when a backspace would have nothing left to delete.
  // An input method's composition (pinyin before its characters are chosen) is held by `field` and only
  // its commit is sent; the field is not put back while one is open.
  const field = new FieldTyping((edit) => {
    const active = activeModifiers(mods());
    for (let i = 0; i < edit.backspace; i++) props.session.key("BackSpace", active);
    if (edit.text) props.session.text(edit.text, active);
    if (!active.length) {
      if (edit.backspace) echoed({ kind: "backspace", count: edit.backspace });
      if (edit.text) echoed({ kind: "text", text: edit.text });
    }
    mods.set(spendModifiers(mods()));
  });
  let resetTimer: ReturnType<typeof setTimeout> | null = null;
  let commitTimer: ReturnType<typeof setTimeout> | null = null;
  const stopReset = () => {
    if (resetTimer) clearTimeout(resetTimer);
    resetTimer = null;
  };
  const resetField = () => {
    stopReset();
    if (field.composing) return;
    field.reset();
    value.set(KEYBOARD_SENTINEL);
  };
  cleanup(() => {
    stopReset();
    if (commitTimer) clearTimeout(commitTimer);
  });
  // The field holds next: the signal follows it (so putting the sentinel back is a change the field
  // sees), and it goes back to the sentinel once typing pauses.
  const settle = (next: string) => {
    value.set(next);
    stopReset();
    if (fieldNeedsReset(next)) queueMicrotask(resetField);
    else resetTimer = setTimeout(resetField, FIELD_RESET_MS);
  };
  const typed = (next: string) => {
    if (field.change(next)) settle(next);
    else stopReset();
  };
  const composed = (on: boolean) => {
    field.composition(on);
    if (on) {
      stopReset();
      return;
    }
    // The commit reaches onChange before the composition ends; a moment's wait also takes one that comes after.
    if (commitTimer) clearTimeout(commitTimer);
    commitTimer = setTimeout(commitNow, COMMIT_SETTLE_MS);
  };
  // A composition's commit waiting out its moment goes now, before a key that follows it (the key bar,
  // Return): the key would overtake it ("ls" then Tab arrived as Tab then "ls").
  const commitNow = () => {
    if (commitTimer) clearTimeout(commitTimer);
    commitTimer = null;
    const next = field.flush();
    if (next !== null) settle(next);
  };
  const press = (key: ScreenKey) => {
    commitNow();
    const active = activeModifiers(mods());
    props.session.key(key, active);
    if (key === "BackSpace" && !active.length) echoed({ kind: "backspace", count: 1 });
    if (key === "Return") echo.set([]);
    mods.set(spendModifiers(mods()));
  };
  // The phone's clipboard, pasted into the remote field (a password manager's copy, a code from a message).
  const paste = async () => {
    commitNow();
    const text = await props.session.paste();
    if (!text) return;
    echo.set(pushEcho(untracked(echo), { kind: "text", text: "\u2022".repeat(Math.min(Array.from(text).length, 24)) }, 0));
    tickEcho();
  };
  // Android's Back hides the keyboard without blurring the field: end typing when it goes down.
  let keyboardSeen = false;
  if (soft) {
    effect(() => {
      const step = typingKeyboardStep(keyboardSeen, props.typing, keyboardFrame().height > 0);
      keyboardSeen = step.seen;
      if (step.end) untracked(() => props.onTypingChange(false));
    });
  }

  // Android draws edge to edge: the keyboard covers the page, so the key bar is lifted above it (as the terminal's is).
  const lift = () => (soft && props.typing ? keyboardLift(keyboardFrame().height, belowSections()) : 0);

  return (
    <View class={props.class ?? "flex-1"} style={{ paddingBottom: lift() }}>
      <WebView
        ref={(node: WebViewRef) => props.session.attach(node)}
        testID="remote-view"
        accessibilityLabel={props.label}
        class="flex-1 bg-black"
        html={html}
        baseUrl={viewerBaseUrl}
        scrollable={screenWebViewScrolls(platform.os)}
        onMessage={(e) => props.session.onViewer(e.data)}
        onError={(e) => props.session.viewerFailed(e)}
      />
      {/* A browser's own keyboard types into the picture: no field, no key bar. */}
      <If when={soft}><Input
          ref={(node: InputRef) => {
            input = node;
          }}
          testID="remote-keyboard"
          accessibilityLabel="Type on the remote screen"
          class="absolute h-px w-px opacity-0"
          value={value()}
          // The caret stays at the end: what is typed comes after the sentinel, and a backspace always has it to delete.
          selectedRange={{ start: value().length }}
          autoCapitalize="none"
          autoCorrect={false}
          autoComplete="off"
          caret={false}
          keyboardType="default"
          onChange={({ value: next }) => typed(next)}
          onCompositionChange={({ composing }) => composed(composing)}
          onSubmit={() => press("Return")}
          onBlur={() => props.onTypingChange(false)}
        /></If>
      <If when={soft && props.typing && echo().length > 0}><View testID="remote-echo" class="h-7 flex-row items-center justify-end bg-black px-3">
          <Text class="text-sub text-white/80 line-clamp-1" style={{ fontVariant: ["tabular-nums"] }}>{echoLine(echo(), now())}</Text>
        </View></If>
      <If when={soft && props.typing}><Scroll horizontal testID="remote-key-bar" class="grow-0 bg-black" contentClass="flex-row items-center gap-1.5 px-2 py-1.5" keyboardShouldPersistTaps="always">
          <Button testID="key-paste" accessibilityLabel="Paste from this phone" onPress={() => void paste()} class="h-11 min-w-[44px] items-center justify-center rounded-xl bg-white px-3 active:opacity-70">
            <Text class="text-sub font-semibold text-black">Paste</Text>
          </Button>
          {EDIT_KEYS.map((key) => (
            <Button testID={`key-${key.key}`} accessibilityLabel={key.name} onPress={() => press(key.key)} class="h-11 min-w-[44px] items-center justify-center rounded-xl bg-white/15 px-2.5 active:bg-white/30">
              <Text class="text-sub text-white">{key.label}</Text>
            </Button>
          ))}
          <View class="mx-1 h-5 w-px bg-white/25" />
          {props.modifiers.map((modifier) => {
            const state = () => (mods().locked.includes(modifier.key) ? "locked" : mods().armed.includes(modifier.key) ? "armed" : "off");
            return (
              <Button
                testID={`mod-${modifier.key}`}
                accessibilityLabel={modifier.name}
                selected={state() !== "off"}
                onPress={() => mods.set(tapModifier(mods(), modifier.key))}
                class={`h-11 min-w-[44px] items-center justify-center rounded-xl px-2.5 ${state() === "locked" ? "border-2 border-white bg-white/35" : state() === "armed" ? "bg-white/35" : "bg-white/15"}`}
              >
                <Text class="text-sub font-semibold text-white">{modifier.label}</Text>
              </Button>
            );
          })}
          <View class="mx-1 h-5 w-px bg-white/25" />
          {KEYS.map((key) => (
            <Button testID={`key-${key.key}`} accessibilityLabel={key.name} onPress={() => press(key.key)} class="h-11 min-w-[44px] items-center justify-center rounded-xl bg-white/15 px-2.5 active:bg-white/30">
              <Text class="text-sub text-white">{key.label}</Text>
            </Button>
          ))}
        </Scroll></If>
      {(() => {
        // Bring the keyboard up or down when the page asks.
        if (!soft) return null;
        if (props.typing) queueMicrotask(() => input?.focus());
        else queueMicrotask(() => {
          input?.blur();
          // A tap on the picture took the focus from the field first: Android's keyboard stays up then.
          if (untracked(keyboardFrame).height > 0) Keyboard.dismiss();
        });
        return null;
      })()}
    </View>
  );
}
