import { cleanup, effect, Image, type ImageAsset, keyboardFrame, lifecycle, reduceMotion, signal, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { feedNew } from "../../core/feed/feed";
import { bezier, motion } from "../../core/motion/tokens";
import { LYING, LYING_CANVAS, LYING_LOOPS, LYING_TIMES, LYING_WAYS, lyingEnd, type LyingLoop, lyingMs, type LyingPose, lyingPose, type LyingWay, lyingWays } from "../../core/pets/lying";
import { feed, openFeed } from "../feed/state";
import { PRESSED } from "../kit/press";
import { scrolling } from "../pets/hold";
import { LYING_ART } from "../pets/lying";
import { pet } from "../pets/pets";
import { sheetsOpen } from "../shell/AppSheet";
import { catOpen, homeShown, trayOpen } from "../shell/nav";
import { catNow } from "./Cat";

/**
 * Brain's cat lying on the edge of the message box (Labs, Feed; client/DESIGN.md "The cat on the box"). It is the header's
 * cat, which is not there then. It stands in a row of its own height at the top of the dock, so the thread ends above it and
 * it goes up with whatever is on the box. Nothing stands behind it: only its drawing covers what is read. A tap opens the Feed, whatever it does; something new there it has fetched itself.
 */
export function BoxCat(props: {
  /** Brain asks something here. */
  asks: () => boolean;
  /** Words in the box, or the keyboard up. */
  typing: () => boolean;
  /** The person reads back in the thread. */
  reading: () => boolean;
}) {
  const asking = () => props.asks() || catNow() === "attention";
  /** It has patted the edge for what Brain asks now. */
  const patted = signal(false);
  effect(() => {
    if (!asking()) patted.set(false);
  });
  const news = () => Boolean(feedNew(feed()));
  const pose = () => lyingPose({ state: catNow(), asks: props.asks(), patted: patted(), typing: props.typing(), reading: props.reading(), news: news() });
  const width = LYING_CANVAS.right - LYING_CANVAS.left;
  return (
    <View testID="box-cat-row" class="w-full flex-row items-end justify-end" style={{ height: LYING.target, marginTop: LYING.height - LYING.target, zIndex: 1, overflow: "visible", pointerEvents: "box-none", paddingRight: LYING.end }}>
      {/* Pressed it gives on the edge it lies on, in the first frame. */}
      <Button testID="box-cat" accessibilityLabel={news() ? "Feed, something new" : "Feed"} onPress={() => openFeed()}
        style={{ width, height: LYING.target, overflow: "visible", transformOrigin: "50% 100%", transitionProperty: "opacity, transform", transitionDuration: motion.dur.fast, transitionTimingFunction: bezier("exit") }}
        activeStyle={{ ...PRESSED, ...(reduceMotion() ? { opacity: 0.7 } : { transform: [{ scaleX: 1.03 }, { scaleY: 0.94 }] }) }}
        class="rounded-2xl focus-visible:ring-2 focus-visible:ring-ring">
        <View class="absolute" style={{ left: -LYING_CANVAS.left, top: LYING.target - LYING_CANVAS.edge, width: LYING_CANVAS.width, height: LYING_CANVAS.height, pointerEvents: "none", opacity: catNow() === "offline" ? 0.5 : 1 }}>
          <LyingSprite pose={pose} patted={() => patted.set(true)} />
        </View>
      </Button>
    </View>
  );
}

/** A clip has begun once its picture is there; one that never says so counts as begun after this. */
const LOADS_MS = 400;
/** What arrives while a thread scrolls, Android draws late and fades in, after it has said it is there. */
const STILL_COMES_MS = 500;
/** How long a still cat that asks is looked at. */
const ASKS_MS = 1500;

/** A picture and what it is. What was there stays under it until it is, so nothing blinks between two. */
interface Shown {
  key: number;
  src: ImageAsset;
  name: string;
}

/**
 * The cat's pictures. From one pose to another it takes the drawn ways, each to its end; then it breathes, pats the edge or holds
 * the last picture. Without motion (reduced motion, the app or the page away, the keyboard up, anything over the page) it is the
 * pose's still, and no clip is loaded.
 */
function LyingSprite(props: { pose: () => LyingPose; patted: () => void }) {
  let key = 0;
  const shown = signal<Shown[]>([]);
  let at = untracked(props.pose);
  let wearing = untracked(pet).id;
  let playing: "still" | "way" | "loop" | "held" = "still";
  let timer: ReturnType<typeof setTimeout> | null = null;
  let begun: (() => void) | null = null;
  const stop = () => {
    if (timer) clearTimeout(timer);
    timer = null;
    begun = null;
  };
  cleanup(stop);

  const show = (name: string, src: ImageAsset, there: (alone: () => void) => void) => {
    stop();
    const next = { key: ++key, src, name };
    shown.set([...untracked(shown).slice(-2), next]);
    begun = () => {
      stop();
      there(() => shown.set([next]));
    };
    timer = setTimeout(begun, LOADS_MS);
  };
  const play = (name: LyingWay | LyingLoop, ms: number, then?: () => void) =>
    show(name, LYING_ART[wearing]!.clips[name], (alone) => {
      alone();
      if (then) timer = setTimeout(then, ms);
    });
  const still = () => {
    playing = "still";
    show(`${at}-still`, LYING_ART[wearing]!.stills[at], (alone) => {
      timer = setTimeout(() => {
        alone();
        // Without motion its raised paw is the pat, for as long, where the person sees it.
        if (at === "ask" && lifecycle() === "active" && homeShown()) timer = setTimeout(props.patted, ASKS_MS);
      }, STILL_COMES_MS);
    });
  };
  const settle = () => {
    playing = "held";
    if (!(LYING_LOOPS as readonly string[]).includes(at) || untracked(scrolling)) return;
    const loop = at as LyingLoop;
    playing = "loop";
    play(loop, lyingMs(wearing, loop) * LYING_TIMES[loop], LYING_TIMES[loop] === Infinity ? undefined : () => (at === "ask" ? patted() : still()));
  };
  /** It patted: it reads on when there is something to read, else it goes on looking up. */
  const patted = () => {
    props.patted();
    if (untracked(props.pose) === "ask") still();
  };
  const go = () => {
    // The thread began to move under the way before: this one waits until it is quiet, and the last picture stands.
    const way = untracked(scrolling) ? undefined : lyingWays(at, untracked(props.pose))[0];
    if (!way) return settle();
    playing = "way";
    play(way, lyingMs(wearing, way), () => {
      at = lyingEnd(way);
      go();
    });
  };

  const live = () => !reduceMotion() && lifecycle() === "active" && homeShown() && keyboardFrame().height === 0 && !trayOpen() && !catOpen() && sheetsOpen() === 0;
  let was = false;
  still();
  effect(() => {
    const want = props.pose();
    const on = live();
    const id = pet().id;
    const held = scrolling();
    untracked(() => {
      const changed = id !== wearing;
      wearing = id;
      const back = on && !was;
      was = on;
      if (!on) {
        if (changed || want !== at || playing !== "still") {
          at = want;
          still();
        }
        return;
      }
      if (back) for (const clip of [...LYING_WAYS, ...LYING_LOOPS]) void Image.prefetch(LYING_ART[id]!.clips[clip]).catch(() => {});
      if (changed) {
        at = want;
        return settleOr(still);
      }
      if (playing === "way") return;
      if (held) {
        // No clip begins then: the cat gets up or sinks once the thread is quiet.
        if (playing === "loop") still();
      } else if (want !== at) go();
      else if (back || (at === "work" && playing !== "loop")) settleOr(still);
    });
  });
  /** Breathes where the pose does, else shows its still. */
  function settleOr(other: () => void) {
    settle();
    if (playing !== "loop") other();
  }

  return (
    <Each of={shown()} key={(one) => one.key}>
      {(one) => <Image testID={`box-cat-${one().name}`} src={one().src} fadeDuration={0} onLoad={() => one().key === key && begun?.()} accessibilityElementsHidden class="absolute"
        style={{ left: 0, top: 0, width: LYING_CANVAS.width, height: LYING_CANVAS.height }} />}
    </Each>
  );
}
