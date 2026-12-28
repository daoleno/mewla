import { Canvas, computed, createMotion, lifecycle, reduceMotion, Text, View, type Signal } from "nsh";
import { motion } from "../../core/motion/tokens";
import { loops } from "../../core/motion/transitions";
import { CAPSULE, CAPSULE_TEXT_MAX } from "../../core/shell/capsule";
import { workMark, type StateDot } from "../../core/tray/model";
import { color } from "../kit/colors";
import { dense } from "../kit/density";
import { Icon } from "../kit/Icon";
import { PRESS, PRESSED } from "../kit/press";
import { catOpen, homeShown, trayOpen } from "../shell/nav";
import { onPhoneLayout, wide } from "../shell/layout";
import { platform } from "nsh";
import { openTraySideways } from "./Tray";
import { tray } from "./state";

/**
 * The state's 8 pt mark: red waits for you, ink runs, a soft ring is on its way or away (SPEC §11 State control).
 * Read in the JSX: a component runs once, so a mark chosen at the top stayed the first state's (a ring while
 * connecting, kept beside "1 running").
 */
export function StateDotMark(props: { dot: StateDot; /** 7 on a Mac's header (RESULT-DESIGN-PAIRS #10); 8 otherwise. */ small?: boolean }) {
  const size = props.small ? "size-[7px]" : "size-2";
  return <><If when={props.dot === "seal"} else={<If when={props.dot === "ink"} else={<If when={props.dot === "ring"} else={<If when={props.dot === "ok"}><View testID="state-dot-ok" class={`${size} rounded-full bg-ok`} /></If>}><View testID="state-dot-ring" class={`${size} rounded-full border-[1.5px] border-muted-foreground`} /></If>}><View testID="state-dot-ink" class={`${size} rounded-full bg-foreground`} /></If>}><View testID="state-dot-seal" class={`${size} rounded-full bg-seal`} /></If></>;
}

function pressState(onPairAgain: () => void, opened: Signal<boolean>, sideways: boolean) {
  if (tray().state.kind === "pair") return onPairAgain();
  // On a phone its page comes in from the right, where this control is (and a finger moving right sends it back).
  if (!opened() && sideways && onPhoneLayout() && !wide() && platform.os !== "web") return openTraySideways();
  opened.set(!opened());
}

/**
 * The header's state control: one pill saying how the computer and its work stand ("All quiet",
 * "3 in progress", "2 need you", "Offline"…). A tap opens or closes the tray; "Pair again" goes
 * straight to pairing. 36 high, its hit area 44.
 */
export function StateControl(props: {
  onPairAgain: () => void;
  /**
   * In a capsule header (SPEC §11): no pill and no chevron, the capsule is its surface; 44 high, 15/600, the
   * dot 7 before the words.
   */
  capsule?: boolean;
  /** The tray it opens: home's (`trayOpen`) unless it has its own (the Mac's perch). */
  opened?: Signal<boolean>;
}) {
  const state = () => tray().state;
  const opened = props.opened ?? trayOpen;
  const press = () => pressState(props.onPairAgain, opened, Boolean(props.capsule && !props.opened));
  // No computer, no state control. Read in the JSX (a component runs once); a computed so the pill is made once.
  const hidden = computed(() => state().kind === "none");
  // Mewla for Mac: the capsule's words 13/600, the dot 7 and 6 before them (RESULT-DESIGN-PAIRS #10).
  const size = dense({ phone: { words: "text-sub", gap: 7, small: false }, window: { words: "text-mac-row", gap: 6, small: true } });
  return <><If when={!hidden()}><View style={PRESS} activeStyle={PRESSED} testID="state-control" role="button" accessible onPress={press} accessibilityLabel={state().words}
      accessibilityHint={state().kind === "pair" ? "Pairs this phone again" : opened() ? "Closes the tray" : "Opens the tray"}
      accessibilityState={{ expanded: state().kind === "pair" ? undefined : opened() }}
      class={props.capsule ? "min-h-[44px] min-w-[44px] shrink-0 justify-center rounded-full active:bg-accent hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring" : "min-h-[44px] shrink justify-center active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring"}>
      <If when={props.capsule} else={<View class="h-[36px] flex-row items-center gap-1.5 rounded-full bg-card pl-[13px] pr-[9px]">
          <StateDotMark dot={state().dot} />
          <Text testID="state-words" class={`text-sub font-semibold line-clamp-1 ${state().ink ? "text-foreground" : "text-muted-foreground"}`}>{state().words}</Text>
          <If when={state().chevron} else={<View class="w-1" />}><Icon name={opened() ? "chevron-up" : "chevron-down"} size={16} tone="faint" /></If>
        </View>}><View class="h-[44px] flex-row items-center justify-center pl-2 pr-2.5" style={{ gap: size.gap }}>
          <StateDotMark dot={state().dot} small={size.small} />
          <Text testID="state-words" maxFontSizeMultiplier={CAPSULE_TEXT_MAX} class={`${size.words} font-semibold ${state().ink ? "text-foreground" : "text-muted-foreground"}`}>
            {state().words}
          </Text>
        </View></If>
    </View></If></>;
}

const WORK = CAPSULE.work;
/** What stands in the middle of the button's target starts this far in. */
const inset = (size: number) => (CAPSULE.control - size) / 2;

/**
 * The phone capsule's Work button (owner 12-28: no words for how things stand): one glyph before ⋯. A thin ring turns
 * round it while something runs, a red badge counts what waits for the person, and it is the bare glyph when neither.
 * A tap opens Work. Only what stops the person is said in words (`StateControl`): offline, connecting, pair again,
 * Brain starting or not starting.
 */
export function WorkControl(props: { onPairAgain: () => void }) {
  const mark = () => workMark(tray().state);
  return <><If when={tray().state.kind !== "none"}><If when={Boolean(mark())} else={<StateControl onPairAgain={props.onPairAgain} capsule />}>
      <View style={{ ...PRESS, width: CAPSULE.control, height: CAPSULE.control }} activeStyle={PRESSED} testID="state-control" role="button" accessible onPress={() => pressState(props.onPairAgain, trayOpen, true)}
        accessibilityLabel={mark()?.label ?? ""} accessibilityHint={trayOpen() ? "Closes the tray" : "Opens the tray"} accessibilityState={{ expanded: trayOpen() }}
        class="shrink-0 items-center justify-center overflow-visible rounded-full active:bg-accent hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring">
        <If when={(mark()?.running ?? 0) > 0}><RunningRing /></If>
        <Icon name="list" size={WORK.glyph} tone="ink" />
        {/* Its edge is a surface of its own, not a border: under a border the red shows as a hairline outside it. */}
        <If when={mark()?.badge}>{(badge) => <View testID="work-badge" class="absolute rounded-full bg-sheet-surface" style={{ left: WORK.badge.left - WORK.badge.edge, top: WORK.badge.top - WORK.badge.edge, padding: WORK.badge.edge, pointerEvents: "none" }}>
            <View class="items-center justify-center rounded-full bg-seal" style={{ height: WORK.badge.size, minWidth: WORK.badge.size, paddingHorizontal: WORK.badge.padding }}>
              <Text testID="work-badge-count" maxFontSizeMultiplier={1} class="font-semibold text-seal-foreground" style={{ fontSize: WORK.count.size, lineHeight: WORK.count.line, fontVariant: ["tabular-nums"] }}>{badge()}</Text>
            </View>
          </View>}</If>
      </View>
    </If></If></>;
}

/**
 * Something runs: a quarter of the ring turning slowly on its track. It turns only while it can be seen: with the app
 * behind, a page or the tray over it, or reduced motion, the same part of the ring stands still and nothing ticks.
 */
function RunningRing() {
  const turns = computed(() => loops("slide", reduceMotion()) && lifecycle() === "active" && homeShown() && !trayOpen() && !catOpen());
  return (
    <View testID="work-ring" accessibilityElementsHidden class="absolute" style={{ left: inset(WORK.ring), top: inset(WORK.ring), width: WORK.ring, height: WORK.ring, pointerEvents: "none" }}>
      <If when={turns()} else={<RingArc />}><Turning /></If>
    </View>
  );
}

function Turning() {
  const move = createMotion({ enter: { keyframes: { rotate: [0, 360] }, duration: motion.icon.spin, easing: "linear", iterations: "infinite" } });
  return <View testID="work-ring-turning" style={{ width: WORK.ring, height: WORK.ring, ...move.style }}><RingArc /></View>;
}

/** The track and a quarter of it, which stands still at the bottom left: at the top right the badge would hide it. */
function RingArc() {
  return (
    <Canvas style={{ width: WORK.ring, height: WORK.ring }} draw={(cx, s) => {
      const r = (Math.min(s.width, s.height) - WORK.stroke) / 2;
      cx.lineWidth = WORK.stroke;
      cx.strokeStyle = color("track");
      cx.beginPath();
      cx.arc(s.width / 2, s.height / 2, r, 0, Math.PI * 2);
      cx.stroke();
      cx.strokeStyle = color("ink");
      cx.lineCap = "round";
      cx.beginPath();
      cx.arc(s.width / 2, s.height / 2, r, Math.PI / 2, Math.PI);
      cx.stroke();
    }} />
  );
}
