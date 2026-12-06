import { createMotion, Text, View } from "nsh";
import { motion } from "../../core/motion/tokens";
import { curve } from "./moves";

/**
 * A toast (SPEC §11 Toast, §16.3): an ink pill, text in canvas 15/600, that rises 8 pt with its fade over `dur.base`.
 * The place that shows it lays it out (88 above the bottom) and takes it away after `motion.toast`.
 */
export function Toast(props: { text: string; testID?: string; onPress?: () => void }) {
  const rise = createMotion({ enter: { keyframes: { opacity: [0, 1], translateY: [8, 0] }, duration: motion.dur.base, easing: curve("enter") } });
  return (
    <View testID={props.testID} onPress={props.onPress} accessibilityLiveRegion="polite" class="rounded-full bg-foreground px-4 py-2.5" style={rise.style}>
      <Text class="text-sub font-semibold text-background">{props.text}</Text>
    </View>
  );
}
