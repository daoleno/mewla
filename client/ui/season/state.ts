import { effect, host, lifecycle, platform, signal } from "nsh";
import { isChristmas } from "../../core/season/christmas";
import { clock, ensureZones, zoneKnown } from "../calendar/clock";

const on = signal(false);

/** It is Christmas on this phone (`core/season/christmas.ts`). */
export const christmas = (): boolean => on();

/**
 * Follows the phone's own date; the Calendar's clock is what ticks. The phones only: a browser has none of it, nor the
 * Mac, whose host does not answer `calendar.zones`.
 */
export function followChristmas(): void {
  // The tests' phone (testing/fixtures.ts) says no: a test is the same on any day.
  if (platform.os === "web" || (host.params as { christmas?: boolean }).christmas === false) return;
  void ensureZones();
  effect(() => {
    lifecycle();
    const { zones } = clock();
    on.set(zoneKnown() && zones.knows(zones.device) && isChristmas(Date.now(), zones));
  });
}
