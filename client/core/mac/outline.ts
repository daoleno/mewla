import { zoomedFrame } from "./zoom";

/**
 * The outline Screen in Quick Chat draws round what Brain acts on (DIRECTIONS A · Glance): a blue frame a few points
 * outside the element and a small "Brain" tag on its top left, above the frame when there is room, else inside it.
 * Points from the primary display's top left, as the daemon gives the element's frame and the app places windows.
 */
export interface OutlineFrame {
  /** The window: the frame and its tag. */
  x: number;
  y: number;
  width: number;
  height: number;
  /** Where the frame starts inside the window (under the tag, or 0 with the tag inside). */
  boxTop: number;
}

export const OUTLINE_PAD = 4;
export const OUTLINE_TAG = { width: 46, height: 18 };

/**
 * The outline's window for a target; `top` is the least y a window may start at (under the menu bar). In the screen's
 * points, the tag as large as the windows' zoom draws it (./zoom.ts).
 */
export function outlineFrame(target: { x: number; y: number; width: number; height: number }, top = 0, zoom = 1): OutlineFrame {
  const tag = zoomedFrame(OUTLINE_TAG, zoom);
  const x = Math.round(target.x - OUTLINE_PAD);
  const width = Math.max(Math.round(target.width + 2 * OUTLINE_PAD), tag.width);
  const boxY = Math.round(target.y - OUTLINE_PAD);
  const boxHeight = Math.round(target.height + 2 * OUTLINE_PAD);
  if (boxY - tag.height >= top) {
    return { x, y: boxY - tag.height, width, height: boxHeight + tag.height, boxTop: tag.height };
  }
  return { x, y: boxY, width, height: boxHeight, boxTop: 0 };
}

/** The outline's blue (the system's accent blue), its tag's and the run card's taken steps. */
export const OUTLINE_BLUE = "#0A84FF";
/** The run card's steps not taken yet: grey at a quarter, on either scheme. */
export const OUTLINE_TRACK = "rgba(127,127,127,0.25)";
