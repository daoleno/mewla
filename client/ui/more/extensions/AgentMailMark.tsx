import { Canvas, createMotion, effect, Path2D, untracked, View, type Accessor } from "nsh";
import { AGENT_MAIL_PARTS } from "../../../core/extensions/serviceMarkPaths";
import { color } from "../../kit/colors";

const VIEW = 24;
const shapes = new Map<string, Path2D>();
function shape(d: string): Path2D {
  let path = shapes.get(d);
  if (!path) {
    path = new Path2D(d);
    shapes.set(d, path);
  }
  return path;
}

/** One piece in ink, drawn where it sits in the whole mark; `pivot` centres its view there (to the pixel), so it turns about it. */
function Piece(props: { d: string; size: number; pivot?: readonly [number, number]; style?: Record<string, unknown> }) {
  const s = props.size / VIEW;
  const [px, py] = props.pivot ?? [VIEW / 2, VIEW / 2];
  // whole pixels, so the pieces lie on one pixel grid and no seam shows where they meet
  const dx = Math.round(props.size / 2 - px * s);
  const dy = Math.round(props.size / 2 - py * s);
  return (
    <View style={{ position: "absolute", left: -dx, top: -dy, width: props.size, height: props.size, ...props.style }}>
      <Canvas
        style={{ width: props.size, height: props.size }}
        accessibilityElementsHidden
        draw={(cx) => {
          cx.save();
          cx.translate(dx, dy);
          cx.scale(s, s);
          cx.fillStyle = color("ink");
          cx.fill(shape(props.d), "evenodd");
          cx.restore();
        }}
      />
    </View>
  );
}

/**
 * Agent Mail's mark on its own page. When mail comes in (`arrivals` counts up), the cat comes up from below with the
 * letter in its mouth and its ears flick; otherwise it is the still mark. Less motion asked for: it stays still.
 */
export function AgentMailMark(props: { size: number; arrivals: Accessor<number> }) {
  const rise = createMotion({});
  const ears = AGENT_MAIL_PARTS.ears.map(() => createMotion({}));
  const seen = untracked(props.arrivals);
  effect(() => {
    if (props.arrivals() <= seen) return;
    untracked(() => {
      void rise.play({
        keyframes: [{ translateY: props.size, offset: 0 }, { translateY: -props.size * 0.05, offset: 0.72 }, { translateY: 0, offset: 1 }],
        duration: 560,
        easing: "easeOut",
      });
      ears.forEach((ear, i) => {
        const turn = AGENT_MAIL_PARTS.ears[i].turn;
        void ear.play({ keyframes: { rotate: [0, 11 * turn, -4 * turn, 0] }, duration: 380, delay: 480 + i * 60, easing: "easeInOut" });
      });
    });
  });
  return (
    <View testID="agent-mail-mark" accessibilityElementsHidden style={{ width: props.size, height: props.size, overflow: "hidden" }}>
      <View style={{ position: "absolute", left: 0, top: 0, width: props.size, height: props.size, ...rise.style }}>
        <Piece d={AGENT_MAIL_PARTS.face} size={props.size} />
        {AGENT_MAIL_PARTS.ears.map((ear, i) => <Piece d={ear.d} size={props.size} pivot={ear.pivot} style={ears[i].style} />)}
      </View>
    </View>
  );
}
