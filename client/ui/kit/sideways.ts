import { cleanup, type ViewRef } from "nsh";

/**
 * What scrolls sideways itself in a thread (a code block, a reply with a table): a page's sideways swipe
 * (ui/home/SidePull.tsx) leaves a drag that begins on one, even where it has nothing left to scroll that way. NSH hands
 * a drag a nested scroller cannot scroll to the pan around it, and every code block and table rests at its start, so a
 * drag to the right on one would otherwise open what the swipe opens.
 *
 * No touch listener marks them (a view that hears touches takes a long press, and the text's own selection must keep
 * it): each registers its view while it is on screen, and the swipe measures them where its pan begins.
 */
const scrollers = new Map<ViewRef, () => boolean>();

/** A sideways scroller's `ref`, kept while its component lives; `when`: while it scrolls sideways (a reply once it holds a table). */
export function sidewaysScroller(when: () => boolean = () => true): (node: ViewRef) => void {
  let mine: ViewRef | null = null;
  cleanup(() => {
    if (mine) scrollers.delete(mine);
  });
  return (node) => {
    if (mine) scrollers.delete(mine);
    mine = node;
    if (node) scrollers.set(node, when);
  };
}

/** Whether the surface point (`x`, `y`) where a drag began is on a sideways scroller. */
export async function onSidewaysScroller(x: number, y: number): Promise<boolean> {
  const live = [...scrollers].filter(([, when]) => when()).map(([node]) => node);
  const boxes = await Promise.all(live.map((node) => node.measure().catch(() => null)));
  return boxes.some((box) => box !== null && x >= box.pagePosition.x && x <= box.pagePosition.x + box.bounds.size.width
    && y >= box.pagePosition.y && y <= box.pagePosition.y + box.bounds.size.height);
}
