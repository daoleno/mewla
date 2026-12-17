import { createAnimatedValue, reduceMotion, untracked, View, windowSize, type JSX, type PanEvent } from "nsh";
import { rubberBand, rubberBandStops, SIDE_SWIPE, sideSwipeCounts, sideSwipeOutcome, type SideTarget } from "../../core/shell/sideSwipe";
import { Icon } from "../kit/Icon";
import { haptic } from "../shell/haptics";
import { onSidewaysScroller } from "../kit/sideways";

/** The round mark a pull uncovers, as wide as a touch target. */
const MARK = 44;

/**
 * Brain's sideways swipes on a phone (core/shell/sideSwipe.ts): a finger moving left opens the cat's page, one
 * moving right opens Work. `Thread` goes around the thread (never the composer or the header): its pan is decided
 * natively, so the thread's scroll keeps every touch that moved up or down first. `Page` wraps the whole page,
 * which follows the finger on a rubber band and uncovers, on the side it leaves, the mark of what a release
 * there opens; the mark grows to its full size where a release opens it. No words: the motion is the hint.
 */
export function createSidePull(options: { enabled: () => boolean; onOpen: (to: SideTarget) => void }) {
  const x = createAnimatedValue(0);
  // 1 while the pan under way is Brain's swipe (not begun by a screen edge, nor after a long press).
  const counts = createAnimatedValue(0);
  const offset = x.mul(counts).interpolate({ ...rubberBandStops(), extrapolate: "clamp" });
  const full = rubberBand(SIDE_SWIPE.commit);
  // The pan under way: whether it is Brain's swipe, decided once its start is measured (kit/sideways.tsx).
  let mine: Promise<boolean> = Promise.resolve(false);
  let run = 0;

  const settle = (velocity: number) => {
    const at = ++run;
    if (untracked(reduceMotion)) {
      x.set(0);
      counts.set(0);
      return;
    }
    void x.spring(0, { velocity, ...SIDE_SWIPE.spring }).then(({ finished }) => {
      if (finished && at === run) counts.set(0);
    });
  };

  const start = (e: PanEvent) => {
    const at = ++run;
    counts.set(0);
    // A drag is heard as a pan with or without `pan` bound (a mouse drag on the web): only an enabled one counts, and
    // never one begun by a screen edge (the system's) or on a code block or a table (theirs, even at their ends).
    if (!untracked(options.enabled) || !sideSwipeCounts({ originX: e.origin.x, width: untracked(windowSize).width })) {
      mine = Promise.resolve(false);
      return;
    }
    mine = onSidewaysScroller(e.origin.x, e.origin.y).then((on) => {
      if (on) return false;
      if (at === run) counts.set(1);
      return true;
    }, () => false);
  };

  const end = (e: PanEvent) => {
    const at = run;
    void mine.then((counted) => {
      if (at !== run) return;
      const to = counted && !e.cancelled ? sideSwipeOutcome(e.translation.x, e.velocity.x) : null;
      if (to) {
        haptic.impact("light");
        options.onOpen(to);
      }
      settle(to ? 0 : e.velocity.x);
    });
  };

  /** Around the thread (never the composer or the header): the pan, while swipes are on. */
  function Thread(props: { children: JSX.Element }) {
    const on = () => options.enabled();
    return (
      <View testID="side-pull-thread" class="flex-1" pan={on() ? { x } : undefined}
        panActivation={on() ? { activeOffsetX: SIDE_SWIPE.activeOffsetX, failOffsetY: SIDE_SWIPE.failOffsetY } : undefined}
        onPanStart={start} onPanEnd={end}>
        {props.children}
      </View>
    );
  }

  /** A mark in the gap the page leaves, in its middle, at its full size once a release there opens. */
  const mark = (side: "left" | "right", children: JSX.Element) => {
    const sign = side === "left" ? 1 : -1;
    const shown = offset.mul(sign);
    return (
      <View class="absolute bottom-0 top-0 justify-center" style={{ [side]: 0, opacity: shown.interpolate({ inputRange: [8, full * 0.6], outputRange: [0, 1] }) }}>
        <View class="items-center justify-center rounded-full bg-card" style={{
          width: MARK,
          height: MARK,
          transform: [
            { translateX: shown.mul(0.5 * sign).sub((MARK / 2) * sign) },
            { scale: shown.interpolate({ inputRange: [0, full - 1, full, full + 24], outputRange: [0.6, 0.86, 1.08, 1.08] }) },
          ],
        }}>{children}</View>
      </View>
    );
  };

  function Page(props: { children: JSX.Element }) {
    return (
      <View class="flex-1 bg-accent">
        {/* Uncovered by the page as it moves: Work at the left (a finger moving right), the cat's page at the right. */}
        <View testID="side-pull-marks" class="absolute inset-0" accessibilityElementsHidden importantForAccessibility="no-hide-descendants" style={{ pointerEvents: "none" }}>
          {mark("left", <Icon name="layers" size={22} tone="ink" />)}
          {/* The cat's paw, still: the header's cat is the one pet that plays its clips. */}
          {mark("right", <Icon name="paw" size={22} tone="ink" />)}
        </View>
        <View testID="side-pull-page" class="flex-1 bg-background" style={{ transform: [{ translateX: offset }] }}>{props.children}</View>
      </View>
    );
  }

  return { Thread, Page };
}
