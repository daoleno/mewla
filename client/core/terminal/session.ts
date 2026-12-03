import type { Frame, Transport } from "../transport";
import { TerminalHistoryFeed, type HistoryRender, type TerminalHistoryModel } from "./history";
import { clickBytes, paneForDrag, wheelBytes, wheelKind } from "./wheel";
import { ClaudeWheel, LinePlanner, WheelGate, type GateClock } from "./wheelGate";

/**
 * What the page knows of the Session: `program` is the agent running in it ("claude", "codex", …), which
 * says what one wheel press does there (Claude Code accelerates them: core/terminal/wheelGate.ts).
 */
export type TerminalSessionOptions = { program?: () => string | undefined; clock?: GateClock };

export interface TerminalHandlers {
  /** A new attachment: clear the view before its output arrives. */
  reset(): void;
  output(data: string): void;
  /**
   * The Session's size, told before each replay (session host). When another viewer (mewla attach on a
   * computer) holds the size, it is not this view's grid: the view draws the screen at this size, fitted
   * into its area, until its person acts here and the size is the view's again. Older computers never say.
   */
  sessionSize(cols: number, rows: number): void;
  /** The history above the screen changed: what the view does with the rows it holds. */
  history(render: HistoryRender): void;
  /** A line about the history ("Loading history…", a failure), "" for none. */
  historyNotice(text: string): void;
  /** The program ended; the view stays as it was and nothing reopens it. */
  exit(code: number | null): void;
  /** Opening failed, or the attachment broke; `message` is the computer's. */
  error(message: string): void;
}

/**
 * `terminal_opened` carries no request id: the daemon answers opens in order.
 * One open at a time per connection, so two terminals (two Session screens
 * on the stack) never take each other's attachment.
 */
const openQueues = new WeakMap<Transport, Promise<void>>();

/** The terminals on each connection, for the attachments nobody took (`watchOrphans`). */
const terminalsOn = new WeakMap<Transport, Set<TerminalSession>>();

/**
 * An attachment no terminal took is given back at once: the answer to an open given up on (its 15 s ran out) that came
 * late, for another Session or this one, or to an open whose terminal closed meanwhile. Unclosed, the computer kept it,
 * streaming its output here, until the socket closed. One listener per connection; it looks once every listener of the
 * frame ran, so the open it answered had its turn to take it.
 */
function watchOrphans(transport: Transport, terminal: TerminalSession): () => void {
  let terminals = terminalsOn.get(transport);
  if (!terminals) {
    const watched = new Set<TerminalSession>();
    terminals = watched;
    terminalsOn.set(transport, watched);
    transport.on("terminal_opened", (frame) => {
      const id = typeof frame.session_id === "string" ? frame.session_id : "";
      if (!id) return;
      queueMicrotask(() => {
        for (const held of watched) if (held.holds(id)) return;
        try {
          transport.send({ type: "terminal_close", session_id: id });
        } catch {
          // Not connected: the computer let the attachment go with the socket.
        }
      });
    });
  }
  terminals.add(terminal);
  return () => terminals.delete(terminal);
}

const OPEN_TIMEOUT_MS = 15_000;

/**
 * A Session the computer does not have yet ("not an available Mewla-owned Session": Brain's host while its computer
 * starts it, or the new one that replaces it) is asked again every `notYetMs`, for `notYetForMs` from the first open,
 * before the view is told it could not attach: the light capture of 11-21 said "Couldn't attach · MacBook Pro didn't
 * answer" 1.3 s after its computer came up, while Brain's new host was still starting.
 */
export const terminalTiming = { notYetMs: 1000, notYetForMs: 12_000 };
const NOT_YET = /not an available Mewla-owned Session/i;

/**
 * One terminal attached to a Session over the current connection:
 * opens once the transport is connected and the view knows its size, opens
 * again after every reconnect (the daemon closes attachments with the socket),
 * and closes on `close()`. Never throws into the caller.
 */
export class TerminalSession {
  private sessionId: string | null = null;
  private size: { cols: number; rows: number } | null = null;
  /** The view is out of sight (the chat in front of it, another page). */
  private hidden = false;
  /** The grid the view measured out of sight: the one it opens with if it never had another. */
  private hiddenGrid: { cols: number; rows: number } | null = null;
  private opening = false;
  /** The open under way was sent (not still waiting behind another view's open on this connection). */
  private asked = false;
  /** When the first open was asked (`terminalTiming`); null until then. */
  private firstOpen: number | null = null;
  private again: ReturnType<typeof setTimeout> | undefined;
  /** The Session's size the computer told last (`terminal_size`). */
  private told: { cols: number; rows: number } | null = null;
  private closed = false;
  private exited = false;
  private readonly stops: Array<() => void> = [];
  private readonly feed: TerminalHistoryFeed;
  /** A drag on the program's own screen: one write in flight, one a frame (core/terminal/wheelGate.ts). */
  private readonly wheel: WheelGate;
  private readonly lines = new LinePlanner();
  private readonly claude = new ClaudeWheel();

  constructor(
    private readonly transport: Transport,
    private readonly targetId: string,
    private readonly handlers: TerminalHandlers,
    private readonly options: TerminalSessionOptions = {},
  ) {
    this.wheel = new WheelGate((presses) => this.sendWheel(presses), this.lines, options.clock);
    this.feed = new TerminalHistoryFeed(transport, { rows: (render) => handlers.history(render), notice: (text) => handlers.historyNotice(text) });
    const mine = (frame: Frame) => this.sessionId !== null && frame.session_id === this.sessionId;
    this.stops.push(
      watchOrphans(transport, this),
      transport.on("connected", () => this.open()),
      // The connection moved onto another socket (Transport's make-before-break): the computer gave the old socket's
      // attachment up with it, so the terminal attaches again on the new one; an open under way is asked there again.
      transport.on("moved", () => {
        if (this.closed || this.exited) return;
        if (this.opening) {
          // Only an open already sent is asked again: one still waiting its turn sends on the new socket by itself,
          // and asking for it twice left an answer over for the next open on the connection, another view's.
          if (this.asked && this.size) this.send({ type: "terminal_open", target_id: this.targetId, ...this.size });
          return;
        }
        this.sessionId = null;
        this.wheel.reset();
        this.open();
      }),
      transport.on("disconnected", () => {
        this.sessionId = null;
        this.opening = false;
        this.wheel.reset();
        if (!this.exited && !this.closed) this.feed.attach(null);
      }),
      transport.on("terminal_output", (frame) => {
        if (!mine(frame) || typeof frame.data !== "string") return;
        handlers.output(frame.data);
        this.feed.output();
        // The program answered: the travel made meanwhile may go.
        this.wheel.answered();
      }),
      transport.on("terminal_size", (frame) => {
        const cols = Number(frame.cols), rows = Number(frame.rows);
        if (!mine(frame) || !(cols >= 2 && rows >= 2)) return;
        handlers.sessionSize(cols, rows);
        // The Session was resized: its history comes again at the new width.
        if (this.told && (this.told.cols !== cols || this.told.rows !== rows)) this.feed.output();
        this.told = { cols, rows };
      }),
      transport.on("terminal_exit", (frame) => {
        if (!mine(frame)) return;
        this.sessionId = null;
        this.exited = true;
        // The history stays as it was, like the screen.
        this.feed.close();
        handlers.exit(typeof frame.exit_code === "number" ? frame.exit_code : null);
      }),
      transport.on("terminal_error", (frame) => {
        if (!mine(frame)) return;
        // The daemon lost the attachment (it restarted the pane, or forgot us): attach again.
        if (/unknown terminal session|session not found/i.test(String(frame.message ?? ""))) {
          this.sessionId = null;
          this.open();
          return;
        }
        handlers.error(String(frame.message ?? "The terminal stopped."));
      }),
    );
  }

  /**
   * The view is in front of the person, or not. Out of sight it measures no screen (a hidden web view reports a
   * 2x2 grid), and that grid must not become the Session's size: Claude Code drew its folder-trust menu two columns
   * wide behind the chat, and the menu could no longer be read or answered (Windows 11, 11-16).
   */
  setShown(shown: boolean): void {
    this.hidden = !shown;
    if (!shown) return;
    const held = this.hiddenGrid;
    this.hiddenGrid = null;
    if (!this.size && held) this.resize(held.cols, held.rows);
  }

  /** The view's grid; the first one opens the attachment, later ones resize it. */
  resize(cols: number, rows: number): void {
    if (cols < 2 || rows < 2) return;
    if (this.hidden) {
      this.hiddenGrid = { cols, rows };
      return;
    }
    const changed = !this.size || this.size.cols !== cols || this.size.rows !== rows;
    this.size = { cols, rows };
    if (this.sessionId && changed) {
      this.send({ type: "terminal_resize", session_id: this.sessionId, cols, rows });
      // The pane reflows: its history comes again at the new width.
      this.feed.output();
    } else this.open();
  }

  /**
   * The terminal is in front of the person again (shown after the chat or another page): its grid becomes the
   * Session's size again, if another viewer (mewla attach on a computer) took it meanwhile. The computer does
   * nothing when the size is already this view's; the history is not asked for again.
   */
  claim(): void {
    if (this.sessionId && this.size) this.send({ type: "terminal_resize", session_id: this.sessionId, ...this.size });
  }

  input(data: string): void {
    if (this.sessionId && data) this.send({ type: "terminal_input", session_id: this.sessionId, data });
  }

  /**
   * A drag the view did not take (it holds no history, or the program is on the alternate screen), `lines` > 0
   * back in time: what the program scrolls with (core/terminal/wheel.ts), paced by the wheel gate; nothing
   * when the program takes neither. `lines` 0 is a finger coming down: travel still waiting (a fling's tail)
   * is dropped.
   */
  drag(lines: number): void {
    if (lines === 0) return this.wheel.stop();
    const pane = paneForDrag(this.history.panes);
    const kind = wheelKind(pane);
    if (kind === "none") return;
    this.wheel.use(kind === "mouse" && this.options.program?.() === "claude" ? this.claude : this.lines);
    this.wheel.add(lines);
  }

  private sendWheel(presses: number): void {
    const bytes = wheelBytes(paneForDrag(this.history.panes), presses);
    // Marked as a scroll: reading, so the computer never takes the Session's size from another viewer for it.
    if (bytes) this.sendScrollInput(bytes);
    else this.wheel.answered();
  }

  /** Whether a tap at a live cell is a click: the program asked for mouse reports. */
  get clickable(): boolean {
    return Boolean(paneForDrag(this.history.panes)?.mouse);
  }

  /**
   * A tap at a live cell (0-based) as a click for the program (core/terminal/wheel.ts, clickBytes). It is
   * acting, like typing: it takes the Session's size back from another viewer.
   */
  click(col: number, row: number): boolean {
    const bytes = clickBytes(paneForDrag(this.history.panes), col, row);
    if (!bytes || !this.sessionId) return false;
    this.input(bytes);
    return true;
  }

  private sendScrollInput(data: string): void {
    if (this.sessionId) this.send({ type: "terminal_input", session_id: this.sessionId, data, scroll: true });
  }

  /** Try again after the attachment failed to open ("Couldn't attach"): opens it now, if it is not open or opening. */
  retry(): void {
    // Try again: the Session gets its own time to appear again.
    this.firstOpen = null;
    this.open();
  }

  /** Ask for the history again (after "History could not load"). */
  retryHistory(): void {
    this.feed.retry();
  }

  /** The history the view holds, row for row: its plain text and flags, for search and the prompt jumps. */
  get history(): TerminalHistoryModel {
    return this.feed.model;
  }

  /** Whether this terminal is attached to the computer's attachment `id`. */
  holds(id: string): boolean {
    return !this.closed && this.sessionId === id;
  }

  get attached(): boolean {
    return this.sessionId !== null;
  }

  close(): void {
    if (this.closed) return;
    this.closed = true;
    clearTimeout(this.again);
    if (this.sessionId) this.send({ type: "terminal_close", session_id: this.sessionId });
    this.sessionId = null;
    this.wheel.reset();
    this.feed.close();
    this.stops.splice(0).forEach((stop) => stop());
  }

  private open(): void {
    if (this.closed || this.exited || this.opening || this.sessionId || !this.size || this.transport.state !== "connected") return;
    this.opening = true;
    this.firstOpen ??= Date.now();
    const previous = openQueues.get(this.transport) ?? Promise.resolve();
    const turn = previous.then(() => this.attach());
    openQueues.set(this.transport, turn.catch(() => {}));
  }

  private attach(): Promise<void> {
    return new Promise<void>((resolve) => {
      if (this.closed || this.transport.state !== "connected" || !this.size) {
        this.opening = false;
        return resolve();
      }
      const done = (action: () => void) => {
        stopOpened();
        stopFailed();
        clearTimeout(timer);
        this.opening = false;
        this.asked = false;
        action();
        resolve();
      };
      // The computer answers opens in order, and names the Session it opened (`target_id`): an answer for another
      // Session is another view's (an open given up on, whose answer came late), never this one's.
      const forMe = (frame: Frame) => typeof frame.target_id !== "string" || frame.target_id === this.targetId;
      const stopOpened = this.transport.on("terminal_opened", (frame) => forMe(frame) && done(() => {
        const id = typeof frame.session_id === "string" ? frame.session_id : "";
        if (!id) return;
        // Closed while it was opening: nobody holds it, so it is given back (`watchOrphans`).
        if (this.closed) return;
        this.sessionId = id;
        this.wheel.reset();
        this.handlers.reset();
        this.feed.attach(id);
        const cols = Number(frame.cols), rows = Number(frame.rows);
        if (this.size && (cols !== this.size.cols || rows !== this.size.rows)) this.send({ type: "terminal_resize", session_id: id, ...this.size });
      }));
      const stopFailed = this.transport.on("terminal_error", (frame) => {
        if (frame.session_id || !forMe(frame)) return;
        const message = String(frame.message ?? "The terminal could not open.");
        if (NOT_YET.test(message) && Date.now() - (this.firstOpen ?? Date.now()) < terminalTiming.notYetForMs) {
          return done(() => {
            clearTimeout(this.again);
            this.again = setTimeout(() => this.open(), terminalTiming.notYetMs);
          });
        }
        done(() => this.handlers.error(message));
      });
      const timer = setTimeout(() => done(() => this.handlers.error("The terminal did not open.")), OPEN_TIMEOUT_MS);
      if (this.send({ type: "terminal_open", target_id: this.targetId, ...this.size })) this.asked = true;
      else done(() => {});
    });
  }

  private send(frame: Frame): boolean {
    try {
      this.transport.send(frame);
      return true;
    } catch {
      return false;
    }
  }
}
