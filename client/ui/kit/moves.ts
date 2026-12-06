import { LayoutAnimation, reduceMotion, type Easing } from "nsh";
import { motion, type CurveName } from "../../core/motion/tokens";

/** A motion token's curve as NSH takes it (`createMotion`, `Animated.timing`): `curve("enter")`. */
export function curve(name: CurveName): Easing {
  const [x1, y1, x2, y2] = motion.ease[name];
  return [x1, y1, x2, y2];
}

/**
 * The next commit's change of size or place as SPEC §16.3 moves it (a card into its line, the capsule's two layouts):
 * what changes size moves over `dur.move` along `ease.move`; what leaves fades over `dur.fast` while it does, and
 * what comes fades in as it ends. `arrive: "at once"`: what comes is there at full strength from the first frame (a
 * sent message, SPEC §16.4 Sending), and only what it pushes moves. NSH plays it natively. With reduced motion, a cut.
 */
export function animateLayout(options: { arrive?: "fade" | "at once" } = {}): void {
  if (reduceMotion()) return;
  const [x1, y1, x2, y2] = motion.ease.move;
  LayoutAnimation.configureNext({
    duration: motion.dur.move,
    update: { type: "bezier", bezier: [x1, y1, x2, y2] },
    delete: { type: "linear", property: "opacity", duration: motion.dur.fast },
    ...(options.arrive === "at once" ? {} : { create: { type: "linear", property: "opacity", duration: motion.dur.fast, delay: motion.dur.move - motion.dur.fast } }),
  });
}
