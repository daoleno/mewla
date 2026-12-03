// Bug d7b8ced30: a terminal out of sight (the chat in front of it) still sent the grid its hidden web view measured
// (2x2, 21 columns) as the Session's size, and Claude drew its menus that narrow on the computer. Property: over any
// run of show, hide and resize, the computer is never sent a grid measured out of sight while the terminal is out of
// sight, nor ever once the terminal has measured a grid in sight.
import { expect, test } from "bun:test";
import fc from "fast-check";
import type { Frame, Transport } from "../transport";
import { TerminalSession } from "./session";

type Action = { kind: "show" } | { kind: "hide" } | { kind: "resize"; cols: number; rows: number; shown: boolean };

/** Grids a hidden web view measures are small; the grids of a view in sight are large, so each sent size says where it came from. */
const action: fc.Arbitrary<Action> = fc.oneof(
  fc.constant<Action>({ kind: "show" }),
  fc.constant<Action>({ kind: "hide" }),
  fc.record({ cols: fc.integer({ min: 2, max: 21 }), rows: fc.integer({ min: 2, max: 6 }) }).map((grid) => ({ kind: "resize" as const, ...grid, shown: false })),
  fc.record({ cols: fc.integer({ min: 40, max: 200 }), rows: fc.integer({ min: 10, max: 60 }) }).map((grid) => ({ kind: "resize" as const, ...grid, shown: true })),
);

function fakeTransport(onSend: (frame: Frame) => void) {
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
      onSend(frame);
      if (frame.type === "terminal_open") emit({ type: "terminal_opened", session_id: "t1", cols: frame.cols, rows: frame.rows });
    },
    request: () => new Promise(() => {}),
  };
  return transport as unknown as Transport;
}

const handlers = { output() {}, reset() {}, exit() {}, error() {}, history() {}, historyNotice() {}, sessionSize() {} };
const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

test("prop: a grid measured out of sight never becomes the Session's size while hidden or after a grid in sight", async () => {
  await fc.assert(
    fc.asyncProperty(fc.array(action, { minLength: 1, maxLength: 10 }), async (actions) => {
      let hidden = false;
      let measuredInSight = false;
      const problems: string[] = [];
      const transport = fakeTransport((frame) => {
        if (frame.type !== "terminal_open" && frame.type !== "terminal_resize") return;
        const small = Number(frame.cols) <= 21 && Number(frame.rows) <= 6;
        if (small && hidden) problems.push(`${frame.type} ${frame.cols}x${frame.rows} while hidden`);
        if (small && measuredInSight) problems.push(`${frame.type} ${frame.cols}x${frame.rows} after a grid in sight`);
      });
      const term = new TerminalSession(transport, "w1", handlers as never);
      for (const step of actions) {
        if (step.kind === "show") {
          hidden = false;
          term.setShown(true);
        } else if (step.kind === "hide") {
          hidden = true;
          term.setShown(false);
        } else {
          // A small grid is what a view out of sight measures; a large one only comes from a view in sight.
          if (step.shown && hidden) continue;
          if (!step.shown && !hidden) continue;
          term.resize(step.cols, step.rows);
          if (step.shown) measuredInSight = true;
        }
        await settle();
      }
      term.close();
      expect(problems).toEqual([]);
    }),
    { numRuns: 100 },
  );
});
