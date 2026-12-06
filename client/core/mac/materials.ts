/**
 * The tints laid over the Mac's materials (RESULT-DESIGN-PAIRS #2): the material blurs what is behind, the tint gives
 * it the design's colour. Bare, the perch header and the window's left pane read as grey bars.
 */
export const MATERIAL_TINT = {
  /** The perch header (`popover`). */
  popover: { light: "rgba(246,247,249,0.84)", dark: "rgba(28,29,32,0.82)" },
  /** The window's left pane and Settings' sidebar (`sidebar`). */
  sidebar: { light: "rgba(242,243,245,0.72)", dark: "rgba(6,7,8,0.72)" },
} as const;

/** The perch panel's Mac edge (outside, 0.5) and rim (inside, 1), per scheme. */
export const PERCH_EDGE = { light: "rgba(0,0,0,0.12)", dark: "rgba(0,0,0,0.6)" } as const;
export const PERCH_RIM = { light: "rgba(255,255,255,0.7)", dark: "rgba(255,255,255,0.1)" } as const;
