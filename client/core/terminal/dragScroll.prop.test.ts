// Bug e603168db: the wheel presses and cursor keys of a drag on a program's own screen went as plain terminal_input,
// which the computer treats as acting: it took the Session's size from another viewer for a mere scroll. Property:
// for any drags on a scrollable alternate-screen pane (mouse reports in any encoding, or alternate-scroll keys), every
// write they produce is marked as a scroll, and they do produce writes.
import { expect, test } from "bun:test";
import fc from "fast-check";
import type { Frame, Transport } from "../transport";
import type { PaneScrollMode } from "./history";
import { TerminalSession } from "./session";

function fakeTransport(sent: Frame[]) {
  const listeners = new Map<string, Set<(frame: Frame) => void>>();
  const emit = (frame: Frame) => listeners.get(String(frame.type))?.forEach((listener) => listener(frame));
  const transport = {
    state: "connected",
    on(type: string, listener: (frame: Frame) => void) {
      const set = listeners.get(type) ?? new Set();
      listeners.set(type, set);
      set.add(listener);
      return () => set.delete(listener);
    },
    send(frame: Frame) {
      sent.push(frame);
      if (frame.type === "terminal_open") emit({ type: "terminal_opened", session_id: "t1", cols: frame.cols, rows: frame.rows });
    },
    request: () => new Promise(() => {}),
  };
  return transport as unknown as Transport;
}

/** A clock the test runs by hand: the drag's pacing timers fire in order, at once. */
function manualClock() {
  let now = 0;
  let timers: Array<{ at: number; fn: () => void; id: number }> = [];
  let next = 0;
  return {
    now: () => now,
    setTimeout: (fn: () => void, ms: number) => {
      const id = ++next;
      timers.push({ at: now + ms, fn, id });
      return id;
    },
    clearTimeout: (handle: unknown) => {
      timers = timers.filter((timer) => timer.id !== handle);
    },
    drain() {
      for (let guard = 0; guard < 500 && timers.length; guard++) {
        timers.sort((a, b) => a.at - b.at || a.id - b.id);
        const timer = timers.shift()!;
        now = Math.max(now, timer.at);
        timer.fn();
      }
    },
  };
}

const pane: fc.Arbitrary<PaneScrollMode> = fc.oneof(
  fc.constantFrom("sgr", "urxvt", "utf8", "x10", undefined).map((format) => ({ mouse: true, alt_scroll: false, ...(format ? { mouse_format: format } : {}) })),
  fc.boolean().map((appCursor) => ({ mouse: false, alt_scroll: true, app_cursor: appCursor })),
).map((modes) => ({ id: "p1", left: 0, top: 0, cols: 80, rows: 24, alternate: true, ...modes }));

const handlers = { output() {}, reset() {}, exit() {}, error() {}, history() {}, historyNotice() {}, sessionSize() {} };
const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

test("prop: a drag's wheel presses and keys always go as scroll reports", async () => {
  await fc.assert(
    fc.asyncProperty(pane, fc.array(fc.integer({ min: -60, max: 60 }).filter((lines) => lines !== 0), { minLength: 1, maxLength: 5 }), async (scrollable, drags) => {
      const sent: Frame[] = [];
      const clock = manualClock();
      const term = new TerminalSession(fakeTransport(sent), "w1", handlers as never, { clock });
      term.resize(80, 24);
      await settle();
      expect(term.attached).toBe(true);
      term.history.panes = [scrollable];
      for (const lines of drags) {
        term.drag(lines);
        clock.drain();
      }
      const inputs = sent.filter((frame) => frame.type === "terminal_input");
      expect(inputs.length).toBeGreaterThan(0);
      for (const input of inputs) expect(input.scroll).toBe(true);
      term.close();
    }),
  );
});
