import { Canvas, Path2D, View } from "nsh";
import { SYSTEM_MARKS, systemMark } from "../../core/computer/systemMarks";
import { color } from "../kit/colors";
import type { IconName } from "../kit/Icon";
import { LEAD_SLOT, tile, type Lead } from "../kit/RowTile";

const paths = new Map<string, Path2D>();

/**
 * What a computer runs, as its row's lead (owner 12-17): its system's mark at 16 in ink on the neutral tile every other
 * row's glyph stands on (30, radius 9), one colour in both themes, never a brand's own colours.
 */
function SystemTile(props: { mark: string; testID?: string }) {
  const size = 16;
  return (
    <View testID={props.testID} class="items-center justify-center" style={{ width: LEAD_SLOT, height: LEAD_SLOT, borderRadius: 9, backgroundColor: color("tile") }}>
      <Canvas style={{ width: size, height: size }} accessibilityElementsHidden
        draw={(cx) => {
          const mark = SYSTEM_MARKS[props.mark];
          if (!mark) return;
          let path = paths.get(props.mark);
          if (!path) {
            path = new Path2D(mark.d);
            paths.set(props.mark, path);
          }
          cx.save();
          cx.scale(size / 24, size / 24);
          cx.fillStyle = color("ink");
          cx.fill(path);
          cx.restore();
        }} />
    </View>
  );
}

/**
 * A computer's or an app's lead: the mark of what it runs (`os` as GOOS, `distro` a Linux one's os-release ID), or the
 * glyph `fallback` while it has not said (an older Mewla).
 */
export function systemLead(os: string | undefined, distro: string | undefined, fallback: IconName, testID?: string): Lead {
  const mark = systemMark(os, distro);
  return mark ? { kind: "logo", node: <SystemTile mark={mark} testID={testID ?? `system-mark-${mark}`} /> } : tile(fallback);
}
