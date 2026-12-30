import { cleanup, context, signal, View, type JSX, type ViewRef } from "nsh";
import { nearestBox } from "../../../core/chat/holdLayout";

/** Whether text here is selected by the system (a mouse, Select text) or a hold is the piece's. */
export const TextSelects = context<() => boolean>(() => true);

interface Block {
  node: ViewRef | null;
}

/**
 * The blocks of one held piece (owner 12-30): Select text takes the one the finger was on. NSH selects all of the
 * outermost selectable view and nothing less (no range, no point), so while that is made every other text of the piece
 * stands out of it (`alone`); once made they take part again, and the handles are drawn into them.
 */
export function createSelectBlocks(choosing: () => boolean) {
  const drawn = new Set<Block>();
  const taken = signal<Block | null>(null);
  const alone = signal(false);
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
    /** The selection is made: the rest of the piece takes part again. */
    widen: () => alone.set(false),
    reset: () => {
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
