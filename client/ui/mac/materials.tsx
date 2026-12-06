import { colorScheme, View } from "nsh";
import { MATERIAL_TINT } from "../../core/mac/materials";

/** The tint over a material: the view's first child, its full size, taking no presses. */
export function MaterialTint(props: { material: keyof typeof MATERIAL_TINT }) {
  return (
    <View testID={`tint-${props.material}`} class="absolute inset-0"
      style={{ pointerEvents: "none", backgroundColor: colorScheme() === "dark" ? MATERIAL_TINT[props.material].dark : MATERIAL_TINT[props.material].light }} />
  );
}
