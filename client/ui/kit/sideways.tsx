import { cleanup, View, type JSX, type ViewRef } from "nsh";
import type { TextViewTable } from "nsh/base";

/**
 * What scrolls sideways itself in a thread (a code block, a table): a page's sideways swipe
 * (ui/home/SidePull.tsx) leaves a drag that begins on one, even where it has nothing left to scroll that way. NSH hands
 * a drag a nested scroller cannot scroll to the pan around it, and every code block and table rests at its start, so a
 * drag to the right on one would otherwise open what the swipe opens.
 *
 * No touch listener marks them (a view that hears touches takes a long press, and the text's own selection must keep
 * it): each registers its view while it is on screen, and the swipe measures them where its pan begins.
 */
type Scroller = { when: () => boolean; minHeight: number };
const scrollers = new Map<ViewRef, Scroller>();

/** A sideways scroller's `ref`, kept while its component lives; `when`: while it scrolls sideways. */
export function sidewaysScroller(when: () => boolean = () => true, minHeight = 0): (node: ViewRef) => void {
  let mine: ViewRef | null = null;
  cleanup(() => {
    if (mine) scrollers.delete(mine);
  });
  return (node) => {
    if (mine) scrollers.delete(mine);
    mine = node;
    if (node) scrollers.set(node, { when, minHeight });
  };
}

/** Whether the surface point (`x`, `y`) where a drag began is on a sideways scroller. */
export async function onSidewaysScroller(x: number, y: number): Promise<boolean> {
  const live = [...scrollers].filter(([, s]) => s.when());
  const boxes = await Promise.all(live.map(([node, s]) => node.measure().then((box) => (box ? { box, minHeight: s.minHeight } : null), () => null)));
  return boxes.some((m) => m !== null && x >= m.box.pagePosition.x && x <= m.box.pagePosition.x + m.box.bounds.size.width
    && y >= m.box.pagePosition.y && y <= m.box.pagePosition.y + Math.max(m.box.bounds.size.height, m.minHeight));
}

/** A table row's height at most, as `ui/chat/Timeline.tsx` draws its cells (12 above and below, up to two lines of 20). */
const TABLE_ROW_MAX = 64;

/**
 * A table's mark, drawn where the TextView puts the app's actions for a table (`renderTableActions`): at the table's
 * top, as wide as it. The TextView tells no table's height, so the mark counts its rows at their tallest: what it
 * covers past the table's end is a little of the reply under it, where a swipe then does nothing.
 */
export function TableMark(props: { table: TextViewTable }): JSX.Element {
  const rows = (props.table.rows?.length ?? 0) + (props.table.head.length ? 1 : 0);
  const scroller = sidewaysScroller(() => true, rows * TABLE_ROW_MAX);
  return <View testID="table-mark" ref={scroller} class="absolute inset-0" style={{ pointerEvents: "none" }} accessibilityElementsHidden importantForAccessibility="no-hide-descendants" />;
}
