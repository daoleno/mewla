import { describe, expect, test } from "bun:test";
import { ANSWER_MS, ClaudeWheel, FRAME_MS, LinePlanner, RETRY_MS, WheelGate, type GateClock } from "./wheelGate";

describe("Claude Code's wheel, as measured against Claude Code 2.1.323 in its fullscreen view", () => {
  test("the first press against the last direction moves nothing; a bounce back turns on the fast wheel mode", () => {
    const wheel = new ClaudeWheel();
    expect(wheel.press(1, 1000)).toBe(1);
    expect(wheel.press(-1, 1100)).toBe(0);
    expect(wheel.press(-1, 1150)).toBe(1);
    const bounce = new ClaudeWheel();
    bounce.press(1, 1000);
    bounce.press(-1, 1100);
    bounce.press(1, 1150);
    expect(bounce.press(1, 1200)).toBeGreaterThan(3);
  });

  test("a plan never moves Claude past the travel, and counts the press a reversal loses", () => {
    const wheel = new ClaudeWheel();
    expect(wheel.plan(10, 1000)).toEqual({ presses: 7, lines: 10 });
    // Right after, one press would move two rows: one line waits.
    expect(wheel.plan(1, 1001)).toEqual({ presses: 0, lines: 0 });
    expect(wheel.plan(1, 1060)).toEqual({ presses: 1, lines: 1 });
    // Back toward now: the first press is lost to the reversal, so two go for one row.
    expect(wheel.plan(-1, 1200)).toEqual({ presses: -2, lines: -1 });
  });
});

function fakeClock() {
  let now = 1000;
  let timers: Array<{ at: number; fn: () => void; id: number }> = [];
  let ids = 0;
  const clock: GateClock = {
    now: () => now,
    setTimeout: (fn, ms) => {
      const id = ++ids;
      timers.push({ at: now + ms, fn, id });
      return id;
    },
    clearTimeout: (id) => {
      timers = timers.filter((t) => t.id !== id);
    },
  };
  const advance = (ms: number) => {
    const end = now + ms;
    for (;;) {
      const next = timers.filter((t) => t.at <= end).sort((a, b) => a.at - b.at)[0];
      if (!next) break;
      timers = timers.filter((t) => t !== next);
      now = next.at;
      next.fn();
    }
    now = end;
  };
  return { clock, advance };
}

describe("the wheel gate", () => {
  test("at most one write a frame, however fast the program answers", () => {
    const { clock, advance } = fakeClock();
    const sent: number[] = [];
    const gate = new WheelGate((n) => sent.push(n), new LinePlanner(), clock);
    gate.add(1);
    gate.answered();
    gate.add(1);
    expect(sent).toEqual([1]);
    advance(FRAME_MS);
    expect(sent).toEqual([1, 1]);
  });

  test("a program that does not answer (nothing left to scroll) holds the next write only so long", () => {
    const { clock, advance } = fakeClock();
    const sent: number[] = [];
    const gate = new WheelGate((n) => sent.push(n), new LinePlanner(), clock);
    gate.add(2);
    gate.add(1);
    advance(ANSWER_MS - 1);
    expect(sent).toEqual([2]);
    advance(1);
    expect(sent).toEqual([2, 1]);
  });

  test("travel Claude cannot take now (it would overshoot) is tried again past its window", () => {
    const { clock, advance } = fakeClock();
    const sent: number[] = [];
    const gate = new WheelGate((n) => sent.push(n), new ClaudeWheel(), clock);
    gate.add(10);
    expect(sent).toEqual([7]);
    advance(FRAME_MS);
    gate.answered();
    gate.add(1);
    expect(sent).toEqual([7]);
    advance(RETRY_MS);
    expect(sent).toEqual([7, 1]);
    expect(gate.waiting).toBe(0);
  });
});
