import { describe, expect, test } from "bun:test";
import type { DeadlineTimers } from "./screenLiveDeadline";
import { VIEWER_NOT_GRANTED, VIEWER_NOT_READY, VIEWER_UNAVAILABLE, viewerErrorReason, viewerWatchTiming, watchViewer } from "./viewerWatch";

function manualTimers() {
  let now = 0;
  const due: Array<{ at: number; run: () => void; id: number }> = [];
  let next = 0;
  const timers: DeadlineTimers = {
    set: (run, ms) => {
      const id = next++;
      due.push({ at: now + ms, run, id });
      return id;
    },
    clear: (handle) => {
      const i = due.findIndex((t) => t.id === handle);
      if (i >= 0) due.splice(i, 1);
    },
  };
  const advance = async (ms: number) => {
    now += ms;
    for (;;) {
      due.sort((a, b) => a.at - b.at);
      const first = due[0];
      if (!first || first.at > now) break;
      due.shift();
      first.run();
      await Promise.resolve();
      await Promise.resolve();
    }
  };
  return { timers, advance };
}

describe("watchViewer", () => {
  test("an app whose web views are not granted is told so at the check, not at the 20 s deadline", async () => {
    const { timers, advance } = manualTimers();
    const reasons: string[] = [];
    watchViewer({ available: async () => false, fail: (r) => reasons.push(r), timers });
    await advance(viewerWatchTiming.checkMs - 1);
    expect(reasons).toEqual([]);
    await advance(1);
    expect(reasons).toEqual([VIEWER_NOT_GRANTED]);
    await advance(viewerWatchTiming.deadlineMs);
    expect(reasons).toHaveLength(1);
  });

  test("a page that shows but never comes up is given up on at the deadline, also when the shell can't say", async () => {
    for (const available of [async () => true, async () => Promise.reject(new Error("no such call"))]) {
      const { timers, advance } = manualTimers();
      const reasons: string[] = [];
      watchViewer({ available, fail: (r) => reasons.push(r), timers });
      await advance(viewerWatchTiming.deadlineMs - 1);
      expect(reasons).toEqual([]);
      await advance(1);
      expect(reasons).toEqual([VIEWER_NOT_READY]);
    }
  });

  test("a page ready in time stops the watch", async () => {
    const { timers, advance } = manualTimers();
    const reasons: string[] = [];
    let asked = 0;
    const stop = watchViewer({ available: async () => (asked++, false), fail: (r) => reasons.push(r), timers });
    await advance(1_000);
    stop();
    await advance(viewerWatchTiming.deadlineMs * 2);
    expect(reasons).toEqual([]);
    expect(asked).toBe(0);
  });

  test("web view errors read as what they mean", () => {
    expect(viewerErrorReason({ code: "ERR_ACCESS_DENIED", message: "webview is not granted" })).toBe(VIEWER_NOT_GRANTED);
    expect(viewerErrorReason({ code: "ERR_FEATURE_UNAVAILABLE_ON_PLATFORM" })).toBe(VIEWER_UNAVAILABLE);
    expect(viewerErrorReason({ code: "EIO", message: "net::ERR_FAILED" })).toBe(`${VIEWER_NOT_READY} net::ERR_FAILED`);
    expect(viewerErrorReason({})).toBe(VIEWER_NOT_READY);
  });
});
