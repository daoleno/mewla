import { createAnimatedValue, effect, mount, reduceMotion, signal, Text, View } from "nsh";
import { installPlatform } from "../../../core/platform";
import { nshPlatform } from "../../platform";
import { Shimmer } from "../../kit/Shimmer";
import { Spinner } from "../../kit/wait";
import { motion } from "../../../core/motion/tokens";

/**
 * The running turn's "Working" line, six ways (owner 12-17: a plain label is not enough; a sweep of light like Claude's,
 * ChatGPT's and Gemini's). Each variant is drawn with the app's own pieces (type, ink, the kit's ring and shimmer) in a
 * thread's own place: under the person's message, at the reply's left edge. The page stacks all six, one thread snippet each; every variant is exactly
 * a line high (20 pt), so none moves what is above or below it when it starts or stops. For `scripts/variants-frames`.
 */
installPlatform(nshPlatform());

const LABEL = "Working · 1:05";
const EASE = motion.ease.move as unknown as [number, number, number, number];

/** A value that runs through `stops` once per `duration`, for ever, on the platform's own clock. */
function loop(stops: number[], duration: number, easing: "linear" | typeof EASE = EASE) {
  const value = createAnimatedValue(stops[0]!);
  effect(() => {
    if (reduceMotion()) return;
    void value.keyframes(stops, { duration, easing: easing as never, iterations: "infinite" });
    return () => void value.stop();
  });
  return value;
}

/** 1. A light runs through the words. */
const Sweep = () => <Shimmer text={() => LABEL} class="text-sub" style={{ fontVariant: ["tabular-nums"] }} />;

/** 2. A dot breathes beside the words, which stand still. */
function Breath() {
  const o = loop([0.25, 1, 0.25], 1_600);
  return (
    <View class="flex-row items-center gap-2">
      <View class="size-2 rounded-full bg-foreground" style={{ opacity: o }} />
      <Text class="text-sub text-muted-foreground" style={{ fontVariant: ["tabular-nums"] }}>{LABEL}</Text>
    </View>
  );
}

/** 3. Three dots wave one after the other, the time behind them. */
function Wave() {
  const base = [0.25, 0.25, 1, 0.25, 0.25, 0.25];
  const dots = [0, 1, 2].map((k) => {
    const turned = base.map((_, i) => base[(i + 6 - 2 * k) % 6]!);
    return loop([...turned, turned[0]!], 1_200, "linear");
  });
  return (
    <View class="flex-row items-center gap-2">
      <View class="flex-row items-center gap-1">{dots.map((o) => <View class="size-[6px] rounded-full bg-foreground" style={{ opacity: o }} />)}</View>
      <Text class="text-sub text-muted-foreground" style={{ fontVariant: ["tabular-nums"] }}>1:05</Text>
    </View>
  );
}

/** 4. The app's own ring (the one every wait uses) beside the words. */
const Ring = () => (
  <View class="flex-row items-center gap-2">
    <Spinner size={14} tone="soft" label="Working" />
    <Text class="text-sub text-muted-foreground" style={{ fontVariant: ["tabular-nums"] }}>{LABEL}</Text>
  </View>
);

/** 5. A hairline under the words carries a short bar from end to end (the slow line's way). */
function Hairline() {
  const width = signal(0);
  const x = createAnimatedValue(0);
  effect(() => {
    const w = width();
    if (w <= 0 || reduceMotion()) return;
    x.set(-w * 0.34);
    void x.keyframes([-w * 0.34, w], { duration: 1_600, easing: EASE as never, iterations: "infinite" });
    return () => void x.stop();
  });
  return (
    <View class="self-start" onLayout={(e) => width.set(e.bounds.size.width)}>
      <Text class="text-sub text-muted-foreground" style={{ fontVariant: ["tabular-nums"] }}>{LABEL}</Text>
      <View class="absolute bottom-0 left-0 right-0 h-[2px] overflow-hidden rounded-sm bg-foreground/10">
        <View class="absolute bottom-0 top-0 rounded-sm bg-muted-foreground" style={{ left: 0, width: "34%", transform: [{ translateX: x }] }} />
      </View>
    </View>
  );
}

/** 6. The words themselves breathe, from half ink to full. */
function Glow() {
  const o = loop([0.4, 1, 0.4], 1_800);
  return <Text class="text-sub text-muted-foreground" style={{ opacity: o, fontVariant: ["tabular-nums"] }}>{LABEL}</Text>;
}

const VARIANTS = [Sweep, Breath, Wave, Ring, Hairline, Glow];

mount(() => (
  <View testID="variants-page" class="flex-1 justify-center gap-5 bg-background px-4">
    {VARIANTS.map((Variant, index) => (
      <View testID={`variant-${index + 1}`} class="gap-3">
        <View class="max-w-[80%] self-end rounded-[22px] bg-card px-4 py-3"><Text class="text-message text-foreground">Can you look at why the nightly import is slow?</Text></View>
        <View class="h-[20px] justify-center px-4"><Variant /></View>
      </View>
    ))}
  </View>
));
