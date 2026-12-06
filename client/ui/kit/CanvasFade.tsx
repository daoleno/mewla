import { View } from "nsh";
import { color, withAlpha } from "./colors";

/**
 * A band in the canvas colour that fades to nothing (craft V01): content scrolling under something that floats
 * (the capsule header) dissolves into the canvas instead of being cut at an edge or showing a
 * card's edge beside it. Not for the chat's jump control: it floats over the thread with no band (owner 12-07). `solid` points of plain canvas first (from `edge`), then `fade` points of gradient. It takes
 * no touches.
 */
export function CanvasFade(props: { edge: "top" | "bottom"; solid?: () => number; fade: number; testID?: string; class?: string }) {
  const canvas = () => color("canvas");
  const toward = props.edge === "top" ? "to bottom" : "to top";
  return (
    <View testID={props.testID} class={`absolute left-0 right-0 ${props.edge === "top" ? "top-0" : "bottom-0"} ${props.class ?? ""}`} style={{ pointerEvents: "none" }}>
      <If when={props.edge === "bottom"}><View style={{ height: props.fade, backgroundImage: `linear-gradient(${toward}, ${canvas()}, ${withAlpha(canvas(), 0)})` }} /></If>
      <View class="bg-background" style={{ height: props.solid?.() ?? 0 }} />
      <If when={props.edge === "top"}><View style={{ height: props.fade, backgroundImage: `linear-gradient(${toward}, ${canvas()}, ${withAlpha(canvas(), 0)})` }} /></If>
    </View>
  );
}
