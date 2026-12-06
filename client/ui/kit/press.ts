import { bezier, motion } from "../../core/motion/tokens";

/**
 * The press (soft-final SPEC §16.3): the pressed well or dimming at touch-down (0 ms), the release fading back
 * over `dur.fast` along `ease.exit`. A pressable spreads `PRESS` into its style and passes `PRESSED` as its
 * `activeStyle`: entering the pressed state takes the pressed state's transition (none), leaving it the
 * resting one (CSS's rule, which NSH's state styles follow). Its look stays its `active:` class.
 */
export const PRESS = {
  transitionProperty: "opacity, background-color",
  transitionDuration: motion.dur.fast,
  transitionTimingFunction: bezier("exit"),
} as const;

export const PRESSED = { transitionDuration: 0 } as const;
