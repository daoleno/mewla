import { createMotion, Image, token, untracked, View, type Tokens } from "nsh";
import { ICON_ASSETS } from "./assets";
import { ICON_LIFT, type IconMotion } from "../kit/Icon";

export type IconName = keyof typeof ICON_ASSETS;
export type ColorToken = { [K in keyof Tokens]: Tokens[K] extends string ? K : never }[keyof Tokens];

/**
 * Mewla's one icon vocabulary (glyphs.ts: its own drawings on a 24 grid, stroked at 1.5), as template images tinted with
 * a theme color. Decorative: the control around it carries the label. In a pressable marked `group` it lifts on hover and
 * gives on press, and `motion` turns or breathes it as kit/Icon's does (a template image has no strokes to draw in).
 */
export function Icon(props: { name: IconName; color?: ColorToken; size?: number; class?: string; motion?: Exclude<IconMotion, "draw"> }) {
  const size = props.size ?? 20;
  const image = <Image src={ICON_ASSETS[props.name]} class={`${ICON_LIFT} ${props.class ?? ""}`} style={{ width: size, height: size, tintColor: token(props.color ?? "muted-foreground") }} />;
  const motion = untracked(() => props.motion);
  if (!motion) return image;
  const move = createMotion(
    motion !== "breathe"
      ? { enter: { keyframes: { rotate: [0, 360] }, duration: motion === "spin" ? 2400 : 3200, easing: "linear", iterations: "infinite" } }
      : { enter: { keyframes: { scale: [1, 1.07, 1], opacity: [0.65, 1, 1] }, duration: 400, easing: "easeOut" } },
  );
  return <View style={{ width: size, height: size, ...move.style }}>{image}</View>;
}
