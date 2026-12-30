import { cleanup, context, createAnimatedValue, effect, platform, reduceMotion, signal, Text, untracked, View, type JSX, type PressEvent, type ViewProps, type ViewRef } from "nsh";
import type { Box } from "../../../core/chat/holdLayout";
import type { MessageReply, PieceReaction } from "../../../core/timeline/types";
import { motion } from "../../../core/motion/tokens";
import { animateLayout } from "../../kit/moves";
import { touchAt, type HoldLayer, type HoldRow } from "./layer";
import { createSelectBlocks, HeldBlocks, TextSelects } from "./blocks";

export { TextSelects };

/** What the page does with a held piece of its thread (Brain's live chat; every other thread has none, and holds nothing). */
export interface HoldHost {
  /** Reply: the piece becomes the composer's quote, coming from `from` (null: nothing lifted). */
  reply: (to: MessageReply, from: Box | null) => void;
  /** Whether the computer keeps emoji; one from before offers none. */
  takesEmoji: () => boolean;
  /** The person's emoji on a piece, "" for none; `kept`: the one the computer keeps there. */
  emojiOn: (piece: MessageReply, kept: PieceReaction | undefined) => string;
  /** `text`: the whole piece. */
  react: (piece: MessageReply, text: string, emoji: string) => void;
}

/** Words selected with a mouse that run through a piece; `beyond`: into others too, so an answer is about the piece and not about them. */
export interface Picked {
  text: string;
  beyond: boolean;
}

/** A finger rests this long on a piece before it lifts: iMessage's, a little under the system's text selection. */
const HOLD_MS = 360;

/** The long press a control inside a held piece passes on: the innermost view that takes presses gets the finger, so a Work's heading or a card's button would keep it. */
const HoldPress = context<((e: PressEvent) => void) | null>(null);

/** A button inside a piece that can be held: a tap is its own, a hold the piece's. */
export function Tap(props: { testID?: string; label?: string; disabled?: boolean; onPress?: () => void; class?: string; style?: ViewProps["style"]; ref?: (node: ViewRef | null) => void; children: JSX.Element }) {
  const hold = HoldPress();
  return (
    <View ref={props.ref} testID={props.testID} role="button" accessible accessibilityLabel={props.label} accessibilityState={props.disabled ? { disabled: true } : undefined}
      onPress={props.disabled ? undefined : () => props.onPress?.()} onLongPress={hold ?? undefined} delayLongPress={HOLD_MS} class={props.class} style={props.style}>
      {props.children}
    </View>
  );
}

/**
 * One piece of the thread the person can hold (owner 12-28): a Work's part, a paragraph with its list, a result, a message
 * of their own. The finger that held it goes on to the emoji or the menu, so its touches stay with the piece until it
 * lifts: the thread neither scrolls nor turns under it. With a mouse a right click opens the same menu at the pointer.
 */
export function Holdable(props: {
  layer: HoldLayer;
  /** One piece's own name in its thread. */
  id: () => string;
  side: "start" | "end";
  bare?: boolean;
  /** It begins with a Work's heading. */
  headed?: () => boolean;
  /** `picked`: the words selected in it, when only they are meant; `pointer`: a mouse's menu; `beyond`: they run on past it (`Picked`). */
  rows: (picked: string, pointer: boolean, beyond: boolean) => readonly HoldRow[];
  emoji?: { on: () => string; pick: (emoji: string) => void };
  /** Drawn once in the thread and once more on the layer. */
  render: (lifted: boolean) => JSX.Element;
  class?: string;
  onPress?: () => void;
  /** The words selected with a mouse, when a view around it holds the selection. */
  selected?: (piece: Box) => Promise<Picked | null>;
  /** The menu on words selected here (a phone, after Select text), in place of the system's; `picked` are those words now. */
  contextMenu?: (picked: () => string) => ViewProps["contextMenu"];
}) {
  const { layer } = props;
  const touch = !platform.desktop;
  let node: ViewRef | null = null;
  let mine = false;
  // The finger lifted before the piece was measured: it opens as a tap would, with nothing left to slide.
  let lifted = false;
  // The words selected here now.
  let picked = "";
  // Where the finger that opened the menu was, in the piece: Select text takes the block there.
  let pointed = { x: 0, y: 0 };
  // Select all was picked on them: the whole piece is taken next.
  let whole = false;
  const chosen = () => layer.selecting() === props.id();
  const blocks = createSelectBlocks(() => touch && chosen());
  const selects = () => !touch || chosen();
  const request = (box: Box, press: { x: number; y: number }, by: "finger" | "pointer" | "badge", words: string, beyond: boolean) => ({
    id: untracked(props.id),
    box,
    press,
    side: props.side,
    bare: Boolean(props.bare),
    headed: Boolean(untracked(() => props.headed?.())),
    pointer: by === "pointer",
    tapped: by === "badge",
    render: () => <TextSelects.Provider value={() => false}><HoldPress.Provider value={null}>{props.render(true)}</HoldPress.Provider></TextSelects.Provider>,
    rows: untracked(() => props.rows(words, by === "pointer", beyond)),
    // An emoji stands on a whole piece, not on some of its words.
    ...(props.emoji && !words ? { emoji: { on: untracked(props.emoji.on), pick: props.emoji.pick } } : {}),
  });
  const at = async (press: { x: number; y: number }, by: "finger" | "pointer" | "badge") => {
    const frame = await box();
    if (!frame || (by === "finger" && !mine && !lifted)) return;
    const across = by === "pointer" ? await props.selected?.(frame) : null;
    const words = by === "pointer" ? across?.text || picked : "";
    pointed = { x: press.x - frame.x, y: press.y - frame.y };
    layer.open(request(frame, press, by === "finger" && lifted ? "badge" : by, words, Boolean(across?.beyond)));
  };
  const box = async (): Promise<Box | null> => {
    const frame = await node?.measure();
    return frame ? { ...frame.pagePosition, ...frame.bounds.size } : null;
  };
  if (!touch) cleanup(layer.place({ at: box, menu: (press) => void at(press, "pointer") }));
  cleanup(layer.stand(props.id, box));
  const hold = (e: PressEvent) => {
    mine = true;
    lifted = false;
    void at(e.pagePosition, "finger");
  };
  // Select text: the block the finger was on taken first, its ends to draw; once nothing is selected the piece holds again.
  effect(() => {
    if (!touch || !chosen()) return;
    let live = true;
    const all = whole;
    whole = false;
    const timer = setTimeout(() => void (all ? Promise.resolve() : blocks.take(node, pointed)).then(() => {
      if (live) node?.selectAll();
    }), 30);
    cleanup(() => {
      live = false;
      clearTimeout(timer);
      blocks.reset();
    });
  });
  // While a block is taken the system's Select all has nothing more to take, and Android hides it: the app's own takes
  // the whole piece, once the selection there is has gone (Android ends it with any item of the app's).
  const menu = () => props.contextMenu?.(() => picked)?.map((item) => ("role" in item && item.role === "selectAll" ? { label: "Select all", onSelect: () => {
    whole = true;
    node?.clearSelection();
  } } : item));
  const done = (picked: boolean) => {
    if (!mine) return;
    mine = false;
    lifted = picked;
    if (picked) layer.release();
    else layer.lost();
  };
  return (
    <TextSelects.Provider value={selects}>
      <HoldPress.Provider value={touch ? hold : null}>
        <View class={props.class} style={props.side === "end" && props.emoji?.on() ? { marginTop: 10 } : undefined}>
        <View ref={(view) => { node = view; }} testID="holdable" style={{ opacity: layer.lifted() === props.id() ? 0 : 1, transitionProperty: "opacity", transitionDuration: layer.flown() && layer.lifted() !== props.id() ? motion.dur.base : 0 }}
          class={blocks.alone() ? "select-none" : ""} selectable={selects()} contextMenu={touch && selects() ? menu() : undefined}
          onSelectionChange={selects() ? (selection) => {
            const { text } = selection;
            picked = text.trim();
            if (!touch) return;
            if (!text) {
              layer.select(null, untracked(props.id));
              if (whole) setTimeout(() => layer.select(untracked(props.id)), 0);
            } else blocks.heard(selection);
          } : undefined}
          onPress={props.onPress} onLongPress={touch ? (chosen() ? () => {} : hold) : undefined} delayLongPress={HOLD_MS}
          onContextMenu={touch ? undefined : (e) => void at(e.pagePosition, "pointer")}
          onMoveShouldSetResponderCapture={touch ? () => mine : undefined}
          onResponderGrant={touch ? () => mine : undefined}
          onResponderTerminationRequest={touch ? () => !mine : undefined}
          onTouchMove={touch ? (e) => mine && layer.move(touchAt(e)) : undefined}
          onTouchEnd={touch ? () => done(true) : undefined} onTouchCancel={touch ? () => done(false) : undefined}>
          <If when={layer.visited() === props.id()}><View testID="piece-visited" class={`absolute rounded-(--radius-menu) bg-foreground/[0.06] ${props.bare ? "-bottom-1.5 -left-2 -right-2 -top-1.5" : "bottom-0 left-0 right-0 top-0"}`} style={{ pointerEvents: "none" }} /></If>
          <HeldBlocks.Provider value={blocks}>{props.render(false)}</HeldBlocks.Provider>
          {/* What `blocks` asks the selection with. NSH's Android lists a selection's texts again only when one's words change: this one's do. */}
          <If when={touch && chosen()}><Text class="absolute select-none opacity-0" accessibilityElementsHidden importantForAccessibility="no-hide-descendants">{blocks.mark()}</Text></If>
        </View>
        <If when={props.emoji}><EmojiBadge at={props.bare ? (props.headed?.() ? "heading" : "under") : props.side === "end" ? "bubble" : "card"} emoji={props.emoji!.on} onPress={(e) => void at(e.pagePosition, "badge")} /></If>
        </View>
      </HoldPress.Provider>
    </TextSelects.Provider>
  );
}

/** Where the badge sits: on the corner of what has one (a Work's heading, a card: the right; the person's bubble: the left), else under the words. */
const BADGE = {
  heading: { top: -1, right: 10 },
  card: { top: -13, right: 10 },
  bubble: { top: -15, left: -8 },
} as const;

/** The emoji on a piece, popping onto its corner as it is put there; a tap opens the row again. */
function EmojiBadge(props: { emoji: () => string; at: keyof typeof BADGE | "under"; onPress: (e: PressEvent) => void }) {
  const shown = signal(untracked(props.emoji));
  const grown = createAnimatedValue(untracked(shown) ? 1 : 0);
  let first = true;
  let landing: ReturnType<typeof setTimeout> | undefined;
  cleanup(() => clearTimeout(landing));
  effect(() => {
    const now = props.emoji();
    if (first) {
      first = false;
      return;
    }
    untracked(() => {
      if (now === shown()) return;
      animateLayout();
      shown.set(now);
      if (!now) return;
      grown.set(0);
// Once the piece is back in its place: the pop is seen on it.
      clearTimeout(landing);
      landing = setTimeout(() => void (untracked(reduceMotion) ? grown.timing(1, { duration: motion.dur.fast, easing: "linear" }) : grown.spring(1, motion.held.badge)), motion.held.after);
    });
  });
  return (
    <If when={shown()}>
      <View class={props.at === "under" ? "mt-1.5 flex-row" : "absolute"} style={{ ...(props.at === "under" ? {} : BADGE[props.at]), pointerEvents: "box-none" }}>
        <View testID="emoji-badge" role="button" accessible accessibilityLabel={`Your emoji ${shown()}. Change it`} hitSlop={8} onPress={props.onPress}
          class="h-7 min-w-[36px] items-center justify-center rounded-full border border-border bg-sheet-surface px-1.5 shadow-[0_1px_3px_rgb(19_20_22_/_0.12)]" style={{ transform: [{ scale: grown }], transformOrigin: "50% 50%" }}>
          <Text class="text-sub">{shown()}</Text>
        </View>
      </View>
    </If>
  );
}
