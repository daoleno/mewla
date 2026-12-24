import { keyboardFrame, signal, windowSize, type ViewRef } from "nsh";

/**
 * How far the keyboard reaches over the bottom of a page's view: what a composer or
 * an editor at the bottom of the page rises by. The view's `ref` and `onLayout` are
 * these; the keyboard covers what lies below the page (the tab bar) first.
 */
export function keyboardLift() {
  const below = signal(0);
  let node: ViewRef | null = null;
  const measure = () => {
    void node?.measure().then((m) => {
      if (m) below.set(Math.max(0, windowSize().height - m.pagePosition.y - m.bounds.size.height));
    });
  };
  return {
    ref: (next: ViewRef) => {
      node = next;
    },
    onLayout: measure,
    lift: () => Math.max(0, keyboardFrame().height - below()),
  };
}
