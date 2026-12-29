import { afterLights } from "./strip";

/**
 * The room a one-column header of Mewla for Mac leaves for the traffic lights (DESIGN-MAC.md w-small): the strip's first
 * place after them (core/mac/strip.ts) while they sit in that row (the window under 720, its hidden title bar
 * `lightsRow` high), else none (two panes keep them in the left pane; full screen and the other clients have no such row).
 */
export function lightsLead(wide: boolean, lightsRow: number, zoom = 1): number {
  return !wide && lightsRow > 0 ? afterLights(zoom) : 0;
}
