import { describe, expect, test } from "bun:test";
import { rubberBand, rubberBandStops, SIDE_SWIPE, sideDismissed, sideOf, sideSwipeCounts, sideSwipeOutcome, sideTarget } from "./sideSwipe";

describe("Brain's sideways swipes", () => {
  test("right brings the cat's page (from the left), left brings Work (from the right)", () => {
    expect(sideTarget(80)).toBe("computer");
    expect(sideTarget(-80)).toBe("work");
    expect(sideOf("computer")).toBe("left");
    expect(sideOf("work")).toBe("right");
  });

  test("a page goes back the way it came: only the other way closes it", () => {
    // The cat's page came from the left: a finger moving left closes it.
    expect(sideDismissed("left", -90, 0)).toBe(true);
    expect(sideDismissed("left", 90, 0)).toBe(false);
    expect(sideDismissed("left", -40, 0)).toBe(false);
    expect(sideDismissed("left", -40, -900)).toBe(true);
    expect(sideDismissed("left", -90, 900)).toBe(false);
    // Work came from the right: a finger moving right closes it.
    expect(sideDismissed("right", 90, 0)).toBe(true);
    expect(sideDismissed("right", -90, 0)).toBe(false);
    expect(sideDismissed("right", 40, 900)).toBe(true);
  });

  test("the activation is stricter than 45°: sideways must lead before any vertical drift fails it", () => {
    // Within about 32° of level: 16 across before 10 up or down.
    expect(Math.atan2(SIDE_SWIPE.failOffsetY, SIDE_SWIPE.activeOffsetX) * (180 / Math.PI)).toBeLessThan(35);
  });

  test("a touch by either screen edge is the system's back gesture", () => {
    expect(sideSwipeCounts({ originX: 10, width: 390 })).toBe(false);
    expect(sideSwipeCounts({ originX: 380, width: 390 })).toBe(false);
    expect(sideSwipeCounts({ originX: 200, width: 390 })).toBe(true);
    expect(sideSwipeCounts({ originX: 200, width: 0 })).toBe(false);
  });

  test("a release short of the threshold, slow, goes back", () => {
    expect(sideSwipeOutcome(-50, -100)).toBeNull();
    expect(sideSwipeOutcome(20, 2000)).toBeNull();
    expect(sideSwipeOutcome(0, 0)).toBeNull();
  });

  test("past the threshold it opens, unless flung back", () => {
    expect(sideSwipeOutcome(90, 0)).toBe("computer");
    expect(sideSwipeOutcome(-90, 0)).toBe("work");
    expect(sideSwipeOutcome(90, -900)).toBeNull();
  });

  test("a quick flick opens from a shorter distance, only the same way", () => {
    expect(sideSwipeOutcome(40, 900)).toBe("computer");
    expect(sideSwipeOutcome(-40, -900)).toBe("work");
    expect(sideSwipeOutcome(-40, 900)).toBeNull();
  });

  test("the rubber band follows at first, resists, and never passes its band", () => {
    expect(rubberBand(0)).toBe(0);
    expect(rubberBand(4)).toBeGreaterThan(3.8);
    expect(rubberBand(-60)).toBe(-rubberBand(60));
    expect(rubberBand(10_000)).toBeLessThan(SIDE_SWIPE.band);
    const { inputRange, outputRange } = rubberBandStops();
    expect(inputRange).toEqual([...inputRange].sort((a, b) => a - b));
    expect(outputRange.every((y, i) => i === 0 || y > outputRange[i - 1]!)).toBe(true);
  });
});
