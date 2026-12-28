import { Image, reduceMotion, View } from "nsh";
import { Button } from "nsh/base";
import { feedNew } from "../../core/feed/feed";
import { bezier, motion } from "../../core/motion/tokens";
import { atLaptop } from "../../core/pets/cat";
import { LYING, lyingPose, newsBeside, PAWS_AT } from "../../core/pets/lying";
import { feed, openFeed } from "../feed/state";
import { PRESS, PRESSED } from "../kit/press";
import { NEWS, PAWS } from "../pets/paws";
import { pet } from "../pets/pets";
import { catNow, CatSprite } from "./Cat";

/** Room round the drawing for the clips that rise past it. */
const ROOM = 30;

/**
 * Brain's cat lying on the edge of the message box, paws over it (Labs, Feed; client/DESIGN.md "The cat on the box"). It
 * is the header's cat, which is not there then, in the same states. It stands in a row of its own height at the top of the
 * dock, so the thread ends above it and it goes up with whatever is on the box. A tap opens the Feed, whatever its state;
 * the newspaper beside it, while it sleeps, says that something new is there.
 */
export function BoxCat(props: {
  /** Brain asks something here. */
  asks: () => boolean;
  /** Words in the box, or the keyboard up. */
  typing: () => boolean;
  /** The person reads back in the thread. */
  reading: () => boolean;
  /** What lies on the box has its × at that end. */
  besideClose: () => boolean;
}) {
  const pose = () => lyingPose(atLaptop(catNow()), props.reading());
  const nap = () => pose().size === LYING.nap;
  const news = () => newsBeside({ news: feedNew(feed()), state: catNow(), asks: props.asks(), typing: props.typing(), reading: props.reading() });
  // What hangs below the edge: a sitting cat's feet or its laptop; a lying one's body ends at it.
  const over = () => (pose().paws ? 0 : 8);
  // The paws are the nap's own; under a cat that sits up behind the edge they lie in its middle.
  const paws = () => (LYING.width - LYING.nap) / 2 - (nap() ? 0 : (PAWS_AT[pet().id] ?? 0) * LYING.nap);
  return (
    <View testID="box-cat-row" class="w-full items-end" style={{ height: LYING.height, zIndex: 1, overflow: "visible", pointerEvents: "box-none", paddingHorizontal: props.besideClose() ? LYING.endBesideClose : LYING.end }}>
      <Button testID="box-cat" accessibilityLabel={news() ? "Feed, something new" : "Feed"} onPress={() => openFeed()} style={{ ...PRESS, width: LYING.width, height: LYING.height, overflow: "visible" }} activeStyle={PRESSED}
        class="rounded-2xl focus-visible:ring-2 focus-visible:ring-ring">
        {/* The drawing ends at the edge: what is lower is behind the box. */}
        <View class="absolute overflow-hidden" style={{ left: -ROOM, right: -ROOM, bottom: -over(), height: 120, pointerEvents: "none" }}>
          <View class="absolute" style={{ left: ROOM + (LYING.width - pose().size) / 2, bottom: over(), width: pose().size, height: pose().size,
            transform: [{ translateY: (1 - pose().edge) * pose().size }],
            transitionProperty: "transform", transitionDuration: reduceMotion() ? 0 : motion.dur.base, transitionTimingFunction: bezier("move") }}>
            <Each of={[pose().size]} key={(size) => size}>{(size) => <CatSprite testID="box-cat-sprite" size={size()} state={() => pose().state} />}</Each>
          </View>
        </View>
        <If when={news()}><Image testID="box-cat-news" src={NEWS} accessibilityElementsHidden class="absolute" style={{ width: 27, height: 21, left: -30, bottom: -6, pointerEvents: "none", transform: [{ rotate: "-6deg" }] }} /></If>
        <If when={pose().paws}><Image testID="box-cat-paws" src={PAWS[pet().id]!} accessibilityElementsHidden class="absolute"
          style={{ width: LYING.nap, height: LYING.nap, bottom: -(1 - 0.84) * LYING.nap, left: paws(), pointerEvents: "none", opacity: pose().state === "offline" ? 0.5 : 1 }} /></If>
      </Button>
    </View>
  );
}
