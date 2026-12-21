import { createMotion, Text, View } from "nsh";
import { Button } from "nsh/base";
import { motion } from "../../core/motion/tokens";
import { curve } from "./moves";

/**
 * A toast (SPEC §11 Toast, §16.3): an ink pill, text in canvas 15/600, that rises 8 pt with its fade over `dur.base`.
 * The place that shows it lays it out (88 above the bottom) and takes it away after `motion.toast`. With `action`, it
 * is a snackbar: one move after the words (Undo), in bold canvas, the pill as tall as a finger.
 */
export function Toast(props: { text: string; testID?: string; onPress?: () => void; action?: { label: string; onPress: () => void; testID?: string; accessibilityLabel?: string } }) {
  const rise = createMotion({ enter: { keyframes: { opacity: [0, 1], translateY: [8, 0] }, duration: motion.dur.base, easing: curve("enter") } });
  return (
    <View testID={props.testID} onPress={props.onPress} accessibilityLiveRegion="polite" class={props.action ? "min-h-[44px] max-w-full flex-row items-center gap-1 rounded-full bg-foreground pl-4 pr-1.5" : "rounded-full bg-foreground px-4 py-2.5"} style={rise.style}>
      <Text class={`${props.action ? "min-w-0 shrink py-2.5" : ""} text-sub font-semibold text-background`} style={props.action ? { numberOfLines: 1 } : undefined}>{props.text}</Text>
      <If when={props.action}>{(action) => (
        <Button testID={action().testID} accessibilityLabel={action().accessibilityLabel ?? action().label} onPress={action().onPress} hitSlop={6}
          class="h-[36px] items-center justify-center rounded-full px-3 active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">
          <Text class="text-sub font-bold text-background">{action().label}</Text>
        </Button>
      )}</If>
    </View>
  );
}
