import { cleanup, context, signal, untracked, View, type JSX, type ViewRef } from "nsh";
import { nearestBox } from "../../../core/chat/holdLayout";

/** Whether text here is selected by the system (a mouse, Select text) or a hold is the piece's. */
export const TextSelects = context<() => boolean>(() => true);

interface Block {
  node: ViewRef | null;
}

/** What a selection says of itself (`onSelectionChange`). */
interface Heard {
  text: string;
  dragging?: boolean;
  pageBounds?: { origin: { x: number; y: number }; size: { width: number; height: number } };
}

/** How often a dragged end is asked whether it moved, in ms. */
const ASK_MS = 50;

/**
 * The blocks of one held piece (owner 12-30): Select text takes the one the finger was on. NSH selects all of the
 * outermost selectable view and nothing less (no range, no point), so while that is made every other text of the piece
 * stands out of it (`alone`), and takes part again as soon as one of its ends is drawn, which goes on into it.
 *
 * Not before: what NSH 0.12 made of `selectAll` stays all there is, whatever comes back under it, until an end moves. An
 * end drawn away from the block moves no words, so nothing says so by itself; but a selection drawn anew says where its
 * ends are when that is news. So while an end is held the piece's `mark` changes, and words heard again as they were, in
 * the place they were, are an end that moved.
 */
export function createSelectBlocks(choosing: () => boolean) {
  const drawn = new Set<Block>();
  const taken = signal<Block | null>(null);
  const alone = signal(false);
  const asked = signal(0);
  let last: Heard | null = null;
  let asking: ReturnType<typeof setInterval> | null = null;
  const rest = () => {
    if (asking) clearInterval(asking);
    asking = null;
  };
  /** An end of the selection was drawn: the rest of the piece takes part again. */
  const widen = () => {
    rest();
    alone.set(false);
  };
  return {
    /** Select text is on this piece: it draws its blocks as views of their own. */
    choosing,
    /** The block Select text took, while it is on the piece. */
    taken: () => taken(),
    alone: () => alone(),
    add: (block: Block) => {
      drawn.add(block);
      return () => void drawn.delete(block);
    },
    /** Leaves only the block at `at` (in the piece's own points) to be selected, or the nearest; all of them without one. */
    take: async (piece: ViewRef | null, at: { x: number; y: number }) => {
      const all = [...drawn];
      const [frame, ...frames] = await Promise.all([piece?.measure(), ...all.map((block) => block.node?.measure())]);
      if (!frame) return;
      const found = nearestBox(frames.map((one) => (one ? { x: one.pagePosition.x - frame.pagePosition.x, y: one.pagePosition.y - frame.pagePosition.y, ...one.bounds.size } : null)), at);
      taken.set(all[found] ?? null);
      alone.set(found >= 0);
    },
    /** Words of a view of their own, new with each question and when the rest comes back. */
    mark: () => (alone() ? (asked() % 2 ? "," : ".") : ".."),
    /** The selection said something, while there is one. */
    heard: (now: Heard) => {
      const was = last;
      last = now;
      if (!untracked(alone) || !was) return;
      const [a, b] = [was.pageBounds, now.pageBounds];
      const still = a && b && a.origin.x === b.origin.x && a.origin.y === b.origin.y && a.size.width === b.size.width && a.size.height === b.size.height;
      if (now.text !== was.text || (now.dragging && was.dragging && still)) return void setTimeout(widen, 0);
      if (!now.dragging) rest();
      else asking ??= setInterval(() => asked.set(untracked(asked) + 1), ASK_MS);
    },
    reset: () => {
      rest();
      last = null;
      alone.set(false);
      taken.set(null);
    },
  };
}
export type SelectBlocks = ReturnType<typeof createSelectBlocks>;

export const HeldBlocks = context<SelectBlocks | null>(null);

/** Makes a view a block of the held piece around it (none: a view like any other). */
export function selectBlock() {
  const blocks = HeldBlocks();
  const block: Block = { node: null };
  if (blocks) cleanup(blocks.add(block));
  const taken = () => blocks?.taken() === block;
  return {
    ref: (node: ViewRef | null) => {
      block.node = node;
    },
    /** Its texts are selected though the piece's others are not. */
    class: () => (taken() ? "select-text" : ""),
    testID: () => (taken() ? "select-target" : undefined),
  };
}

/** A block in a view of its own; what it draws leaves selection to the piece around it. */
export function SelectBlock(props: { children: JSX.Element; class?: string; style?: { marginTop: number } }) {
  const block = selectBlock();
  return (
    <TextSelects.Provider value={() => false}>
      <View ref={block.ref} testID={block.testID()} class={`${props.class ?? ""} ${block.class()}`} style={props.style}>{props.children}</View>
    </TextSelects.Provider>
  );
}
