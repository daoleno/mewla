import { createAnimatedValue, reduceMotion, untracked, View, windowSize, type JSX, type PanEvent } from "nsh";
import { SIDE_SWIPE, sideDismissed, sideSwipeCounts, sideSwipeOutcome } from "../../core/shell/sideSwipe";
import { haptic } from "../shell/haptics";

/**
 * Tabs inside a sideways page, as the horizontal swipe sees them (Work's project chips): where the shown one is, how
 * many there are, and the move to the next or the previous one.
 */
export type Pager = { index: () => number; count: () => number; go: (by: -1 | 1) => void };

/** Where the tabs' list follows the finger: one for one at first, slower and slower (never the whole way across). */
const PAGE_STOPS = (() => {
  const right = [0, 16, 32, 64, 96, 160, 240, 400, 600];
  const inputRange = [...right.slice(1).reverse().map((x) => -x), ...right];
  return { inputRange, outputRange: inputRange.map((x) => x / (1 + Math.abs(x) / 360)) };
})();

/**
 * The drag of a sideways page that came from `from` (core/shell/sideSwipe.ts), decided natively as the thread's is:
 *  - On its own, the way back closes it: the cat's page came from the left, so a finger moving left closes it; Work came
 *    from the right, so a finger moving right does (`sideDismissed`). The page follows the finger only that way.
 *  - With tabs (`bind`): a finger moving left shows the next tab and one moving right the previous, the tabs' list
 *    following the finger and the next one coming in from the other side. Only at the first tab does a finger moving
 *    the way back close the page instead; at the last tab a finger moving on gives a little, and goes back.
 * `Pan` goes around the content; `offset` is the page's (the way back), `pageOffset` the tabs' list's. A touch that goes
 * down by a screen edge is the system's Back, as on Brain.
 */
export function createSideDismiss(options: { from: "left" | "right"; onClose: () => void }) {
  const x = createAnimatedValue(0);
  const counts = createAnimatedValue(0);
  // What the pan under way does: the page follows it (1 at the first tab, or with none), and the list follows it each way.
  const closes = createAnimatedValue(1);
  const listBack = createAnimatedValue(0);
  const listOn = createAnimatedValue(1);
  const back = options.from === "left" ? -1 : 1;
  let pager: Pager | null = null;
  // Whether the pan under way is the page's (not begun by a screen edge).
  let mine = false;
  let first = true;
  let last = true;
  let tabs = false;

  // Follows the finger one for one the way back, not at all the other way.
  const offset = x.mul(counts).mul(closes).interpolate({
    inputRange: [-600, 0, 600],
    outputRange: back < 0 ? [-600, 0, 0] : [0, 0, 600],
    extrapolate: "clamp",
  });
  // The tabs' list: toward the previous tab (the way back, positive) while there is one, toward the next (negative) always.
  const toward = x.mul(counts);
  const pageOffset = toward
    .interpolate({ inputRange: [-600, 0, 600], outputRange: [0, 0, 600], extrapolate: "clamp" }).mul(listBack)
    .add(toward.interpolate({ inputRange: [-600, 0, 600], outputRange: [-600, 0, 0], extrapolate: "clamp" }).mul(listOn))
    .interpolate({ ...PAGE_STOPS, extrapolate: "clamp" });

  const start = (e: PanEvent) => {
    mine = sideSwipeCounts({ originX: e.origin.x, width: untracked(windowSize).width });
    counts.set(mine ? 1 : 0);
    tabs = pager !== null && pager.count() > 1;
    const at = tabs ? pager!.index() : 0;
    first = !tabs || at === 0;
    last = !tabs || at === pager!.count() - 1;
    // With tabs the page follows only from the first one; the list follows toward the previous tab unless it is the first.
    closes.set(first ? 1 : 0);
    listBack.set(tabs && !first ? 1 : 0);
    listOn.set(tabs ? (last ? 0.3 : 1) : 0);
  };

  const rest = () => {
    x.set(0);
    counts.set(0);
  };

  const springBack = (velocity: number) => {
    if (untracked(reduceMotion)) return rest();
    void x.spring(0, { velocity, ...SIDE_SWIPE.spring }).then(({ finished }) => {
      if (finished) counts.set(0);
    });
  };

  const end = (e: PanEvent) => {
    const dx = e.translation.x;
    const vx = e.velocity.x;
    if (!mine || e.cancelled) return springBack(vx);
    // A tab: past the commit (or a flick) the other way from the page's own, the next or the previous one.
    if (tabs && sideSwipeOutcome(dx, vx) !== null) {
      const by = dx < 0 ? 1 : -1;
      const to = pager!.index() + by;
      if (to >= 0 && to < pager!.count()) {
        haptic.impact("light");
        pager!.go(by);
        // The new tab's list comes in from where the old one was going.
        if (untracked(reduceMotion)) return rest();
        closes.set(0);
        listBack.set(1);
        listOn.set(1);
        x.set(by > 0 ? 400 : -400);
        void x.spring(0, { velocity: 0, ...SIDE_SWIPE.spring }).then(({ finished }) => {
          if (finished) counts.set(0);
        });
        return;
      }
    }
    if (first && sideDismissed(options.from, dx, vx)) {
      haptic.impact("light");
      options.onClose();
      return;
    }
    springBack(vx);
  };

  function Pan(props: { children: JSX.Element; testID?: string }) {
    return (
      <View testID={props.testID} class="flex-1" pan={{ x }} panActivation={{ activeOffsetX: SIDE_SWIPE.activeOffsetX, failOffsetY: SIDE_SWIPE.failOffsetY }} onPanStart={start} onPanEnd={end}>
        {props.children}
      </View>
    );
  }

  /** The tabs the swipe moves between, when the page has them (read where its pan begins). */
  const bind = (next: Pager | null) => {
    pager = next;
  };

  return { Pan, offset, pageOffset, rest, bind };
}

export type SideDismiss = ReturnType<typeof createSideDismiss>;
