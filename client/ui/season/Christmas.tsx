import { Canvas, cleanup, colorScheme, createAnimatedValue, Easing, effect, Image, keyboardFrame, lifecycle, Path2D, reduceMotion, signal, untracked, Video, View, windowSize } from "nsh";
import { BEAT_MS, RIM_GROWS_MS, RIM_HEIGHT, RIM_OVER, RIM_STEPS, SNOW_MS, snowfall, snowRim, snowsAgain, type Flake } from "../../core/season/christmas";
import nap from "../assets/christmas/nap.webp";
import sing from "../assets/christmas/sing.webp";
import singStill from "../assets/christmas/sing-still.webp";
import song from "../assets/christmas/song.m4a";
import { homeShown } from "../shell/nav";
import { christmas } from "./state";

/** The snowfall now falling, by when it began; null while none does. */
const snowing = signal<number | null>(null);
/** When it last began, in this run of the app. */
let lastSnow: number | null = null;

/** Opaque: a flake drawn half through costs the phone a layer of its own each frame. Snow stands out by its shade on the light canvas and by its light on the dark one: near, between, far. */
const FLAKES = {
  light: [{ backgroundColor: "#C1CCD9" }, { backgroundColor: "#CBD6E1" }, { backgroundColor: "#DFE7EF", borderWidth: 0.7, borderColor: "#C2CEDA" }],
  dark: [{ backgroundColor: "#808B98" }, { backgroundColor: "#BBC5CF" }, { backgroundColor: "#EEF2F6" }],
} as const;

/**
 * Snow over the page when it opens (`shown`), once and then again only after a while. Each flake is a small view on one
 * native clock: nothing is drawn again as it falls, no JS runs for it, and all of it is gone when the last one lands.
 */
export function Snowfall(props: { shown: () => boolean }) {
  effect(() => {
    if (!christmas() || reduceMotion() || lifecycle() === "background") return snowing.set(null);
    if (!props.shown() || lifecycle() !== "active" || untracked(snowing) !== null || !snowsAgain(Date.now(), lastSnow)) return;
    // After the page's own first frames.
    const timer = setTimeout(() => {
      lastSnow = Date.now();
      snowing.set(lastSnow);
    }, 500);
    cleanup(() => clearTimeout(timer));
  });
  return <If when={snowing()}><Falling /></If>;
}

function Falling() {
  const { width, height } = untracked(windowSize);
  const time = createAnimatedValue(0);
  const began = untracked(snowing);
  void time.timing(1, { duration: SNOW_MS, easing: Easing.linear, frameRate: 60 }).then(({ finished }) => {
    if (finished && untracked(snowing) === began) snowing.set(null);
  });
  cleanup(() => void time.stop());
  const flake = (f: Flake) => {
    const melt = Math.min(0.03, (f.to - f.from) / 4);
    return (
      <View style={[{
        position: "absolute", left: 0, top: 0, width: f.width, height: f.height,
        borderTopLeftRadius: f.corners[0], borderTopRightRadius: f.corners[1], borderBottomRightRadius: f.corners[2], borderBottomLeftRadius: f.corners[3],
        opacity: time.interpolate({ inputRange: [f.from, f.from + melt, f.to - melt, f.to], outputRange: [0, 1, 1, 0] }),
        transform: [
          { translateX: time.interpolate({ inputRange: f.xs.map((_, i) => f.from + ((f.to - f.from) * i) / (f.xs.length - 1)), outputRange: f.xs }) },
          { translateY: time.interpolate({ inputRange: [f.from, f.to], outputRange: [f.y0, f.y1] }) },
          { rotate: `${f.turn}deg` },
        ],
      }, FLAKES[colorScheme() === "dark" ? "dark" : "light"][f.depth]]} />
    );
  };
  return (
    <View testID="snowfall" class="absolute inset-0 overflow-hidden" style={{ pointerEvents: "none" }} accessibilityElementsHidden importantForAccessibility="no-hide-descendants">
      {snowfall(width, height).map(flake)}
    </View>
  );
}

/** The cat's drawing, and the room kept free for it over the field: its nap's height, or its own while it sits up. */
const CAT = { width: 50, height: 61, nap: 41, right: 26 };
/** The cat has sat up to sing. */
const up = signal(false);
/** A window this short (a small phone with its keyboard up) keeps its lines for the chat: the snow stays, the cat goes. */
const ROOM = 440;
const catSits = () => windowSize().height - keyboardFrame().height >= ROOM;

/** What the composer wears at Christmas (`Composer`'s `trim`), or nothing. */
export function christmasTrim(radius: number) {
  return christmas() ? { ledge: () => (!catSits() ? 4 : up() ? CAT.height : CAT.nap), render: () => <Rim radius={radius} /> } : undefined;
}

function Rim(props: { radius: number }) {
  // It builds up under the first snowfall, then stays.
  let builds = lastSnow === null;
  const step = signal(builds ? 2 : RIM_STEPS);
  effect(() => {
    if (reduceMotion()) return step.set(RIM_STEPS);
    if (!builds || snowing() === null) return;
    builds = false;
    const timer = setInterval(() => {
      step.set(untracked(step) + 1);
      if (untracked(step) >= RIM_STEPS) clearInterval(timer);
    }, RIM_GROWS_MS / RIM_STEPS);
    stopGrowing = () => clearInterval(timer);
  });
  let stopGrowing = () => {};
  cleanup(() => stopGrowing());
  return (
    <>
      <If when={catSits()}><SingingCat /></If>
      <View testID="snow-rim" class="absolute left-0 right-0" style={{ bottom: RIM_OVER - RIM_HEIGHT, height: RIM_HEIGHT, pointerEvents: "none" }}
        accessibilityElementsHidden importantForAccessibility="no-hide-descendants">
        <Canvas class="absolute inset-0" draw={(cx, size) => {
          const dark = colorScheme() === "dark";
          const { body, over, under } = snowRim(size.width, props.radius, step() / RIM_STEPS);
          const fill = cx.createLinearGradient(0, RIM_OVER - 9, 0, RIM_OVER + 10);
          fill.addColorStop(0, dark ? "#F4F7FA" : "#FFFFFF");
          fill.addColorStop(0.5, dark ? "#DEE6EE" : "#F1F5F9");
          fill.addColorStop(1, dark ? "#9FAFC0" : "#C9D6E3");
          const snow = new Path2D(body);
          cx.lineJoin = "round";
          cx.lineCap = "round";
          cx.fillStyle = fill;
          cx.fill(snow);
          // The underside's shade, then the cats' ink, thin: on the light canvas snow is a drawn line first.
          cx.strokeStyle = dark ? "#8495A7" : "#B4C3D2";
          cx.lineWidth = 0.9;
          cx.stroke(new Path2D(under));
          if (!dark) {
            cx.strokeStyle = "#4A586859";
            cx.lineWidth = 0.9;
            cx.stroke(new Path2D(over));
          }
        }} />
      </View>
    </>
  );
}

/**
 * Mewla's cat (p05) asleep on the snow, a red hat on. A tap: it sits up and sings Jingle Bells, bobbing on the beat;
 * another tap, the song's end, another page or the app leaving the screen, and it naps again. The player is made by the
 * tap and goes with the song, so nothing touches the phone's sound before it. The song is `Video`'s, not `AudioPlayer`'s:
 * that one asks for a capability the installed apps' native key does not have (scripts/lib/ota.py).
 */
function SingingCat() {
  // "up" from the tap, "singing" from the first note on.
  const voice = signal<"nap" | "up" | "singing">("nap");
  const hop = createAnimatedValue(0);
  const sway = createAnimatedValue(0);
  let beat: ReturnType<typeof setTimeout> | undefined;
  const rest = () => {
    clearTimeout(beat);
    beat = undefined;
    if (untracked(voice) === "nap") return;
    voice.set("nap");
    hop.set(0);
    sway.set(0);
  };
  cleanup(() => clearTimeout(beat));
  effect(() => {
    if (lifecycle() !== "active" || !homeShown()) untracked(rest);
  });
  effect(() => up.set(voice() !== "nap"));
  cleanup(() => up.set(false));
  /** The first report of where the song is: the bobbing starts on its next bar's beat. */
  const heard = (seconds: number, long: number) => {
    if (beat !== undefined || seconds <= 0 || untracked(voice) !== "up") return;
    const pair = BEAT_MS * 2;
    const wait = pair - ((seconds * 1000) % pair);
    beat = setTimeout(() => {
      voice.set("singing");
      if (untracked(reduceMotion)) return;
      const left = Math.max(1, Math.floor((long * 1000 - seconds * 1000 - wait - 1200) / (pair * 2)));
      void hop.keyframes([0, { offset: 0.42, value: -4.5, easing: Easing.in(Easing.quad) }, 0], { duration: pair, iterations: left * 2, easing: Easing.out(Easing.quad) });
      void sway.keyframes([0, -3.5, 0, 3.5, 0], { duration: pair * 2, iterations: left });
    }, wait);
  };
  return (
    <>
      <View testID="christmas-cat" role="button" accessibilityLabel="Cat" onPress={() => (untracked(voice) === "nap" ? voice.set("up") : rest())}
        class="absolute" style={{ right: CAT.right, bottom: 0, width: CAT.width, height: voice() === "nap" ? CAT.nap : CAT.height }}>
        <View style={{ position: "absolute", left: 0, bottom: 0, pointerEvents: "none", width: CAT.width, height: CAT.height, transformOrigin: "50% 100%", transform: [{ translateY: hop }, { rotate: sway.interpolate({ inputRange: [-10, 10], outputRange: ["-10deg", "10deg"] }) }] }}>
          <Image fadeDuration={0} src={voice() === "nap" ? nap : voice() === "singing" && !reduceMotion() ? sing : singStill} style={{ width: CAT.width, height: CAT.height }} />
        </View>
      </View>
      <If when={voice() !== "nap"}><Video testID="christmas-song" src={song} class="absolute" style={{ width: 1, height: 1, opacity: 0 }} progressUpdateInterval={100}
        onProgress={({ currentTime, duration }) => heard(currentTime, duration)} onEnd={rest} onError={rest} /></If>
    </>
  );
}
