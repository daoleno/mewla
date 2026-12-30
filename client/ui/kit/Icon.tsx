import { Canvas, cleanup, createMotion, Path2D, reduceMotion, signal, untracked, View } from "nsh";
import { motion as motionTokens } from "../../core/motion/tokens";
import { color, type ColorName } from "./colors";
import { MEWLA_GLYPHS, type MewlaGlyph } from "./glyphs";

export type IconName = keyof typeof MEWLA_GLYPHS;

/**
 * A glyph's motion (owner 12-16, the Mac icon sheet): small and quick, eased, never a loop but the calm turn of work in
 * flight. `spin` turns once every 2.4 s (Running), `spin-slow` every 3.2 s (an outcome under way); `breathe` swells once as it appears (Waiting);
 * `draw` draws its ring and its tick in (a check that has just come true). Reduced motion holds every one still.
 */
export type IconMotion = "spin" | "spin-slow" | "breathe" | "draw";

/** The glyph's hover and press inside a pressable marked `group`: up 0.5 on hover, 92 % pressed, over 150 ms. */
export const ICON_LIFT = "transition-transform duration-150 group-hover:-translate-y-[0.5px] group-active:scale-[0.92]";

/** What an icon's `motion` plays: both Icon components (kit's strokes, icons' images) turn and breathe alike. */
export function iconMotionSpec(name: Exclude<IconMotion, "draw">): Parameters<typeof createMotion>[0] {
  if (name === "breathe") return { enter: { keyframes: { scale: [1, 1.07, 1], opacity: [0.65, 1, 1] }, duration: motionTokens.icon.breathe, easing: "easeOut" } };
  return { enter: { keyframes: { rotate: [0, 360] }, duration: name === "spin" ? motionTokens.icon.spin : motionTokens.icon.spinSlow, easing: "linear", iterations: "infinite" } };
}


const paths = new Map<string, { strokes: Path2D[]; fills: Path2D[] }>();

function compiled(name: IconName) {
  let glyph = paths.get(name);
  if (!glyph) {
    const source: MewlaGlyph = MEWLA_GLYPHS[name];
    glyph = { strokes: source.strokes.map((d) => new Path2D(d)), fills: (source.fills ?? []).map((d) => new Path2D(d)) };
    paths.set(name, glyph);
  }
  return glyph;
}

/** The tick of `check-circle` and `check`, as drawn in: its two legs on the 24 grid. */
const TICK = { circle: [[8.25, 12.4], [10.75, 14.9], [15.75, 9.4]], plain: [[4.75, 12.75], [9.25, 17.25], [19.25, 6.75]] } as const;

/** 0 → 1 over `ms` from when it is made (eased out), or 1 at once under reduced motion. */
function progress(ms: number) {
  const p = signal(untracked(reduceMotion) ? 1 : 0);
  if (untracked(p) === 1) return p;
  const start = Date.now();
  let timer: ReturnType<typeof setTimeout> | undefined;
  const step = () => {
    const t = Math.min(1, (Date.now() - start) / ms);
    p.set(1 - (1 - t) ** 3);
    if (t < 1) timer = setTimeout(step, 16);
  };
  timer = setTimeout(step, 16);
  cleanup(() => clearTimeout(timer));
  return p;
}

/**
 * Mewla's own glyphs (24 grid, 1.5 stroke, round caps), drawn natively. Decorative: the control around one carries the
 * label. In a pressable marked `group` it lifts on hover and gives on press (`ICON_LIFT`); `motion` moves it.
 */
export function Icon(props: { name: IconName; size?: number; tone?: ColorName; motion?: IconMotion }) {
  const size = () => props.size ?? 20;
  const motion = untracked(() => props.motion);
  const drawing = motion === "draw" && (props.name === "check-circle" || props.name === "check") ? progress(360) : null;
  const canvas = (
    <Canvas
      class={ICON_LIFT}
      style={{ width: size(), height: size() }}
      accessibilityElementsHidden
      draw={(cx) => {
        const ink = color(props.tone ?? "soft");
        const p = drawing ? drawing() : 1;
        cx.save();
        cx.scale(size() / 24, size() / 24);
        cx.lineWidth = 1.5;
        cx.lineCap = "round";
        cx.lineJoin = "round";
        cx.strokeStyle = ink;
        cx.fillStyle = ink;
        if (p < 1) drawIn(cx, props.name === "check-circle", p);
        else {
          const glyph = compiled(props.name);
          for (const path of glyph.strokes) cx.stroke(path);
          for (const path of glyph.fills) cx.fill(path, "evenodd");
        }
        cx.restore();
      }}
    />
  );
  if (motion !== "spin" && motion !== "spin-slow" && motion !== "breathe") return canvas;
  const move = createMotion(iconMotionSpec(motion));
  return <View style={{ width: size(), height: size(), ...move.style }}>{canvas}</View>;
}

/** An icon that turns for as long as what it asks for is under way; paler instead with reduced motion. */
export function TurningIcon(props: { name: IconName; size?: number; tone?: ColorName; turning: () => boolean }) {
  return (
    <If when={props.turning()} else={<Icon name={props.name} size={props.size} tone={props.tone} />}>
      <View testID="turning" style={{ opacity: reduceMotion() ? 0.45 : 1 }}><Icon name={props.name} size={props.size} tone={props.tone} motion="spin" /></View>
    </If>
  );
}

/** What `drawIn` draws with: the Canvas's context, as its `draw` hands it over. */
type Pen = Parameters<NonNullable<Parameters<typeof Canvas>[0]["draw"]>>[0];

/** The ring (a check-circle's) closing from the top, then the tick drawn leg by leg: `p` of the way. */
function drawIn(cx: Pen, ring: boolean, p: number): void {
  const tick = ring ? TICK.circle : TICK.plain;
  const ringShare = ring ? 0.55 : 0;
  if (ring) {
    cx.beginPath();
    cx.arc(12, 12, 8.25, -Math.PI / 2, -Math.PI / 2 + 2 * Math.PI * Math.min(1, p / ringShare));
    cx.stroke();
  }
  const q = ringShare ? Math.max(0, (p - ringShare * 0.75) / (1 - ringShare * 0.75)) : p;
  if (q <= 0) return;
  const legs = [Math.hypot(tick[1][0] - tick[0][0], tick[1][1] - tick[0][1]), Math.hypot(tick[2][0] - tick[1][0], tick[2][1] - tick[1][1])];
  let left = (legs[0] + legs[1]) * Math.min(1, q);
  cx.beginPath();
  cx.moveTo(tick[0][0], tick[0][1]);
  for (let i = 0; i < 2 && left > 0; i += 1) {
    const [a, b] = [tick[i], tick[i + 1]];
    const f = Math.min(1, left / legs[i]);
    cx.lineTo(a[0] + (b[0] - a[0]) * f, a[1] + (b[1] - a[1]) * f);
    left -= legs[i];
  }
  cx.stroke();
}
