/**
 * Whether Screen's web view may scroll itself. On Android, NSH's web view swallows every finger move while it may
 * not scroll, so the viewer page would see each drag as a tap where it started: no scroll, no hold-and-drag, no
 * pinch. There it scrolls, and the page's own `touch-action: none` keeps the picture still. Elsewhere it does not.
 */
export function screenWebViewScrolls(os: string): boolean {
  return os === "android";
}
