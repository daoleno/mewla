import { createAnimatedValue, reduceMotion, signal, Text, untracked, View, windowSize, type JSX, type PanEvent } from "nsh";
import { rubberBand, rubberBandStops, SIDE_SWIPE, sideSwipeCounts, sideSwipeOutcome, type SideTarget } from "../../core/shell/sideSwipe";
import { feedOn } from "../feed/state";
import { Icon } from "../kit/Icon";
import { PetSprite } from "../pets/PetSprite";
import { StateDotMark } from "../tray/StateControl";
import { tray } from "../tray/state";
import { haptic } from "../shell/haptics";
import { onSidewaysScroller } from "../kit/sideways";

/** What a pull uncovers: the cat's still, as large as a touch target, and Work's pill. */
const MARK = 44;
const WORK_MARK = 52;

/**
 * Brain's sideways swipes on a phone (core/shell/sideSwipe.ts): a finger moving right opens the cat's page (in from the
 * left), one moving left opens Work (in from the right). `Thread` goes around the thread (never the composer or the header): its pan is decided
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
  // The marks exist while a pull does (made when a counted pan begins, gone once the page is back): at rest the page is
  // what it was, to the eye and to a screen reader alike.
  const pulling = signal(false);

  const settle = (velocity: number) => {
    const at = ++run;
    if (untracked(reduceMotion)) {
      x.set(0);
      counts.set(0);
      pulling.set(false);
      return;
    }
    void x.spring(0, { velocity, ...SIDE_SWIPE.spring }).then(({ finished }) => {
      if (finished && at === run) {
        counts.set(0);
        pulling.set(false);
      }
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
      if (at === run) {
        pulling.set(true);
        counts.set(1);
      }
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

  /** Around the thread (never the composer or the header): the pan, while swipes are on. Off, nothing listens: in a
   * browser a listener for a pan takes the mouse's press, and a reply's text could not be selected. */
  function Thread(props: { children: JSX.Element }) {
    const on = () => options.enabled();
    return (
      <View testID="side-pull-thread" class="flex-1" pan={on() ? { x } : undefined}
        panActivation={on() ? { activeOffsetX: SIDE_SWIPE.activeOffsetX, failOffsetY: SIDE_SWIPE.failOffsetY } : undefined}
        onPanStart={on() ? start : undefined} onPanEnd={on() ? end : undefined}>
        {props.children}
      </View>
    );
  }

  /**
   * A mark in the gap the page leaves, in its middle, at its full size once a release there opens: the page's own face
   * (owner 12-17, "2 Sticker": the cat's still, tilting upright as it is pulled; Work's "N need you" pill, its dot and count),
   * at the side its control is on.
   */
  const mark = (side: "left" | "right", width: number, tilt: number, children: JSX.Element) => {
    const sign = side === "left" ? 1 : -1;
    const shown = offset.mul(sign);
    return (
      <View class="absolute bottom-0 top-0 justify-center" style={{ [side]: 0, opacity: shown.interpolate({ inputRange: [8, full * 0.6], outputRange: [0, 1] }) }}>
        <View class="items-center justify-center" style={{
          width,
          height: MARK,
          transform: [
            { translateX: shown.mul(0.5 * sign).sub((width / 2) * sign) },
            { rotate: shown.interpolate({ inputRange: [0, full], outputRange: [`${tilt}deg`, "0deg"], extrapolate: "clamp" }) },
            { scale: shown.interpolate({ inputRange: [0, full - 1, full, full + 24], outputRange: [0.6, 0.86, 1.08, 1.08] }) },
          ],
        }}>{children}</View>
      </View>
    );
  };

  // Work's own mark: its state's dot and, while something needs you or runs, the count; with nothing to count the dot alone.
  const count = () => {
    const state = tray().state;
    return (state.kind === "needs" || state.kind === "running") && state.count ? String(state.count) : "";
  };

  function Page(props: { children: JSX.Element }) {
    return (
      <View class="flex-1 bg-accent">
        {/* Uncovered by the page as it moves: Work at the left (a finger moving right), the cat's page at the right. */}
        <If when={pulling()}><View testID="side-pull-marks" class="absolute inset-0" accessibilityElementsHidden importantForAccessibility="no-hide-descendants" style={{ pointerEvents: "none" }}>
          {/* The cat, still: the header's cat is the one pet that plays its clips. */}
          {/* While it lies on the message box (the Feed is on) the computer's own mark stands here: never a second cat. */}
          {mark("left", MARK, -16, <If when={feedOn()} else={<PetSprite state={() => "idle"} size={MARK} mode="still" />}><View class="size-11 items-center justify-center rounded-full border border-border bg-card"><Icon name="desktop" size={22} /></View></If>)}
          {mark("right", WORK_MARK, 16, <View class="h-9 min-w-[40px] flex-row items-center justify-center gap-1.5 rounded-full border border-border bg-card px-3">
            {/* A quiet state has no dot of its own: the mark is then the calm one (the "all quiet" ring), never blank. */}
            <StateDotMark dot={tray().state.dot ?? "ring"} />
            <If when={count()}><Text class="text-sub font-semibold">{count()}</Text></If>
          </View>)}
        </View></If>
        <View testID="side-pull-page" class="flex-1 bg-background" style={{ transform: [{ translateX: offset }] }}>{props.children}</View>
      </View>
    );
  }

  return { Thread, Page };
}
