import type { KeyValueStore } from "../platform";

/**
 * Mewla for Mac's zoom (client/DESIGN.md "Scale"): ⌘+, ⌘− and ⌘0 draw every window of the app larger or smaller as a
 * whole, in a browser's steps. The layout gates read the zoomed window, so zoomed in far enough it is the narrower layout.
 */
export const ZOOM_STEPS = [0.8, 0.9, 1, 1.1, 1.25, 1.5, 1.75, 2] as const;

const WINDOW_ZOOM_KEY = "mewla:mac:window_zoom";

/** A stored zoom as one of the steps, the nearest; anything that is no size is 1. */
export function windowZoomOf(value: unknown): number {
  const zoom = typeof value === "string" && value.trim() !== "" ? Number(value) : value;
  if (typeof zoom !== "number" || !Number.isFinite(zoom) || zoom <= 0) return 1;
  return ZOOM_STEPS.reduce((best: number, step) => (Math.abs(step - zoom) < Math.abs(best - zoom) ? step : best), 1);
}

/** The next step up (1) or down (-1), the ends holding; 0 is the actual size. */
export function stepZoom(zoom: number, step: -1 | 0 | 1): number {
  if (step === 0) return 1;
  const next = step > 0 ? ZOOM_STEPS.find((s) => s > zoom) : ZOOM_STEPS.findLast((s) => s < zoom);
  return next ?? zoom;
}

export async function getWindowZoom(storage: KeyValueStore): Promise<number> {
  return windowZoomOf(await storage.getItem(WINDOW_ZOOM_KEY));
}

export async function setWindowZoom(storage: KeyValueStore, zoom: number): Promise<void> {
  await storage.setItem(WINDOW_ZOOM_KEY, String(zoom));
}

type Size = { width: number; height: number };

/**
 * A window of ours that holds a layout of a fixed size (Quick Chat, its run card, the shortcut's offer): its frame is in
 * the screen's points, which the zoom does not change, so it opens the zoom times as large, inside `room` when given.
 */
export function zoomedFrame(size: Size, zoom: number, room?: Size): Size {
  const width = Math.round(size.width * zoom);
  const height = Math.round(size.height * zoom);
  return room ? { width: Math.min(width, room.width), height: Math.min(height, room.height) } : { width, height };
}
