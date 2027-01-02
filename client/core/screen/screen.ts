import { serverURLNow } from "../link/pinnedTransport";
import { buildHTTPURL } from "../pairing";
import { daemonURL, deviceAuthorization, signedFetch } from "../more/daemon";
import { platform, type SocketLike } from "../platform";
import type { StoredServer } from "../storedServerContract";
import { authSubprotocol } from "../webSocketAuth";
import { screenFailureText } from "./screenFailure";
import { parseStreamStats, type ScreenStreamStats } from "./screenStream";
import { parseReflow, type StageReflow } from "./stage";
import { offerIsTheComputers, signAnswer } from "./screenIdentity";
import { parseKept, type KeptPictures, type ScreenStep } from "./still";
import { isSignal, parseAgentPoint, type AgentPoint, type ScreenSignal } from "./screenViewerProtocol";

/**
 * Screen: the computer's own screen (Mac, Windows) or an agent's display (Linux),
 * over the computer's HTTP doors `/screen` and `/display` and two viewer sockets
 * that carry JSON: WebRTC signalling for the pushed video beside control.
 */

export interface ScreenPower {
  source?: "ac" | "battery";
  percent?: number;
  charging?: boolean;
  lid_closed?: boolean;
  keeping_awake: boolean;
  display_kept_for_agents?: boolean;
}

export interface ScreenPermission {
  id: string;
  name: string;
  granted: boolean;
  guidance?: string;
  /** The daemon can open this permission's settings page on the computer. */
  can_open?: boolean;
  /** Granted, but takes effect only after Mewla restarts on the computer. */
  restart_required?: boolean;
  /** Where the grant stands (a Mac's: granted, off, missing, restart); absent elsewhere and from older computers. */
  state?: string;
}

/** One computer's Screen state, as the asking device sees it. */
export interface ScreenStatus {
  supported: boolean;
  platform: string;
  /** When the daemon process answering started (a restart changes it); absent from an older daemon. */
  started?: string;
  reason?: string;
  /** "webrtc": the computer pushes its screen as video. A computer from before the video sends none. */
  video?: string;
  /** The computer's own name. */
  name?: string;
  /** Turned off at the computer with `mewla screen disable`. */
  disabled: boolean;
  /** This device was allowed at the computer. */
  approved: boolean;
  permissions?: ScreenPermission[];
  ready: boolean;
  keep_awake: boolean;
  power?: ScreenPower;
  /** A service manager restarts Mewla, so the app may ask it to restart. */
  can_restart?: boolean;
  /** An agent using the screen now. Viewing it takes over and stops the agent. */
  agent?: ScreenAgent;
  /** Every agent using the screen, longest first. */
  agents?: ScreenAgent[];
  /** The computer is locked: a viewer sees its login window. */
  locked?: boolean;
  /** The asking device is on this computer itself: a live view would only mirror the viewer. */
  local?: boolean;
  /** Agents here each use a display of their own (Linux), listed in Screen one by one. */
  agent_displays?: boolean;
}

export interface ScreenAgent {
  worker: string;
  name?: string;
  since: string;
}

export type ScreenAction =
  | { action: "enable" }
  | { action: "open_settings"; permission: string }
  | { action: "restart" }
  | { action: "stop_agent"; worker?: string }
  | { keep_awake: boolean };

/** HTTP failure with the status kept apart from any body text. */
export class ScreenRequestError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
    this.name = "ScreenRequestError";
  }
}

async function readAnswer(response: Response): Promise<{ result: Record<string, unknown> | undefined; body: string; json: boolean }> {
  const body = await response.text();
  let result: Record<string, unknown> | undefined;
  try {
    result = body ? (JSON.parse(body) as Record<string, unknown>) : undefined;
  } catch {
    result = undefined;
  }
  return { result, body, json: (response.headers.get("content-type") || "").includes("application/json") };
}

/** A computer whose Mewla serves Screen as RFB, or not at all: this app plays only pushed video. */
export const SCREEN_TOO_OLD = "Update Mewla on this computer to see its screen";

/**
 * Whether each computer (by id) sends its screen as pushed video, from its last Screen status
 * or display list (`video: "webrtc"`). A viewer for one that does not is never opened: an
 * older computer would take control, wake its display and say so, for a picture this app
 * cannot play.
 */
const sendsVideo = new Map<string, boolean>();

/**
 * Says this app plays pushed video, on Screen requests and viewer sockets. A computer
 * tells an app without it (a release from before the video) to update.
 */
const PLAYS_VIDEO = { video: "webrtc" } as const;

/** Reads Screen status, or runs one action and returns the new status. */
export async function screenRequest(server: StoredServer, action?: ScreenAction): Promise<ScreenStatus> {
  const response = await signedFetch(server, action ? "POST" : "GET", "/screen", "mewla-screen", { body: action, query: PLAYS_VIDEO, timeoutMs: action && "action" in action && action.action === "enable" ? 300_000 : undefined });
  const { result, body, json } = await readAnswer(response);
  // An older daemon answers 404, or its web UI answers with HTML.
  if (response.status === 404 || (response.ok && !json)) throw new ScreenRequestError(SCREEN_TOO_OLD, response.status);
  if (!response.ok || !result) throw new ScreenRequestError((typeof result?.error === "string" && result.error) || screenFailureText(response.status, body), response.status);
  sendsVideo.set(server.id, result.video === "webrtc");
  return result as unknown as ScreenStatus;
}

/** One agent's private display on a Linux computer: desktop apps it opened, off the person's screen. */
export interface AgentDisplay {
  /** The Worker it belongs to. */
  id: string;
  /** The Worker's name, from the computer (newer daemons). */
  name?: string;
  width: number;
  height: number;
  /** The person stopped this agent; it stays stopped until they resume it. */
  stopped?: boolean;
  apps: number;
  /** The agent's browser windows on it (newer daemons). */
  browser?: number;
  /** Seconds since the agent last used it; 0 while it acts. */
  idle_s?: number;
  /**
   * A page its agent left for the person (a sign-in, a code, a payment) and then ended: no agent works on it, `name` is
   * the page's, and it lasts until the person closes it (`closeLeftPage`) or leaves it an hour.
   */
  handoff?: boolean;
  /** The agent left its window for the person: it stays after the agent ends. */
  left?: boolean;
  /** The host of the window's page, when the browser said it. */
  page?: string;
  /** The person brought the window onto the computer's own screen (`frontDisplay`), until they put it back (`backDisplay`). */
  front?: boolean;
  /** What the agent does on it now, or did last (still.ts). */
  step?: ScreenStep;
  /** The Work its agent does. */
  work?: string;
  /** Its page has nothing on it (about:blank, once the agent closed its last page): the last picture says more. Absent: an older computer, which does not know. */
  blank?: boolean;
}

export interface DisplayList {
  /** Supports the separate, picture-free reservation socket. */
  standby?: boolean;
  displays: AgentDisplay[];
  /** Whether this computer can run displays at all. */
  available: boolean;
  /** What is missing when agents cannot have a screen or a browser on it here. */
  reason?: string;
  /** An agent's window can be brought onto this computer's own screen, in front (a Mac's agent windows). */
  canFront?: boolean;
  /** The computer gives small pictures of its agents' screens (still.ts); an older one does not. */
  pictures?: boolean;
  /** Whose screens have a kept picture. */
  kept?: KeptPictures[];
}

async function displayRequest(server: StoredServer, body?: object): Promise<Record<string, unknown>> {
  const response = await signedFetch(server, body ? "POST" : "GET", "/display", "mewla-display", { body });
  const { result, json } = await readAnswer(response);
  if (response.status === 404 || response.status === 503 || (response.ok && !json)) throw new ScreenRequestError("This server does not run agent displays.", response.status);
  if (!response.ok || !result) throw new ScreenRequestError(typeof result?.error === "string" ? result.error : "Display request failed", response.status);
  return result;
}

export async function listDisplays(server: StoredServer): Promise<DisplayList> {
  const result = await displayRequest(server);
  sendsVideo.set(server.id, result.video === "webrtc");
  return {
    displays: Array.isArray(result.displays) ? (result.displays as AgentDisplay[]) : [],
    available: result.available !== false,
    reason: typeof result.reason === "string" ? result.reason : "",
    canFront: result.front === true,
    pictures: result.pictures === true,
    standby: result.standby === true && result.video === "webrtc",
    kept: parseKept(result.kept),
  };
}

/** Tells the computer this phone's full view ("390x760@3"): the last picture of a page nobody watches is taken for it. */
export async function tellPhoneView(server: StoredServer, fit: string): Promise<void> {
  await displayRequest(server, { action: "view", fit });
}

/** Brings the agent's window onto the computer's own screen, in front, for a person at that computer. */
export async function frontDisplay(server: StoredServer, worker: string): Promise<void> {
  await displayRequest(server, { action: "front", worker });
}

/** Puts a window the person brought onto the computer's screen back on the agent's display. */
export async function backDisplay(server: StoredServer, worker: string): Promise<void> {
  await displayRequest(server, { action: "back", worker });
}

/** Stop: the agent may not use its display until the person resumes it. */
export async function haltDisplay(server: StoredServer, worker: string): Promise<void> {
  await displayRequest(server, { action: "halt", worker });
}

/** Closes a page left for the person (`AgentDisplay.handoff`): they are done with it. */
export async function closeLeftPage(server: StoredServer, worker: string): Promise<void> {
  await displayRequest(server, { action: "close", worker });
}

/** Lifts a Stop: the agent may use its display again. */
export async function resumeDisplay(server: StoredServer, worker: string): Promise<void> {
  await displayRequest(server, { action: "resume", worker });
}

/** A viewer socket other than the computer's own screen. */
export interface ScreenRoute {
  path: string;
  purpose: "mewla-display-view";
  params: Record<string, string>;
}

/** The ws(s) address of a viewer socket, on the address the app's own socket uses. */
export function viewerURL(server: StoredServer, path: string, params: Record<string, string>): string {
  const http = buildHTTPURL(serverURLNow(server), path) ?? daemonURL(server, path);
  const url = new URL(http);
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
  for (const [key, value] of Object.entries(params)) url.searchParams.set(key, value);
  return url.toString();
}

export interface ScreenConnectionHandlers {
  /** The socket is open; the computer's offer follows. */
  open(): void;
  /** The computer is streaming: its picture comes once the viewer has answered. */
  ready(clipboard?: boolean): void;
  parked?(written: number): void;
  rtt(ms: number): void;
  /** The computer is locked, or not: sent when the viewer opens and on a change. */
  locked?(locked: boolean): void;
  /** The daemon's measurements of the stream, about once a second. */
  streamStats?(stats: ScreenStreamStats): void;
  /** An agent display's browser window was laid out for this view, or put back (the display viewer's `fit`). */
  reflow?(state: StageReflow): void;
  /** The agent's pointer moved over or pressed the page. */
  agent?(point: AgentPoint): void;
  /** A press on the agent's page, whoever made it, landed in a field that takes text, or left it. */
  field?(on: boolean): void;
  /** Why the person's input cannot reach what an agent display shows; "" once it can again. */
  inputProblem?(problem: string): void;
  /** The computer could not lay its own screen out in this phone's shape ("layout", "asleep"): it shows as it is. */
  shapeProblem?(problem: string): void;
  /** WebRTC signalling from the computer, for the viewer page. */
  signal?(signal: ScreenSignal): void;
  /**
   * The socket ended; `reason` is the daemon's explanation when it gave one. `outdated`:
   * the computer's Mewla is from before the video (it spoke RFB), so looking again cannot help.
   */
  closed(reason: string | null, outdated: boolean): void;
}

const OPEN = 1;
const CONNECTING = 0;

/**
 * One authenticated screen socket on the current computer. The device key signs
 * it as a WebSocket subprotocol. No automatic reconnect.
 */
export class ScreenConnection {
  private socket: SocketLike | null = null;
  private closed = false;
  private timer: ReturnType<typeof setInterval> | undefined;
  private reason: string | null = null;
  private outdated = false;
  private opened = false;
  private ended = "";

  /** How the socket ended, for a report: "error", "close:<code>", or "" (this side closed it first, or it has not ended). */
  get ending(): string {
    return this.ended;
  }

  /** The socket opened (the computer took it). */
  get wasOpen(): boolean {
    return this.opened;
  }

  /**
   * watch: see the agent using the screen without taking over; input goes nowhere.
   * route: another viewer socket, such as an agent's display.
   * drawsPointer: this viewer draws the pointer itself (a phone's touch control), so the computer's video leaves its cursor out.
   * shape: the phone's view in points; a computer that can lays its screen out in that shape while this view controls it.
   */
  constructor(
    private server: StoredServer,
    private handlers: ScreenConnectionHandlers,
    private watch = false,
    private worker?: string,
    private route?: ScreenRoute,
    private drawsPointer = false,
    private shape: { width: number; height: number } | null = null,
  ) {}

  async connect(): Promise<void> {
    if (sendsVideo.get(this.server.id) === false) {
      this.outdated = true;
      this.reason = SCREEN_TOO_OLD;
      this.finish();
      return;
    }
    const params: Record<string, string> = { ...(this.route?.params ?? {}), ...PLAYS_VIDEO };
    if (!this.route && this.watch) params.watch = "1";
    if (!this.route && this.watch && this.worker) params.worker = this.worker;
    if (this.drawsPointer) params.pointer = "local";
    if (!this.route && !this.watch && this.shape) params.shape = `${Math.round(this.shape.width)}x${Math.round(this.shape.height)}`;
    const url = viewerURL(this.server, this.route?.path ?? "/screen/viewer", params);
    let authorization: string;
    try {
      // A computer held to proofs proves itself at this address first (round 2 F4).
      authorization = await deviceAuthorization(this.server, this.route?.purpose ?? "mewla-screen-view", { url });
    } catch (error) {
      if (this.closed) return;
      this.reason = error instanceof Error ? error.message : null;
      this.finish();
      return;
    }
    if (this.closed) return;
    let socket: SocketLike;
    try {
      socket = platform().openSocket(url, [authSubprotocol(authorization)]);
    } catch (error) {
      this.reason = error instanceof Error ? error.message : null;
      this.finish();
      return;
    }
    this.socket = socket;
    socket.onopen = () => {
      if (this.closed) return;
      this.opened = true;
      this.handlers.open();
      const ping = () => this.enqueue(JSON.stringify({ type: "ping", t: Date.now() }));
      ping();
      this.timer = setInterval(ping, 2000);
    };
    socket.onmessage = (event) => {
      if (this.closed) return;
      if (typeof event.data !== "string") {
        // Only an older computer sends bytes: its RFB stream's version, first thing.
        this.outdated = true;
        this.reason = SCREEN_TOO_OLD;
        this.finish();
        return;
      }
      let message: { type?: string; t?: number; error?: string; locked?: unknown; problem?: unknown; on?: unknown };
      try {
        message = JSON.parse(event.data);
      } catch {
        return;
      }
      if (message.type === "pong" && typeof message.t === "number") this.handlers.rtt(Date.now() - message.t);
      else if (message.type === "ready") this.handlers.ready((message as { clipboard?: boolean }).clipboard);
      else if (message.type === "parked") {
        const written = (message as { written?: number }).written;
        if (written && Number.isSafeInteger(written) && written > 0) this.handlers.parked?.(written);
      }
      else if (message.type === "state" && typeof message.locked === "boolean") this.handlers.locked?.(message.locked);
      else if (message.type === "stats") {
        const stats = parseStreamStats(message as Record<string, unknown>);
        if (stats) this.handlers.streamStats?.(stats);
        // The lock rides on stats too, in case a state message was dropped.
        if (typeof message.locked === "boolean") this.handlers.locked?.(message.locked);
      } else if (message.type === "input") this.handlers.inputProblem?.(typeof message.problem === "string" ? message.problem : "");
      else if (message.type === "shape" && typeof message.problem === "string") this.handlers.shapeProblem?.(message.problem);
      else if (message.type === "reflow") {
        const state = parseReflow(message as Record<string, unknown>);
        if (state) this.handlers.reflow?.(state);
      } else if (message.type === "pointer") {
        const point = parseAgentPoint(message as Record<string, unknown>);
        if (point) this.handlers.agent?.(point);
      } else if (message.type === "field") {
        this.handlers.field?.((message as { on?: unknown }).on === true);
      } else if ((message.type === "rtc" || message.type === "ice") && isSignal(message)) this.fromComputer(message);
      else if (message.type === "error" && typeof message.error === "string") this.reason = message.error;
    };
    socket.onerror = () => {
      if (!this.closed) {
        this.ended ||= "error";
        this.finish();
      }
    };
    socket.onclose = (event) => {
      if (!this.closed) this.ended = this.ended ? `${this.ended},close:${event.code}` : `close:${event.code}`;
      if (!this.reason && event.reason) this.reason = event.reason;
      if (!this.closed) this.finish();
    };
  }

  // Signalling from the computer reaches the viewer in order, and an offer only
  // once its certificates are known to be the computer's.
  private signals: Promise<void> = Promise.resolve();
  private fromComputer(signal: ScreenSignal): void {
    this.signals = this.signals.then(async () => {
      if (this.closed) return;
      if (signal.type === "rtc" && !(await offerIsTheComputers(this.server, signal.sdp, signal.assertion))) {
        this.reason = "The computer's video could not be verified";
        this.finish();
        return;
      }
      if (!this.closed) this.handlers.signal?.(signal);
    });
  }

  /** Signalling from the viewer page: its answer goes signed by this device. */
  signal(signal: ScreenSignal): void {
    if (signal.type !== "rtc" || signal.sdp_type !== "answer") {
      this.enqueue(JSON.stringify(signal));
      return;
    }
    signAnswer(this.server, signal.sdp).then(
      (authorization) => this.enqueue(JSON.stringify({ ...signal, authorization })),
      (error: unknown) => {
        if (this.closed) return;
        this.reason = error instanceof Error && error.message ? error.message : "This device could not sign in to the video";
        this.finish();
      },
    );
  }

  /** A control message, such as {type:"fit",…}; false when the socket is not open yet (or any more) and it went nowhere. */
  control(message: Record<string, unknown>): boolean {
    return this.enqueue(JSON.stringify(message));
  }

  private outbox: string[] = [];
  private draining = false;

  /** NSH holds a few queued sends per socket; the rest wait here, in order. */
  private enqueue(data: string): boolean {
    if (this.closed || this.socket?.readyState !== OPEN) return false;
    this.outbox.push(data);
    this.drain();
    return true;
  }

  private drain(): void {
    if (this.draining) return;
    const socket = this.socket as unknown as { readyState: number; send(data: string): void } | null;
    while (socket && !this.closed && this.outbox.length) {
      try {
        socket.send(this.outbox[0]);
        this.outbox.shift();
      } catch (error) {
        if ((error as { code?: string })?.code !== "ERR_NSH_QUOTA_EXCEEDED") {
          this.outbox = [];
          return;
        }
        this.draining = true;
        setTimeout(() => {
          this.draining = false;
          this.drain();
        }, 1);
        return;
      }
    }
  }

  private finish(): void {
    const reason = this.reason;
    this.close();
    this.handlers.closed(reason, this.outdated);
  }

  close(): void {
    if (this.closed) return;
    this.closed = true;
    this.outbox = [];
    if (this.timer) clearInterval(this.timer);
    const socket = this.socket;
    this.socket = null;
    if (socket && (socket.readyState === OPEN || socket.readyState === CONNECTING)) socket.close();
  }
}

