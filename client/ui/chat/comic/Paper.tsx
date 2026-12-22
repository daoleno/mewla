import { Canvas, cleanup, effect, lifecycle, reduceMotion, signal, Text, untracked, View } from "nsh";
import { PANELS, part, penAt, SHEET, STROKES, thinkingAt, type Point } from "../../../core/comics/paper";
import { PetSprite } from "../../pets/PetSprite";
import type { Pet } from "../../pets/pets";
import { sinceSeen } from "./state";

/** The comic's paper, its pencil and its red crayon: a drawing's own colours, the same in light and dark. */
export const PAPER = "#FBF3E2";
export const PENCIL = "#3E2018";
/** The paper laid thin over a picture while a line of it is redrawn. */
export const WASH = "rgb(251 243 226 / 0.62)";
/** A panel's cover lifting. */
export const LIFT = { transitionProperty: "opacity", transitionDuration: 420 } as const;
const CRAYON = "#D63C2F";

type Pen = Parameters<NonNullable<Parameters<typeof Canvas>[0]["draw"]>>[0];

/** Frames a second: a hand's pace, a quarter of the screen's. */
const TICK_MS = 66;

/** Seconds since this page was first seen so, moving only while someone can see it move. */
function clock(key: () => string): () => number {
  const now = signal(sinceSeen(untracked(key)));
  effect(() => {
    const k = key();
    now.set(sinceSeen(k));
    if (reduceMotion() || lifecycle() !== "active") return;
    const timer = setInterval(() => now.set(sinceSeen(k)), TICK_MS);
    cleanup(() => clearInterval(timer));
  });
  return now;
}

function line(cx: Pen, points: readonly Point[]): void {
  cx.beginPath();
  points.forEach(([x, y], i) => (i ? cx.lineTo(x, y) : cx.moveTo(x, y)));
  cx.stroke();
}

function shape(cx: Pen, points: readonly Point[], fill: string): void {
  cx.beginPath();
  points.forEach(([x, y], i) => (i ? cx.lineTo(x, y) : cx.moveTo(x, y)));
  cx.closePath();
  cx.fillStyle = fill;
  cx.fill();
  cx.stroke();
}

/** The crayon with its tip at (x, y), leaning right. */
function crayon(cx: Pen, x: number, y: number): void {
  cx.save();
  cx.translate(x, y);
  cx.globalAlpha = 1;
  cx.lineWidth = 0.7;
  cx.strokeStyle = PENCIL;
  shape(cx, [[0, 0], [0.9, -4], [3.4, -1.6]], CRAYON);
  shape(cx, [[0.9, -4], [11, -14.5], [13.6, -12], [3.4, -1.6]], CRAYON);
  line(cx, [[3, -6.2], [5.6, -3.8]]);
  line(cx, [[9.4, -12.8], [12, -10.4]]);
  cx.restore();
}

/** A crumpled slip lying at (x, y). */
function ball(cx: Pen, [x, y]: Point, size = 1): void {
  const at = (px: number, py: number): Point => [x + px * size, y + py * size];
  shape(cx, [at(-4, -2), at(-1.5, -5), at(2, -4.4), at(4.6, -1.4), at(3.8, 2.6), at(0.4, 4.6), at(-3.4, 3.4), at(-5, 0.6)], "#FFFFFF");
  line(cx, [at(-1.5, -5), at(-0.6, -1.2), at(-4, -2)]);
  line(cx, [at(-0.6, -1.2), at(4.6, -1.4)]);
  line(cx, [at(-0.6, -1.2), at(-1.2, 2.6), at(0.4, 4.6)]);
}

function Sheet(props: { draw: (cx: Pen) => void }) {
  return (
    <Canvas class="absolute inset-0" accessibilityElementsHidden draw={(cx, size) => {
      cx.save();
      cx.scale(size.width / SHEET.width, size.height / SHEET.height);
      cx.lineCap = "round";
      cx.lineJoin = "round";
      cx.strokeStyle = PENCIL;
      props.draw(cx);
      cx.restore();
    }} />
  );
}

/** The words of a slip: three lines of a scribble, `written` of the way. */
const SCRIBBLE: readonly (readonly Point[])[] = [0, 1, 2].map((row) => Array.from({ length: row === 2 ? 14 : 24 }, (_, i) => [27 + i * 2, 40 + row * 8 + Math.sin(i * 1.7 + row * 2) * 1.6 + Math.sin(i * 0.6) * 0.8] as const));
const CROSS: readonly (readonly Point[])[] = [[[24, 60], [40, 48], [56, 52], [76, 36]], [[25, 38], [44, 50], [60, 49], [77, 61]]];

/**
 * The agent thinking of an ending: one goes on a slip, is crossed out, crumpled and dropped by the cat. Nothing on the
 * slips is a word: what it really threw away shows once the script is there (`Drawing`).
 */
export function Thinking(props: { id: () => string; pet: () => Pet }) {
  const now = clock(() => `${props.id()}/thinking`);
  return (
    <View testID="comic-thinking" class="absolute inset-0" accessible accessibilityLabel={`${props.pet().name} is thinking`}>
      <Sheet draw={(cx) => {
        const t = reduceMotion() ? { ...thinkingAt(3.6), crossed: 0 } : thinkingAt(now());
        cx.lineWidth = 0.6;
        for (const at of t.pile) ball(cx, at);
        if (t.falling >= 1) return;
        if (t.falling > 0) {
          const y = 48 + (t.land[1] - 48) * t.falling * t.falling;
          return ball(cx, [50 + (t.land[0] - 50) * t.falling, y], 1.5 - t.falling * 0.5);
        }
        shape(cx, [[18, 31], [82, 28], [83, 66], [19, 69]], "#FFFFFF");
        cx.lineWidth = 0.9;
        cx.globalAlpha = 0.6;
        SCRIBBLE.forEach((words, i) => {
          const share = t.written * 3 - i;
          if (share > 0) line(cx, part(words, share));
        });
        cx.globalAlpha = 1;
        cx.strokeStyle = CRAYON;
        cx.lineWidth = 1.5;
        CROSS.forEach((stroke, i) => {
          const share = t.crossed * 2 - i;
          if (share > 0) line(cx, part(stroke, share));
        });
      }} />
      <View class="absolute bottom-[14%] left-0 right-0 items-center"><PetSprite state={() => "working"} pet={props.pet} size={104} /></View>
    </View>
  );
}

/** How long each ending it threw away is shown, crossed out, before the pencil starts. */
const CROSSED_S = 1.5;

/** The agent drawing: first what it crossed out, then frames, then line after line, the cat beside its pen. */
export function Drawing(props: { id: () => string; pet: () => Pet; width: number; crossed?: () => string[] }) {
  const now = clock(() => `${props.id()}/drawing`);
  const crossed = () => (reduceMotion() ? [] : props.crossed?.() ?? []);
  const slip = () => crossed()[Math.floor(now() / CROSSED_S)];
  // With no motion it is a sheet already begun.
  const time = () => (reduceMotion() ? 24 : now() - crossed().length * CROSSED_S);
  // One unit of the sheet in points.
  const unit = props.width / SHEET.width;
  const place = () => PANELS[penAt(time()).panel]!;
  return (
    <View testID="comic-drawing" class="absolute inset-0" accessible accessibilityLabel={`${props.pet().name} is drawing`}>
      <Sheet draw={(cx) => {
        const at = time();
        if (at < 0) return;
        for (const stroke of STROKES) {
          if (stroke.start > at) break;
          cx.lineWidth = stroke.width;
          cx.globalAlpha = stroke.alpha;
          line(cx, part(stroke.points, (at - stroke.start) / stroke.lasts));
        }
        const { tip } = penAt(at);
        crayon(cx, tip[0], tip[1]);
      }} />
      <If when={slip()} else={
        <View class="absolute left-0 top-0" style={{ transform: [{ translateX: (place()[0] + 13) * unit }, { translateY: (place()[1] + 28) * unit }], transitionProperty: "transform", transitionDuration: 500 }}>
          <PetSprite state={() => "working"} pet={props.pet} size={64} />
        </View>
      }>
        <View class="absolute left-[14%] right-[14%] top-[26%] min-h-[92px] justify-center bg-white px-4 py-3" style={{ transform: [{ rotate: "-2deg" }], borderWidth: 1, borderColor: PENCIL }}>
          <Text testID="comic-crossed" class="text-center text-sub line-clamp-3" style={{ color: PENCIL, textDecorationLine: "line-through", textDecorationColor: CRAYON }}>{slip() ?? ""}</Text>
        </View>
        <View class="absolute bottom-[14%] left-0 right-0 items-center"><PetSprite state={() => "working"} pet={props.pet} size={104} /></View>
      </If>
    </View>
  );
}

/** The crayon in two pieces: it did not come. */
export function BrokenCrayon() {
  return (
    <Canvas style={{ width: 116, height: 58 }} accessibilityElementsHidden draw={(cx, size) => {
      cx.save();
      cx.scale(size.width / 116, size.height / 58);
      cx.lineCap = "round";
      cx.lineJoin = "round";
      cx.lineWidth = 2.2;
      cx.strokeStyle = PENCIL;
      shape(cx, [[8, 34], [46, 20], [51, 32], [13, 46]], CRAYON);
      shape(cx, [[46, 20], [53, 19], [54, 24], [51, 32]], "#FFFFFF");
      shape(cx, [[66, 30], [104, 41], [100, 53], [62, 42], [66, 38], [63, 34]], CRAYON);
      line(cx, [[57, 15], [58, 8]]);
      line(cx, [[64, 17], [68, 12]]);
      cx.restore();
    }} />
  );
}
