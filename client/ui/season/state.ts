import { effect, lifecycle, platform, signal } from "nsh";
import { isChristmas } from "../../core/season/christmas";
import { clock, ensureZones, zoneKnown } from "../calendar/clock";

const on = signal(false);

/** It is Christmas on this phone (`core/season/christmas.ts`). */
export const christmas = (): boolean => on();

/** Follows the phone's own date, on the phones and the Mac: a browser has none of it. The Calendar's clock is what ticks. */
export function followChristmas(): void {
  if (platform.os === "web") return;
  void ensureZones();
  effect(() => {
    lifecycle();
    const { zones } = clock();
    on.set(zoneKnown() && zones.knows(zones.device) && isChristmas(Date.now(), zones));
  });
}
