/**
 * Mewla for Mac's top strip (client/DESIGN.md "The strip"): the one bar across the window's top that holds the traffic
 * lights, the pane toggles and each pane's title and actions (owner 12-17, the chrome sheet's "One bar"). Every place in
 * it comes from four numbers on a 4 pt grid, so the panes agree with each other and with the system's own bars (macOS 27
 * Finder: a 52 bar, its controls as far from the window's top as from its side).
 *
 * - `height`: the strip; everything in it is centred on its middle line, and one hairline runs under it.
 * - `well`: a control's square, its hover and press fill and its hit box; the glyph is 16 in it.
 * - `gap`: between two controls of one group; `group`: between two groups (a pane's actions, the window's toggle).
 *
 * Derived, never chosen: a control in a corner sits `(height - well) / 2` from the top and from the side (`stripCorner`);
 * the lights, the system's 14 pt circles 23 apart, sit `(height - 14) / 2` from both (`lightsInset`); the first thing
 * after them starts a corner past the zoom button, rounded up to the grid (`afterLights`). The system draws the lights at
 * their own size at every zoom (./zoom.ts), so in the zoomed window's points they are `zoom` times smaller.
 */
export const STRIP = { height: 52, well: 28, gap: 4, group: 16 } as const;

/** The 4 pt grid. */
export const onGrid = (value: number): number => Math.ceil(value / 4) * 4;

/** The system's traffic lights: 14 pt circles, 23 apart (macOS 26 and 27). */
export const LIGHTS = { size: 14, pitch: 23 } as const;

/** A control in a corner: as far from the window's top as from its side (12). */
export const stripCorner = (): number => (STRIP.height - STRIP.well) / 2;
/** The lights' inset from the window's top and from its left, the title bar's `controlsOffset` (19). */
export const lightsInset = (zoom = 1): number => (STRIP.height - LIGHTS.size / zoom) / 2;
/** Where the zoom button ends (79). */
export const lightsEnd = (zoom = 1): number => lightsInset(zoom) + (2 * LIGHTS.pitch + LIGHTS.size) / zoom;
/** Where the first control (or a row) after the lights starts (92). */
export const afterLights = (zoom = 1): number => onGrid(lightsEnd(zoom) + stripCorner());
