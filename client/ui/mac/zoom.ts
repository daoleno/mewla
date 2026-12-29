import { keymap, platform, setUiScale, signal, Storage, untracked } from "nsh";
import { getWindowZoom, setWindowZoom, stepZoom } from "../../core/mac/zoom";

/**
 * How large Mewla for Mac draws its windows (client/DESIGN.md "Scale"): 1, or what ⌘+ and ⌘− set, remembered on this
 * Mac; 1 on every other platform (a browser has its own zoom). NSH draws the whole app at it, every window: lengths stay
 * the app's own, so only what is in the screen's points reads it (a popup's frame, the traffic lights), and the views
 * that draw themselves (the terminal's text, a card's engine).
 */
export const windowZoom = signal(1);

function show(zoom: number): void {
  if (zoom === untracked(windowZoom)) return;
  // In this order, so what follows the zoom already reads the window at it.
  setUiScale(zoom);
  windowZoom.set(zoom);
}

/** Reads the remembered zoom, before the app's first page is drawn (App.tsx `start`). */
export async function loadWindowZoom(): Promise<void> {
  if (platform.os !== "macos") return;
  show(await getWindowZoom(Storage).catch(() => 1));
}

/** The View menu: one step larger (1), smaller (-1), or the actual size (0). */
export function stepWindowZoom(step: -1 | 0 | 1): void {
  const zoom = stepZoom(untracked(windowZoom), step);
  show(zoom);
  void setWindowZoom(Storage, zoom).catch(() => {});
}

/**
 * "⌘+" typed as it is read, with Shift: the menu's item takes only the plain key (⌘=), as macOS shows it. Bound
 * in the app's root, so in every window; it holds over a terminal and Screen too, as the menu's keys do.
 */
export function bindZoomInKey(): void {
  if (platform.os === "macos") keymap.bind("mod+shift+plus", () => stepWindowZoom(1), { when: "always", overFocused: true });
}
