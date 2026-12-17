import { createAnimatedValue, effect, reduceMotion, signal, Text, View } from "nsh";
import { loops } from "../../core/motion/transitions";

/** The sweep's soft edge: three bands of ink over the words, each narrower than the one under it, so the light is brightest at its middle. */
const BANDS = [{ width: 76, alpha: 0.32 }, { width: 46, alpha: 0.32 }, { width: 18, alpha: 0.36 }];

/** One pass of the light: a little slower than the slow line, so a long wait reads as calm, not busy. */
const SWEEP = 1_800;

/**
 * Words with a light running through them (the "追光" of a chat that is working): the words stay where they are in `muted`
 * ink, and a soft band of `foreground` ink slides over them left to right, then rests a beat. It is the platform's own
 * animation of two values (the band and its counter-move, no JS per frame), stopped when the words leave the screen. The
 * overlay repeats the words, hidden from a screen reader, so the row is exactly as wide and tall as the words alone: nothing
 * moves when the light starts or stops. With reduced motion the words stand still.
 */
export function Shimmer(props: { text: () => string; class?: string; testID?: string; style?: Record<string, unknown> }) {
  const width = signal(0);
  const move = createAnimatedValue(0);
  const back = createAnimatedValue(0);
  const still = () => !loops("slide", reduceMotion());
  const reach = BANDS[0]!.width;
  effect(() => {
    const w = width();
    if (w <= 0 || still()) {
      void move.stop();
      void back.stop();
      return;
    }
    // From just off the left edge to just off the right one; the second value runs the same road backwards, so the
    // words inside a band keep their place on the page while the band moves.
    const options = { duration: SWEEP, easing: "linear" as const, iterations: "infinite" as const };
    move.set(-reach);
    back.set(reach);
    void move.keyframes([-reach, w + reach * 0.2], options);
    void back.keyframes([reach, -(w + reach * 0.2)], options);
    return () => {
      void move.stop();
      void back.stop();
    };
  });
  return (
    <View class="self-start" onLayout={(e) => width.set(Math.ceil(e.bounds.size.width))}>
      <Text testID={props.testID} class={`text-muted-foreground ${props.class ?? ""}`} style={props.style}>{props.text()}</Text>
      <If when={width() > 0 && !still()}>
        <View accessibilityElementsHidden class="absolute inset-0 overflow-hidden" style={{ pointerEvents: "none" }}>
          <Each of={BANDS} key="index">
            {(band) => {
              const inset = (reach - band().width) / 2;
              return (
                <View class="absolute bottom-0 top-0 overflow-hidden" style={{ left: inset, width: band().width, transform: [{ translateX: move }], opacity: band().alpha }}>
                  <Text class={`text-foreground ${props.class ?? ""}`} style={{ ...props.style, position: "absolute", left: -inset, width: width(), transform: [{ translateX: back }] }}>{props.text()}</Text>
                </View>
              );
            }}
          </Each>
        </View>
      </If>
    </View>
  );
}
