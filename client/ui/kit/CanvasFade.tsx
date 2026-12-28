import { View } from "nsh";
import { color, withAlpha } from "./colors";

/**
 * A band in the canvas colour at the top of the page that fades to nothing (craft V01): content scrolling under the capsule
 * header dissolves into the canvas instead of being cut at an edge or showing a
 * card's edge beside it. Not for the foot of a chat: the jump control (owner
 * 12-07), the composer and the cat on it (12-25, 12-29) float over the thread with no band. `solid` points of plain canvas first, then `fade` points of gradient. It takes
 * no touches.
 */
export function CanvasFade(props: { solid: () => number; fade: number; testID?: string }) {
  const canvas = () => color("canvas");
  return (
    <View testID={props.testID} class="absolute left-0 right-0 top-0" style={{ pointerEvents: "none" }}>
      <View class="bg-background" style={{ height: props.solid() }} />
      <View style={{ height: props.fade, backgroundImage: `linear-gradient(to bottom, ${canvas()}, ${withAlpha(canvas(), 0)})` }} />
    </View>
  );
}
