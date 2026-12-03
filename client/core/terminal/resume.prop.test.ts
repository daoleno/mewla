// TERM-RESUME (spec/INVARIANTS.md). A terminal view does not resume from an offset: every attachment (the first,
// and again after a drop, a move onto another socket, a lost attachment or a retry) starts with a reset and the
// computer's replay of the screen, then the program's output. So what must hold is: after its latest reset, a view
// shows the output of one attachment, and that attachment is of the view's own Session.
//
// And no attachment is left on the computer that no view shows (an orphan streams to the phone until the socket
// closes).
//
// The model drives real TerminalSessions (two views, of one Session or two) on one fake connection against a fake
// computer that answers `terminal_open`s in order, as the daemon does (one at a time per connection), with an
// attachment or an error, late or never; with timeouts (fake timers), drops, moves, retries and closes. Output of
// every live attachment is tagged with its attachment, so a view can be checked for what it shows.
import { afterEach, beforeEach, expect, jest, test } from "bun:test";
import fc from "fast-check";
import type { Frame, Transport } from "../transport";
import { TerminalSession, type TerminalHandlers } from "./session";

class FakeConnection {
  state = "connected";
  sent: Frame[] = [];
  private listeners = new Map<string, Set<(frame: Frame) => void>>();
  on(type: string, listener: (frame: Frame) => void) {
    const set = this.listeners.get(type) ?? new Set();
    this.listeners.set(type, set);
    set.add(listener);
    return () => set.delete(listener);
  }
  emit(frame: Frame) {
    [...(this.listeners.get(frame.type) ?? [])].forEach((listener) => listener(frame));
  }
  send(frame: Frame) {
    if (this.state !== "connected") throw new Error("Daemon is not connected.");
    this.sent.push(frame);
  }
}

type View = { target: string; session: TerminalSession; shown: string[]; closed: boolean };

type Step =
  | { kind: "resize"; view: number; cols: number }
  | { kind: "answer"; ok: boolean }
  | { kind: "late" }
  | { kind: "output" }
  | { kind: "drop" }
  | { kind: "move" }
  | { kind: "retry"; view: number }
  | { kind: "close"; view: number }
  | { kind: "lost"; view: number };

const step: fc.Arbitrary<Step> = fc.oneof(
  fc.record({ kind: fc.constant("resize" as const), view: fc.integer({ min: 0, max: 1 }), cols: fc.integer({ min: 80, max: 81 }) }),
  fc.record({ kind: fc.constant("answer" as const), ok: fc.boolean() }),
  fc.constant({ kind: "late" as const }),
  fc.constant({ kind: "output" as const }),
  fc.constant({ kind: "drop" as const }),
  fc.constant({ kind: "move" as const }),
  fc.record({ kind: fc.constant("retry" as const), view: fc.integer({ min: 0, max: 1 }) }),
  fc.record({ kind: fc.constant("close" as const), view: fc.integer({ min: 0, max: 1 }) }),
  fc.record({ kind: fc.constant("lost" as const), view: fc.integer({ min: 0, max: 1 }) }),
);

const flush = async () => {
  for (let i = 0; i < 10; i++) await Promise.resolve();
};

async function check(targets: [string, string], steps: Step[]): Promise<void> {
  const conn = new FakeConnection();
  let opened = 0;
  let seen = 0;
  /** `terminal_open`s the computer has not answered, in order. */
  const queue: string[] = [];
  /** The computer's live attachments: session id → target. */
  const live = new Map<string, string>();
  let out = 0;
  const views: View[] = targets.map((target) => {
    const view: View = { target, shown: [], closed: false } as View;
    const handlers: TerminalHandlers = {
      reset: () => void (view.shown = []),
      output: (data) => void view.shown.push(data),
      sessionSize: () => {},
      history: () => {},
      historyNotice: () => {},
      exit: () => {},
      error: () => {},
    };
    view.session = new TerminalSession(conn as unknown as Transport, target, handlers);
    return view;
  });
  /** The computer reads what the views sent: opens queue up, closes end attachments. */
  const read = () => {
    for (const frame of conn.sent.slice(seen)) {
      if (frame.type === "terminal_open") queue.push(String(frame.target_id));
      if (frame.type === "terminal_close") live.delete(String(frame.session_id));
    }
    seen = conn.sent.length;
  };
  const answer = (ok: boolean) => {
    read();
    const target = queue.shift();
    if (target === undefined) return;
    // daemon/terminal Manager.Open: a connection's earlier attachment of the same Session closes first.
    for (const [id, of] of live) if (of === target) live.delete(id);
    if (ok) {
      const id = `${target}#${++opened}`;
      live.set(id, target);
      conn.emit({ type: "terminal_opened", session_id: id, target_id: target, cols: 80, rows: 24 });
    } else {
      conn.emit({ type: "terminal_error", code: "open_failed", target_id: target, message: "the session host did not answer" });
    }
  };
  const invariants = (where: string) => {
    // No attachment is left on the computer that no view shows: each live one streams to exactly one open view.
    for (const [id] of live) {
      const data = `${id}:${++out}`;
      conn.emit({ type: "terminal_output", session_id: id, data });
      const showing = views.filter((view) => !view.closed && view.shown.at(-1) === data).length;
      expect({ where, attachment: id, shownBy: showing }).toEqual({ where, attachment: id, shownBy: 1 });
    }
    for (const view of views) {
      if (view.closed) continue;
      const from = new Set(view.shown.map((data) => data.split(":")[0]!));
      // One attachment since the latest reset, and it is of the view's own Session.
      expect({ where, target: view.target, attachments: from.size <= 1 }).toEqual({ where, target: view.target, attachments: true });
      for (const id of from) expect({ where, view: view.target, showing: id.split("#")[0] }).toEqual({ where, view: view.target, showing: view.target });
    }
  };
  for (const s of steps) {
    switch (s.kind) {
      case "resize":
        if (!views[s.view]!.closed) views[s.view]!.session.resize(s.cols, 24);
        break;
      case "answer":
        answer(s.ok);
        break;
      case "late":
        // Long enough for an open in flight to time out on the phone; its answer may still come later.
        jest.advanceTimersByTime(16_000);
        break;
      case "output":
        for (const [id] of live) conn.emit({ type: "terminal_output", session_id: id, data: `${id}:${++out}` });
        break;
      case "drop":
        // The computer closes a connection's attachments with its socket; what it had not answered is gone.
        conn.state = "connecting";
        live.clear();
        read();
        queue.length = 0;
        conn.emit({ type: "disconnected" });
        conn.state = "connected";
        conn.emit({ type: "connected" });
        break;
      case "move":
        // Make-before-break: the old socket's attachments and unanswered opens stay behind with it (its frames
        // without a request id are not handed over); the views tell the new socket again.
        live.clear();
        read();
        queue.length = 0;
        conn.emit({ type: "moved" });
        break;
      case "retry":
        if (!views[s.view]!.closed) views[s.view]!.session.retry();
        break;
      case "close":
        views[s.view]!.session.close();
        views[s.view]!.closed = true;
        break;
      case "lost": {
        // The computer forgot an attachment (its pane restarted): the view attaches again.
        const view = views[s.view]!;
        const id = [...live.keys()].find((key) => view.shown.some((data) => data.startsWith(`${key}:`)));
        if (!id) break;
        live.delete(id);
        conn.emit({ type: "terminal_error", session_id: id, message: `unknown terminal session: ${id}` });
        break;
      }
    }
    await flush();
    read();
    invariants(JSON.stringify(s));
  }
  for (const view of views) view.session.close();
}

beforeEach(() => jest.useFakeTimers());
afterEach(() => jest.useRealTimers());

test("prop: after its latest reset a terminal view shows one attachment, of its own Session", async () => {
  await fc.assert(
    fc.asyncProperty(fc.constantFrom<[string, string]>(["t1", "t2"], ["t1", "t1"]), fc.array(step, { minLength: 10, maxLength: 40 }), check),
    { numRuns: 3000 },
  );
}, 120_000);

// Found by the model above: the computer answers opens in order and `terminal_opened` named no Session, so the
// answer to an open the phone had given up on (15 s) was taken by the next open on the connection: the second
// view showed the first view's Session.
test("a late answer to an abandoned open is not taken by the next view's open", async () => {
  await check(["t1", "t2"], [
    { kind: "resize", view: 0, cols: 80 },
    { kind: "late" },
    { kind: "resize", view: 1, cols: 80 },
    { kind: "answer", ok: true },
    { kind: "output" },
  ]);
});

// Found by the model above: two views opening on one connection (the second waits for the first's answer), and the
// connection moves onto another socket. Both asked again on the new socket, the waiting one before its turn, and
// then once more when its turn came: one answer was left over, and the next open on the connection (the first view
// attaching again after its Session's pane restarted) took it and showed the other view's Session.
test("a move while two views open asks each open once, and each view gets its own Session", async () => {
  await check(["t1", "t2"], [
    { kind: "resize", view: 1, cols: 80 },
    { kind: "resize", view: 0, cols: 80 },
    { kind: "move" },
    { kind: "answer", ok: true },
    { kind: "answer", ok: true },
    { kind: "answer", ok: true },
    { kind: "output" },
    { kind: "lost", view: 1 },
    { kind: "answer", ok: true },
    { kind: "output" },
  ]);
});

// Brain 12-03: the late answer of an open given up on (another view's Session, or this view's own after it gave up)
// was taken by nobody and kept streaming until the socket closed. It is given back at once.
test("an attachment nobody took is closed at once", async () => {
  await check(["t1", "t2"], [
    { kind: "resize", view: 0, cols: 80 },
    { kind: "late" },
    { kind: "resize", view: 1, cols: 80 },
    { kind: "answer", ok: true },
    { kind: "answer", ok: true },
    { kind: "output" },
  ]);
  await check(["t1", "t2"], [
    { kind: "resize", view: 0, cols: 80 },
    { kind: "late" },
    { kind: "answer", ok: true },
    { kind: "output" },
  ]);
  await check(["t1", "t2"], [
    { kind: "resize", view: 0, cols: 80 },
    { kind: "close", view: 0 },
    { kind: "answer", ok: true },
    { kind: "output" },
  ]);
});
