import { createMotion, Easing, Image, reduceMotion, signal, Text, untracked, View } from "nsh";
import type { JSX, MotionFrame } from "nsh";
import { color, withAlpha } from "../kit/colors";
import { Icon, type IconName } from "../kit/Icon";
import { ProgressHalo } from "../kit/ProgressHalo";
import { MarkView } from "../kit/RowTile";
import { fitCover, type Design } from "../../core/feed/cover";
import type { FeedCover } from "../../core/feed/feed";
import { LYING_CANVAS } from "../../core/pets/lying";
import { Cover } from "../feed/Cover";
import { LYING_ART } from "../pets/lying";
import { PetSprite } from "../pets/PetSprite";
import { pet } from "../pets/pets";

/**
 * What's New's pictures: each highlight's feature in use, drawn as a small loop of the app's own parts (a chat card,
 * a Session row, a browser window), so it follows the theme, works offline and weighs nothing. A release names one
 * by `media.scene` (release-notes/<version>.json); a name this app does not know draws its glyph alone (the computer's
 * notes carry no highlights since 0.4.20, so only an app's own notes name its scenes).
 *
 * Every loop rests on its telling frame: with reduced motion nothing moves and that frame is what shows.
 */

/** One loop's length: slow enough to read, short enough to see it twice on a page. */
const LOOP = 3600;
const EASE = Easing.bezier(0.2, 0.8, 0.2, 1);

/** Where a loop is still under reduced motion: past every passing state, on the telling one. */
const TELLING = 0.85;

/** Each channel of `frames` at `offset`, straight between the frames around it. */
function sample(frames: MotionFrame[], offset: number): Record<string, number> {
  const out: Record<string, number> = {};
  const channels = new Set(frames.flatMap((frame) => Object.keys(frame).filter((key) => key !== "offset" && key !== "easing")));
  for (const channel of channels) {
    const points = frames
      .map((frame, index) => ({ at: frame.offset ?? index / Math.max(1, frames.length - 1), value: (frame as Record<string, unknown>)[channel] }))
      .filter((point): point is { at: number; value: number } => typeof point.value === "number");
    let value = points[0]?.value ?? 0;
    for (let i = 0; i < points.length; i += 1) {
      if (points[i].at <= offset) value = points[i].value;
      else {
        const before = points[i - 1];
        if (before) value = before.value + ((points[i].value - before.value) * (offset - before.at)) / (points[i].at - before.at);
        break;
      }
    }
    out[channel] = value;
  }
  return out;
}

/**
 * A loop on a view. With reduced motion it stands still on its telling frame: NSH would land it on its last frame,
 * which for most of these is the blank one before the loop starts again.
 */
function loop(frames: MotionFrame[], duration = LOOP): Record<string, unknown> {
  if (untracked(reduceMotion)) {
    const v = sample(frames, TELLING);
    return {
      opacity: v.opacity ?? 1,
      transform: [{ translateX: v.translateX ?? 0 }, { translateY: v.translateY ?? 0 }, { scale: v.scale ?? 1 }, { rotate: `${v.rotate ?? 0}deg` }],
    };
  }
  return createMotion({ enter: { keyframes: frames, duration, easing: EASE, iterations: "infinite" } }).style as Record<string, unknown>;
}

/** In at `from`, held, out just before the loop starts again; at rest it shows. */
const appear = (from: number, rise = 6): MotionFrame[] => [
  { offset: 0, opacity: 0, translateY: rise },
  { offset: from, opacity: 0, translateY: rise },
  { offset: Math.min(from + 0.1, 0.9), opacity: 1, translateY: 0 },
  { offset: 0.9, opacity: 1, translateY: 0 },
  { offset: 1, opacity: 0, translateY: 0 },
];

/** Shown only between `from` and `to` (a state the loop passes through); at rest hidden. */
const between = (from: number, to: number): MotionFrame[] => [
  { offset: 0, opacity: 0 },
  { offset: from, opacity: 0 },
  { offset: from + 0.06, opacity: 1 },
  { offset: to, opacity: 1 },
  { offset: Math.min(to + 0.06, 1), opacity: 0 },
  { offset: 1, opacity: 0 },
];

/** A press: a ring that swells and fades where the person taps. */
function Press(props: { at: number; style?: Record<string, unknown> }) {
  const style = loop([
    { offset: 0, opacity: 0, scale: 0.6 },
    { offset: props.at, opacity: 0, scale: 0.6 },
    { offset: props.at + 0.04, opacity: 0.9, scale: 1 },
    { offset: props.at + 0.14, opacity: 0, scale: 1.5 },
    { offset: 1, opacity: 0, scale: 1.5 },
  ]);
  return <View class="absolute size-[26px] rounded-full border-2 border-foreground" style={{ ...props.style, ...style, opacity: 0, pointerEvents: "none" }} />;
}

function Line(props: { width: number | string; strong?: boolean }) {
  return <View class={`h-[7px] rounded-full ${props.strong ? "bg-foreground opacity-80" : "bg-track"}`} style={{ width: props.width as number }} />;
}

function Dot(props: { tone?: "ok" | "seal" | "soft" }) {
  const fill = props.tone === "ok" ? "bg-add" : props.tone === "seal" ? "bg-seal" : "bg-faint";
  return <View class={`size-[7px] rounded-full ${fill}`} />;
}

function Card(props: { class?: string; children?: JSX.Element; style?: Record<string, unknown> }) {
  return <View class={`rounded-[16px] bg-card ${props.class ?? ""}`} style={props.style}>{props.children}</View>;
}

/** A Session's row: its glyph, name and state. */
function SessionRow(props: { name: string; state: string }) {
  return (
    <View class="flex-row items-center gap-2 px-3 py-2">
      <Icon name="terminal" size={14} tone="soft" />
      <Text class="flex-1 text-[12px] font-semibold text-foreground">{props.name}</Text>
      <Dot tone="ok" />
      <Text class="text-[11px] text-muted-foreground">{props.state}</Text>
    </View>
  );
}

/** A browser window: its bar and a page of lines. */
function Browser(props: { children?: JSX.Element; label?: string }) {
  return (
    <Card class="overflow-hidden">
      <View class="flex-row items-center gap-1.5 border-b border-border px-3 py-2">
        <View class="size-[7px] rounded-full bg-track" />
        <View class="size-[7px] rounded-full bg-track" />
        <View class="ml-1 h-[14px] flex-1 flex-row items-center rounded-full bg-muted px-2">
          <Text class="text-[9px] text-muted-foreground line-clamp-1">{props.label ?? "app.example.com"}</Text>
        </View>
      </View>
      <View class="gap-2 p-3">{props.children}</View>
    </Card>
  );
}

/** Claude's question in Chat, answered with a tap. */
function ChatCard() {
  const card = loop(appear(0.04, 10));
  const chosen = loop([{ offset: 0, opacity: 0 }, { offset: 0.42, opacity: 0 }, { offset: 0.48, opacity: 1 }, { offset: 1, opacity: 1 }]);
  return (
    <View class="w-[250px] gap-2">
      <View class="self-end rounded-[14px] bg-accent px-3 py-1.5"><Text class="text-[12px] text-foreground">Start in ~/app</Text></View>
      <Card class="gap-1 p-2" style={card}>
        <View class="px-2 pb-1 pt-1"><Text class="text-[13px] font-semibold text-foreground">Trust this folder?</Text></View>
        <View class="relative flex-row items-center gap-2 rounded-[10px] px-2 py-2">
          <View class="absolute inset-0 rounded-[10px] bg-accent" style={chosen} />
          <Text class="flex-1 text-[12px] text-foreground">Yes, I trust this folder</Text>
          <View style={chosen}><Icon name="check" size={14} tone="ink" /></View>
          <Press at={0.4} style={{ right: 18, top: 4 }} />
        </View>
        <View class="flex-row items-center rounded-[10px] px-2 py-2">
          <Text class="flex-1 text-[12px] text-muted-foreground">No, exit</Text>
        </View>
      </Card>
    </View>
  );
}

/** A reply about two Works: each part opens with its Work's card (its state), and a press on one opens it. */
function WorkParts() {
  const first = loop(appear(0.08, 8));
  const firstText = loop(appear(0.16, 0));
  const second = loop(appear(0.3, 8));
  const secondText = loop(appear(0.38, 0));
  return (
    <View class="w-[250px] gap-1.5">
      <View class="self-end rounded-[14px] bg-accent px-3 py-1.5"><Text class="text-[12px] text-foreground">What's next for these two?</Text></View>
      <View class="flex-row items-center gap-2 rounded-[12px] bg-background px-3 py-2" style={first}>
        <Icon name="brain" size={14} tone="soft" />
        <Text class="flex-1 text-[12px] font-semibold text-foreground">Sign-up check</Text>
        <Dot tone="seal" />
        <Text class="text-[11px] text-muted-foreground">Needs you</Text>
      </View>
      <View class="gap-1.5 px-1 py-1" style={firstText}><Line width={200} /><Line width={150} /></View>
      <View class="relative">
        <View class="flex-row items-center gap-2 rounded-[12px] bg-background px-3 py-2" style={second}>
          <Icon name="brain" size={14} tone="soft" />
          <Text class="flex-1 text-[12px] font-semibold text-foreground">Deposit refund</Text>
          <Text class="text-[11px] text-muted-foreground">Waiting</Text>
        </View>
        <Press at={0.62} style={{ left: 90, top: 4 }} />
      </View>
      <View class="gap-1.5 px-1 py-1" style={secondText}><Line width={180} /><Line width={120} /></View>
    </View>
  );
}

/** Mewla restarts onto the new version; the Sessions never stop. */
function UpdateRestart(props: { version: string }) {
  const spin = loop([{ offset: 0, rotate: 0 }, { offset: 0.5, rotate: 360 }, { offset: 1, rotate: 360 }]);
  const updating = loop(between(0.02, 0.5));
  const done = loop([{ offset: 0, opacity: 1 }, { offset: 0.02, opacity: 0 }, { offset: 0.52, opacity: 0 }, { offset: 0.6, opacity: 1 }, { offset: 1, opacity: 1 }]);
  return (
    <View class="w-[250px] gap-2">
      <Card class="flex-row items-center gap-2 px-3 py-2.5">
        <View style={spin}><Icon name="sync" size={16} tone="ink" /></View>
        <Text class="flex-1 text-[13px] font-semibold text-foreground">Mewla</Text>
        <View class="relative h-[18px] min-w-[86px] items-end justify-center">
          <Text class="absolute text-[11px] text-muted-foreground" style={updating}>Restarting</Text>
          <Text class="absolute text-[11px] font-semibold text-foreground" style={done}>{props.version}</Text>
        </View>
      </Card>
      <Card>
        <SessionRow name="Claude" state="Running" />
        <View class="mx-3 h-px bg-border" />
        <SessionRow name="Codex" state="Running" />
      </Card>
    </View>
  );
}

/** An agent's browser window in Screen, live: a page fills in, the person holds it. */
function AgentWindows() {
  const lines = [0.12, 0.22, 0.32].map((at) => loop(appear(at, 0)));
  const held = loop([{ offset: 0, opacity: 0 }, { offset: 0.56, opacity: 0 }, { offset: 0.62, opacity: 1 }, { offset: 1, opacity: 1 }]);
  return (
    <View class="w-[260px] gap-2">
      <View class="flex-row items-center gap-2">
        <View class="rounded-full bg-primary px-3 py-1"><Text class="text-[11px] font-semibold text-primary-foreground">Worker</Text></View>
        <View class="rounded-full bg-card px-3 py-1"><Text class="text-[11px] text-muted-foreground">This screen</Text></View>
        <View class="flex-1" />
        <View class="flex-row items-center gap-1 rounded-full bg-card px-2.5 py-1" style={held}>
          <Icon name="hand" size={12} tone="ink" />
          <Text class="text-[11px] font-semibold text-foreground">Held</Text>
        </View>
      </View>
      <View class="relative">
        <Browser label="accounts.example.com">
          <Line width={120} strong />
          <View style={lines[0]}><Line width={190} /></View>
          <View style={lines[1]}><Line width={160} /></View>
          <View class="mt-1 h-[22px] w-[90px] items-center justify-center rounded-[8px] bg-primary" style={lines[2]}>
            <Text class="text-[10px] font-semibold text-primary-foreground">Sign in</Text>
          </View>
        </Browser>
        <Press at={0.5} style={{ left: 40, bottom: 6 }} />
      </View>
    </View>
  );
}

/** Mewla restarts under an open page; the page stays. */
function BrowserSurvives(props: { version: string }) {
  const updating = loop(between(0.15, 0.5));
  const kept = loop([{ offset: 0, opacity: 0 }, { offset: 0.56, opacity: 0, translateY: 4 }, { offset: 0.64, opacity: 1, translateY: 0 }, { offset: 1, opacity: 1 }]);
  return (
    <View class="relative w-[260px] pb-3">
      <Browser label="dashboard.example.com">
        <Line width={110} strong />
        <View class="flex-row gap-2">
          <View class="h-[44px] flex-1 rounded-[10px] bg-muted" />
          <View class="h-[44px] flex-1 rounded-[10px] bg-muted" />
        </View>
        <Line width={180} />
        <Line width={140} />
      </Browser>
      <View class="absolute bottom-0 left-0 right-0 items-center">
        <View class="relative h-[24px] w-[180px] items-center">
          <View class="absolute flex-row items-center gap-1 rounded-full bg-muted px-3 py-1" style={updating}>
            <Icon name="sync" size={12} tone="soft" />
            <Text class="text-[11px] text-muted-foreground">Updating Mewla</Text>
          </View>
          <View class="absolute flex-row items-center gap-1 rounded-full bg-primary px-3 py-1" style={kept}>
            <Icon name="check" size={12} tone="canvas" />
            <Text class="text-[11px] font-semibold text-primary-foreground">{`${props.version} · page kept`}</Text>
          </View>
        </View>
      </View>
    </View>
  );
}

/** The phone walks from Wi-Fi to mobile data; Brain keeps answering. */
function NetworkHop() {
  const wifi = loop([{ offset: 0, opacity: 1 }, { offset: 0.4, opacity: 1 }, { offset: 0.48, opacity: 0 }, { offset: 0.92, opacity: 0 }, { offset: 1, opacity: 1 }]);
  const cell = loop([{ offset: 0, opacity: 0 }, { offset: 0.4, opacity: 0 }, { offset: 0.48, opacity: 1 }, { offset: 0.92, opacity: 1 }, { offset: 1, opacity: 0 }]);
  const pulse = loop([{ offset: 0, translateX: -70, opacity: 0 }, { offset: 0.1, opacity: 1 }, { offset: 0.45, translateX: 70, opacity: 1 }, { offset: 0.5, translateX: 70, opacity: 0 }, { offset: 0.55, translateX: -70, opacity: 0 }, { offset: 0.6, opacity: 1 }, { offset: 0.95, translateX: 70, opacity: 1 }, { offset: 1, translateX: 70, opacity: 0 }]);
  const reply = loop(appear(0.58));
  return (
    <View class="w-[260px] gap-3">
      <View class="flex-row items-center gap-2">
        <View class="relative h-[26px] w-[104px]">
          <View class="absolute inset-0 flex-row items-center justify-center gap-1 rounded-full bg-card" style={wifi}>
            <Icon name="radio" size={12} tone="ink" />
            <Text class="text-[11px] font-semibold text-foreground">Wi-Fi</Text>
          </View>
          <View class="absolute inset-0 flex-row items-center justify-center gap-1 rounded-full bg-card" style={cell}>
            <Icon name="pulse" size={12} tone="ink" />
            <Text class="text-[11px] font-semibold text-foreground">Mobile data</Text>
          </View>
        </View>
        <View class="h-[2px] flex-1 overflow-hidden rounded-full bg-track">
          <View class="h-[2px] w-[28px] self-center rounded-full bg-foreground" style={pulse} />
        </View>
        <View class="size-[26px] items-center justify-center rounded-full bg-card"><Icon name="desktop" size={13} tone="ink" /></View>
      </View>
      <View class="flex-row items-center gap-1.5 self-center rounded-full bg-card px-3 py-1">
        <Dot tone="ok" />
        <Text class="text-[11px] text-foreground">Connected</Text>
      </View>
      <View class="gap-2">
        <View class="self-end rounded-[14px] bg-accent px-3 py-1.5"><Text class="text-[12px] text-foreground">How's the build?</Text></View>
        <View class="self-start" style={reply}><Text class="text-[12px] text-foreground">Green. Shipping it now.</Text></View>
      </View>
    </View>
  );
}

/** A reply draws its flowchart, and the file it names opens with a tap. */
function ChatDiagram() {
  const boxes = [0.08, 0.2, 0.32].map((at) => loop(appear(at, 4)));
  const arrows = [0.16, 0.28].map((at) => loop(appear(at, 0)));
  const preview = loop([{ offset: 0, opacity: 0, translateY: 30 }, { offset: 0.6, opacity: 0, translateY: 30 }, { offset: 0.7, opacity: 1, translateY: 0 }, { offset: 0.92, opacity: 1, translateY: 0 }, { offset: 1, opacity: 0, translateY: 30 }]);
  const Box = (props: { label: string; style: Record<string, unknown>; strong?: boolean }) => (
    <View class={`items-center justify-center rounded-[8px] px-2.5 py-1.5 ${props.strong ? "bg-primary" : "bg-card"}`} style={props.style}>
      <Text class={`text-[11px] font-semibold ${props.strong ? "text-primary-foreground" : "text-foreground"}`}>{props.label}</Text>
    </View>
  );
  const Arrow = (props: { style: Record<string, unknown> }) => (
    <View class="flex-row items-center" style={props.style}>
      <View class="h-[2px] w-[14px] bg-faint" />
      <Icon name="chevron-right" size={11} tone="faint" />
    </View>
  );
  return (
    <View class="relative h-[150px] w-[260px] justify-center gap-2.5 overflow-hidden">
      <View class="flex-row items-center justify-center gap-1 rounded-[14px] bg-muted px-2 py-3">
        <Box label="Push" style={boxes[0]} />
        <Arrow style={arrows[0]} />
        <Box label="Build" style={boxes[1]} />
        <Arrow style={arrows[1]} />
        <Box label="Ship" strong style={boxes[2]} />
      </View>
      <View class="relative flex-row items-center gap-1 self-start">
        <Text class="text-[12px] text-foreground">Steps are in</Text>
        <Text class="text-[12px] font-semibold text-foreground underline">docs/release.md</Text>
        <Press at={0.5} style={{ right: 30, top: -5 }} />
      </View>
      <View class="absolute bottom-0 left-3 right-3 h-[52px] rounded-t-[16px] border border-b-0 border-border bg-muted px-3 pt-2" style={preview}>
        <View class="flex-row items-center gap-1.5">
          <Icon name="document-text" size={13} tone="ink" />
          <Text class="text-[11px] font-semibold text-foreground">release.md</Text>
        </View>
        <View class="mt-2 gap-1.5"><Line width={170} /></View>
      </View>
    </View>
  );
}

/** An update leaves its line in Brain's chat; a tap opens what's new. */
function UpdateLine(props: { version: string }) {
  const line = loop(appear(0.12, 0));
  const sheet = loop([{ offset: 0, opacity: 0, translateY: 40 }, { offset: 0.58, opacity: 0, translateY: 40 }, { offset: 0.68, opacity: 1, translateY: 0 }, { offset: 0.9, opacity: 1, translateY: 0 }, { offset: 1, opacity: 0, translateY: 40 }]);
  return (
    <View class="relative h-[150px] w-[250px] justify-center gap-2.5 overflow-hidden">
      <View class="self-end rounded-[14px] bg-accent px-3 py-1.5"><Text class="text-[12px] text-foreground">Morning</Text></View>
      <View class="relative flex-row items-center justify-center gap-1" style={line}>
        <Text class="text-[11px] text-muted-foreground">{`Updated to ${props.version} · `}</Text>
        <Text class="text-[11px] font-semibold text-foreground">What's new</Text>
        <Press at={0.48} style={{ right: 52, top: -6 }} />
      </View>
      <View class="self-start"><Text class="text-[12px] text-foreground">Morning! Two things are new.</Text></View>
      <View class="absolute bottom-0 left-4 right-4 h-[44px] rounded-t-[16px] bg-card px-4 pt-2" style={sheet}>
        <View class="h-[4px] w-[28px] self-center rounded-full bg-track" />
        <View class="mt-2"><Line width={120} strong /></View>
      </View>
    </View>
  );
}

/** Screen's stage: an agent's desktop page, too small to use, takes the phone's shape on its own, in the seal's red frame. */
function ScreenReflow() {
  const desktop = loop([{ offset: 0, opacity: 1 }, { offset: 0.4, opacity: 1 }, { offset: 0.46, opacity: 0 }, { offset: 1, opacity: 0 }]);
  const phone = loop([{ offset: 0, opacity: 0 }, { offset: 0.42, opacity: 0, scale: 0.96 }, { offset: 0.5, opacity: 1, scale: 1 }, { offset: 1, opacity: 1, scale: 1 }]);
  const fitted = loop([{ offset: 0, opacity: 0 }, { offset: 0.44, opacity: 0 }, { offset: 0.5, opacity: 1 }, { offset: 1, opacity: 1 }]);
  return (
    <View class="h-[176px] w-[132px] overflow-hidden rounded-[18px] bg-black px-2 pb-2 pt-2.5">
      <View class="h-[18px] flex-row items-center gap-1">
        <View class="size-[12px] rounded-full bg-white/85" />
        <View class="h-[6px] w-[36px] rounded-full bg-white/70" />
        <View class="flex-1" />
        <View class="h-[12px] flex-row items-center rounded-full bg-white/15 px-1.5" style={fitted}>
          <Text class="text-[7px] font-semibold text-white">github.com</Text>
        </View>
      </View>
      <View class="relative mt-1 flex-1">
        {/* The agent's desktop page, at a third of its size. */}
        <View class="absolute inset-x-0 top-[44px] h-[62px] rounded-[3px] bg-white p-1.5" style={desktop}>
          <View class="h-[3px] w-[30px] rounded-full bg-track" />
          <View class="mt-2 self-center gap-1">
            <View class="h-[3px] w-[24px] rounded-full bg-foreground opacity-80" />
            <View class="h-[5px] w-[40px] rounded-[2px] bg-track" />
            <View class="h-[5px] w-[40px] rounded-[2px] bg-track" />
            <View class="h-[5px] w-[40px] rounded-[2px] bg-add" />
          </View>
        </View>
        {/* The same page in the phone's shape. */}
        <View class="absolute inset-0 gap-1.5 rounded-[4px] border-2 border-seal bg-white px-2 pt-3" style={phone}>
          <View class="h-[7px] w-[60px] rounded-full bg-foreground opacity-80" />
          <View class="mt-1 h-[14px] rounded-[4px] border border-border" />
          <View class="h-[14px] rounded-[4px] border border-border" />
          <View class="h-[14px] items-center justify-center rounded-[4px] bg-add"><Text class="text-[7px] font-semibold text-white">Sign in</Text></View>
        </View>
      </View>
    </View>
  );
}

/** An agent's screen in the chat: its card says what it does, a press grows its picture into the whole view, and it goes back. */
function ScreenCard() {
  const card = loop([{ offset: 0, opacity: 1 }, { offset: 0.36, opacity: 1 }, { offset: 0.42, opacity: 0 }, { offset: 0.86, opacity: 0 }, { offset: 0.94, opacity: 1 }, { offset: 1, opacity: 1 }]);
  const view = loop([{ offset: 0, opacity: 0, scale: 0.86 }, { offset: 0.34, opacity: 0, scale: 0.86 }, { offset: 0.42, opacity: 1, scale: 1 }, { offset: 0.84, opacity: 1, scale: 1 }, { offset: 0.92, opacity: 0, scale: 0.86 }, { offset: 1, opacity: 0, scale: 0.86 }]);
  const page = () => (
    <>
      <View class="h-[6px] w-[64px] rounded-full bg-foreground opacity-80" />
      <View class="h-[26px] rounded-[4px] bg-add opacity-70" />
      <View class="h-[4px] w-[84px] rounded-full bg-track" />
      <View class="h-[4px] w-[70px] rounded-full bg-track" />
    </>
  );
  return (
    <View class="h-[176px] w-[132px] overflow-hidden rounded-[18px] bg-background">
      <View class="absolute inset-0 gap-1.5 px-2 pt-3" style={card}>
        <View class="h-[14px] w-[64px] self-end rounded-[7px] bg-card" />
        <View class="mt-1 gap-1 rounded-[9px] bg-card p-1.5">
          <View class="h-[5px] w-[50px] rounded-full bg-foreground opacity-80" />
          <Text class="text-[7px] text-muted-foreground">Reading github.com</Text>
          <View class="h-[58px] gap-1.5 overflow-hidden rounded-[6px] border border-border bg-white p-1.5">{page()}</View>
        </View>
        <View class="mt-0.5 h-[4px] w-[86px] rounded-full bg-track" />
      </View>
      <View class="absolute inset-0 bg-background" style={view}>
        <View class="h-[24px] flex-row items-center justify-between px-2 pt-1">
          <View class="h-[15px] flex-1 flex-row items-center gap-1.5 rounded-full bg-card px-1.5">
            <Icon name="chevron-left" size={8} tone="ink" />
            <View class="h-[4px] w-[44px] rounded-full bg-foreground opacity-80" />
            <View class="flex-1" />
            <Icon name="more-horizontal" size={8} tone="ink" />
          </View>
        </View>
        <View class="flex-1 gap-2 bg-white px-2 pt-2">
          {page()}
          <View class="h-[4px] w-[90px] rounded-full bg-track" />
          <View class="h-[4px] w-[58px] rounded-full bg-track" />
          <View class="mt-1 h-[14px] items-center justify-center rounded-[4px] bg-add"><Text class="text-[7px] font-semibold text-white">Merge</Text></View>
        </View>
      </View>
    </View>
  );
}

/** Screen on a phone: a tap lands near a small button, the pointer's handle brings it onto it, a tap on the handle clicks. */
function ScreenPointer() {
  // The pointer appears where the tap landed, then the handle carries it 14 px left onto the button.
  const pointer = loop([
    { offset: 0, opacity: 0, translateX: 0 },
    { offset: 0.2, opacity: 0, translateX: 0 },
    { offset: 0.24, opacity: 1, translateX: 0 },
    { offset: 0.42, opacity: 1, translateX: 0 },
    { offset: 0.62, opacity: 1, translateX: -14 },
    { offset: 0.92, opacity: 1, translateX: -14 },
    { offset: 1, opacity: 0, translateX: -14 },
  ]);
  const resting = loop([{ offset: 0, opacity: 0 }, { offset: 0.2, opacity: 0 }, { offset: 0.24, opacity: 1 }, { offset: 0.44, opacity: 1 }, { offset: 0.48, opacity: 0 }, { offset: 1, opacity: 0 }]);
  const solid = loop([{ offset: 0, opacity: 0 }, { offset: 0.44, opacity: 0 }, { offset: 0.48, opacity: 1 }, { offset: 0.92, opacity: 1 }, { offset: 1, opacity: 0 }]);
  const clicked = loop(between(0.76, 0.94));
  return (
    <View class="h-[176px] w-[132px] overflow-hidden rounded-[18px] bg-black px-2 pb-2 pt-2.5">
      <View class="h-[18px] flex-row items-center gap-1">
        <View class="size-[12px] rounded-full bg-white/85" />
        <View class="h-[6px] w-[36px] rounded-full bg-white/70" />
      </View>
      {/* A whole desktop at a third of its size: a toolbar of small buttons. */}
      <View class="relative mt-6 h-[78px] rounded-[3px] bg-white p-1.5">
        <View class="flex-row gap-[3px]">
          {[0, 1, 2, 3, 4, 5, 6, 7].map((i) => (
            <View class="relative size-[8px] rounded-[1px] border border-border">
              <If when={i === 3}><View class="absolute inset-0 bg-add" style={clicked} /></If>
            </View>
          ))}
        </View>
        <View class="mt-2 h-[4px] w-[70px] rounded-full bg-track" />
        <View class="mt-1.5 h-[4px] w-[56px] rounded-full bg-track" />
        <View class="mt-1.5 h-[4px] w-[64px] rounded-full bg-track" />
        <Press at={0.14} style={{ left: 37, top: -1 }} />
        <View class="absolute" style={{ left: 50, top: 10, ...pointer }}>
          <Icon name="navigate" size={11} tone="ink" />
          {/* The handle: faint after a tap, solid once it placed the pointer. */}
          <View class="absolute size-[14px] rounded-full border border-foreground/40" style={{ left: 8, top: 14, ...resting }} />
          <View class="absolute size-[14px] rounded-full border border-foreground/50 bg-white shadow" style={{ left: 8, top: 14, ...solid }} />
        </View>
        <Press at={0.7} style={{ left: 31, top: 23 }} />
      </View>
    </View>
  );
}

/** Screen: a line copied on this computer is pasted on the other one, and one copied there comes back. */
function ScreenClipboard() {
  const LINE = 44;
  const copied = loop([{ offset: 0, opacity: 0 }, { offset: 0.1, opacity: 0 }, { offset: 0.14, opacity: 1 }, { offset: 0.4, opacity: 1 }, { offset: 0.46, opacity: 0 }, { offset: 1, opacity: 0 }]);
  const there = loop([
    { offset: 0, opacity: 0, translateX: -112 },
    { offset: 0.18, opacity: 0, translateX: -112 },
    { offset: 0.22, opacity: 1, translateX: -112 },
    { offset: 0.38, opacity: 1, translateX: 0 },
    { offset: 0.94, opacity: 1, translateX: 0 },
    { offset: 1, opacity: 0, translateX: 0 },
  ]);
  const chosen = loop([{ offset: 0, opacity: 0 }, { offset: 0.46, opacity: 0 }, { offset: 0.5, opacity: 1 }, { offset: 0.76, opacity: 1 }, { offset: 0.82, opacity: 0 }, { offset: 1, opacity: 0 }]);
  const back = loop([
    { offset: 0, opacity: 0, translateX: 112 },
    { offset: 0.54, opacity: 0, translateX: 112 },
    { offset: 0.58, opacity: 1, translateX: 112 },
    { offset: 0.74, opacity: 1, translateX: 0 },
    { offset: 0.94, opacity: 1, translateX: 0 },
    { offset: 1, opacity: 0, translateX: 0 },
  ]);
  const Page = (props: { icon: IconName; children?: JSX.Element }) => (
    <Card class="h-[104px] w-[100px] border border-border p-2.5">
      <Icon name={props.icon} size={13} tone="soft" />
      <View class="relative mt-2.5 h-[60px]">{props.children}</View>
    </Card>
  );
  return (
    <View class="relative w-[212px] flex-row gap-3">
      <Page icon="phone">
        <View class="absolute rounded-[4px] bg-accent" style={{ left: -4, top: -4, width: LINE + 8, height: 15, ...copied }} />
        <View class="absolute left-0 top-0"><Line width={LINE} strong /></View>
        <View class="absolute left-0 top-[18px]"><Line width={70} /></View>
      </Page>
      <Page icon="desktop">
        <View class="absolute left-0 top-0"><Line width={62} /></View>
        <View class="absolute rounded-[4px] bg-accent" style={{ left: -4, top: 32, width: 32, height: 32, ...chosen }} />
        <View class="absolute size-[24px] rounded-[6px] bg-seal" style={{ left: 0, top: 36 }} />
      </Page>
      {/* What travels is drawn over both pages. */}
      <View class="absolute" style={{ left: 123, top: 52, ...there }}><Line width={LINE} strong /></View>
      <View class="absolute size-[24px] rounded-[6px] bg-seal" style={{ left: 11, top: 70, ...back }} />
    </View>
  );
}

/** A picture in a chat: hold it, Save, and it is in the gallery. */
function PictureSave() {
  const menu = loop([{ offset: 0, opacity: 0, translateY: 6 }, { offset: 0.24, opacity: 0, translateY: 6 }, { offset: 0.32, opacity: 1, translateY: 0 }, { offset: 0.92, opacity: 1, translateY: 0 }, { offset: 1, opacity: 0, translateY: 0 }]);
  const chosen = loop([{ offset: 0, opacity: 0 }, { offset: 0.5, opacity: 0 }, { offset: 0.55, opacity: 1 }, { offset: 0.92, opacity: 1 }, { offset: 1, opacity: 0 }]);
  const saved = loop([{ offset: 0, opacity: 0, translateY: 4 }, { offset: 0.6, opacity: 0, translateY: 4 }, { offset: 0.68, opacity: 1, translateY: 0 }, { offset: 0.92, opacity: 1, translateY: 0 }, { offset: 1, opacity: 0, translateY: 0 }]);
  const Row = (props: { icon: IconName; label: string; chosen?: Record<string, unknown> }) => (
    <View class="relative flex-row items-center gap-2 rounded-[10px] px-2.5 py-1.5">
      <If when={props.chosen}><View class="absolute inset-0 rounded-[10px] bg-accent" style={props.chosen} /></If>
      <Icon name={props.icon} size={13} tone="ink" />
      <Text class="text-[12px] text-foreground">{props.label}</Text>
    </View>
  );
  return (
    <View class="w-[250px] flex-row items-start gap-2">
      <View class="relative">
        {/* The picture: a sun over two hills. */}
        <View class="h-[118px] w-[132px] overflow-hidden rounded-[14px] bg-muted">
          <View class="absolute right-[22px] top-[18px] size-[18px] rounded-full bg-seal" />
          <View class="absolute left-[-30px] top-[66px] size-[100px] rounded-[12px] bg-track" style={{ transform: [{ rotate: "45deg" }] }} />
          <View class="absolute left-[50px] top-[80px] size-[110px] rounded-[12px] bg-add" style={{ transform: [{ rotate: "45deg" }] }} />
        </View>
        <Press at={0.12} style={{ left: 52, top: 46 }} />
        <View class="absolute bottom-2 left-0 right-0 items-center" style={saved}>
          <View class="flex-row items-center gap-1 rounded-full bg-primary px-2.5 py-1">
            <Icon name="check" size={11} tone="canvas" />
            <Text class="text-[11px] font-semibold text-primary-foreground">Saved</Text>
          </View>
        </View>
      </View>
      <Card class="relative mt-5 w-[104px] gap-0.5 border border-border p-1" style={menu}>
        <Row icon="download" label="Save" chosen={chosen} />
        <Row icon="share" label="Share" />
        <Press at={0.46} style={{ left: 30, top: 2 }} />
      </Card>
    </View>
  );
}

/** Copying from a reply: a word held is selected in ink with its handles; the system's menu; Copy message; Copied. */
function ChatCopy() {
  const held = loop([{ offset: 0, opacity: 0 }, { offset: 0.16, opacity: 0 }, { offset: 0.2, opacity: 1 }, { offset: 0.92, opacity: 1 }, { offset: 1, opacity: 0 }]);
  const menu = loop([{ offset: 0, opacity: 0, translateY: 6 }, { offset: 0.22, opacity: 0, translateY: 6 }, { offset: 0.3, opacity: 1, translateY: 0 }, { offset: 0.6, opacity: 1, translateY: 0 }, { offset: 0.66, opacity: 0, translateY: 0 }, { offset: 1, opacity: 0, translateY: 0 }]);
  const copied = loop([{ offset: 0, opacity: 0, translateY: 4 }, { offset: 0.64, opacity: 0, translateY: 4 }, { offset: 0.7, opacity: 1, translateY: 0 }, { offset: 0.92, opacity: 1, translateY: 0 }, { offset: 1, opacity: 0, translateY: 0 }]);
  return (
    <View class="w-[250px] gap-1.5">
      <Card class="relative self-center flex-row gap-3 px-3 py-1.5" style={menu}>
        <Text class="text-[11px] text-foreground">Copy</Text>
        <Text class="text-[11px] text-foreground">Select all</Text>
        <Text class="text-[11px] font-semibold text-foreground">Copy message</Text>
        <Press at={0.56} style={{ right: 26, top: -2 }} />
      </Card>
      <View class="flex-row flex-wrap items-end">
        <Text class="text-[12px] leading-[18px] text-foreground">{"The fix is in: the\u00a0"}</Text>
        <View class="relative">
          <Text class="text-[12px] leading-[18px] text-foreground">window</Text>
          <View class="absolute inset-0" style={held}>
            <View class="absolute inset-0 bg-foreground opacity-20" />
            <View class="absolute -bottom-[9px] -left-[5px] size-[10px] rounded-full bg-foreground" />
            <View class="absolute -bottom-[9px] -right-[5px] size-[10px] rounded-full bg-foreground" />
          </View>
          <Press at={0.1} style={{ left: 8, top: -4 }} />
        </View>
        <Text class="text-[12px] leading-[18px] text-foreground">{"\u00a0counts per minute."}</Text>
      </View>
      <View class="mt-1.5 gap-0.5 pl-2">
        <Text class="text-[12px] text-foreground">1. Counted per minute</Text>
        <Text class="text-[12px] text-foreground">2. Tests green</Text>
      </View>
      <View class="items-center" style={copied}>
        <View class="flex-row items-center gap-1 rounded-full bg-primary px-2.5 py-1">
          <Icon name="check" size={11} tone="canvas" />
          <Text class="text-[11px] font-semibold text-primary-foreground">Copied</Text>
        </View>
      </View>
    </View>
  );
}

/** A Work's ⋯: Rename, Move to project, Move to. */
function WorkMenu() {
  const menu = loop([{ offset: 0, opacity: 0, translateY: -6 }, { offset: 0.2, opacity: 0, translateY: -6 }, { offset: 0.28, opacity: 1, translateY: 0 }, { offset: 0.92, opacity: 1, translateY: 0 }, { offset: 1, opacity: 0, translateY: 0 }]);
  const chosen = loop([{ offset: 0, opacity: 0 }, { offset: 0.5, opacity: 0 }, { offset: 0.55, opacity: 1 }, { offset: 0.92, opacity: 1 }, { offset: 1, opacity: 0 }]);
  const oldProject = loop([{ offset: 0, opacity: 1 }, { offset: 0.6, opacity: 1 }, { offset: 0.64, opacity: 0 }, { offset: 0.96, opacity: 0 }, { offset: 1, opacity: 1 }]);
  const newProject = loop([{ offset: 0, opacity: 0 }, { offset: 0.62, opacity: 0 }, { offset: 0.68, opacity: 1 }, { offset: 0.96, opacity: 1 }, { offset: 1, opacity: 0 }]);
  const Row = (props: { label: string; chosen?: Record<string, unknown> }) => (
    <View class="relative rounded-[10px] px-2.5 py-1.5">
      <If when={props.chosen}><View class="absolute inset-0 rounded-[10px] bg-accent" style={props.chosen} /></If>
      <Text class="text-[12px] text-foreground">{props.label}</Text>
    </View>
  );
  return (
    <View class="w-[250px] gap-1.5">
      <Card class="flex-row items-center gap-2 border border-border px-3 py-2.5">
        <Dot tone="ok" />
        <View class="flex-1 gap-0.5">
          <Text class="text-[13px] font-semibold text-foreground">Fix the sign-in page</Text>
          <View class="relative h-[14px]">
            <Text class="absolute text-[11px] text-muted-foreground" style={oldProject}>notes</Text>
            <Text class="absolute text-[11px] font-semibold text-foreground" style={newProject}>website</Text>
          </View>
        </View>
        <View class="relative size-[24px] items-center justify-center rounded-full bg-muted">
          <Icon name="more-horizontal" size={14} tone="ink" />
          <Press at={0.1} style={{ left: -1, top: -1 }} />
        </View>
      </Card>
      <Card class="relative w-[150px] self-end gap-0.5 border border-border p-1" style={menu}>
        <Row label="Rename" />
        <Row label="Move to project" chosen={chosen} />
        <Row label="Move to…" />
        <Press at={0.46} style={{ left: 60, top: 30 }} />
      </Card>
    </View>
  );
}

/** Brain is asked to watch a build; its check runs quietly until the build goes red, then Brain acts. */
function TriggerWatch() {
  const checks = [0.14, 0.26, 0.38].map((at) => loop(appear(at, 0)));
  const red = loop(appear(0.5, 0));
  const reply = loop(appear(0.62));
  return (
    <View class="w-[256px] gap-2">
      <View class="self-end rounded-[14px] bg-accent px-3 py-1.5"><Text class="text-[12px] text-foreground">Tell me if the nightly build fails</Text></View>
      <Card class="gap-2 border border-border px-3 py-2.5">
        <View class="flex-row items-center gap-1.5">
          <Icon name="time" size={13} tone="ink" />
          <Text class="flex-1 text-[12px] font-semibold text-foreground">Nightly build</Text>
          <Text class="text-[11px] text-muted-foreground">every 10 min</Text>
        </View>
        <View class="flex-row items-center gap-1.5">
          <View style={checks[0]}><Dot tone="ok" /></View>
          <View style={checks[1]}><Dot tone="ok" /></View>
          <View style={checks[2]}><Dot tone="ok" /></View>
          <View style={red}><Dot tone="seal" /></View>
          <View class="flex-1" />
          <Text class="text-[11px] text-foreground" style={red}>Failed</Text>
        </View>
      </Card>
      <View class="self-start" style={reply}><Text class="text-[12px] text-foreground">It failed on a test. Fixing it now.</Text></View>
    </View>
  );
}

/** The picture the scenes share: a sun over two hills, `w` × `h`. */
function Picture(props: { w: number; h: number; radius?: number }) {
  const k = props.h / 118;
  return (
    <View class="overflow-hidden bg-muted" style={{ width: props.w, height: props.h, borderRadius: props.radius ?? 14 }}>
      <View class="absolute rounded-full bg-seal" style={{ right: 22 * k, top: 18 * k, width: 18 * k, height: 18 * k }} />
      <View class="absolute bg-track" style={{ left: -30 * k, top: 66 * k, width: 100 * k, height: 100 * k, borderRadius: 12 * k, transform: [{ rotate: "45deg" }] }} />
      <View class="absolute bg-add" style={{ left: 50 * k, top: 80 * k, width: 110 * k, height: 110 * k, borderRadius: 12 * k, transform: [{ rotate: "45deg" }] }} />
    </View>
  );
}

/** Android: another app's share sheet offers Mewla; the picture lands in Brain's composer as a chip, nothing sent. */
function ShareIn() {
  const other = loop([{ offset: 0, opacity: 1 }, { offset: 0.42, opacity: 1 }, { offset: 0.48, opacity: 0 }, { offset: 0.96, opacity: 0 }, { offset: 1, opacity: 1 }]);
  const sheet = loop([{ offset: 0, opacity: 0, translateY: 30 }, { offset: 0.06, opacity: 0, translateY: 30 }, { offset: 0.16, opacity: 1, translateY: 0 }, { offset: 0.42, opacity: 1, translateY: 0 }, { offset: 0.48, opacity: 0, translateY: 0 }, { offset: 1, opacity: 0, translateY: 30 }]);
  const composer = loop([{ offset: 0, opacity: 0, translateY: 10 }, { offset: 0.46, opacity: 0, translateY: 10 }, { offset: 0.54, opacity: 1, translateY: 0 }, { offset: 0.92, opacity: 1, translateY: 0 }, { offset: 1, opacity: 0, translateY: 0 }]);
  const chip = loop(appear(0.6, 6));
  const uploading = loop(between(0.6, 0.74));
  const ready = loop([{ offset: 0, opacity: 0 }, { offset: 0.76, opacity: 0 }, { offset: 0.8, opacity: 1 }, { offset: 0.92, opacity: 1 }, { offset: 1, opacity: 0 }]);
  const Target = (props: { icon: IconName; label: string; mewla?: boolean }) => (
    <View class="items-center gap-1">
      <View class={`size-[34px] items-center justify-center rounded-full ${props.mewla ? "bg-foreground" : "bg-muted"}`}>
        <Icon name={props.icon} size={16} tone={props.mewla ? "canvas" : "soft"} />
      </View>
      <Text class={`text-[9px] ${props.mewla ? "font-semibold text-foreground" : "text-muted-foreground"}`}>{props.label}</Text>
    </View>
  );
  return (
    <View class="relative h-[150px] w-[250px]">
      {/* Another app: the picture open, its share sheet up. */}
      <View class="absolute inset-0 items-center" style={other}>
        <Picture w={170} h={92} />
      </View>
      <Card class="absolute bottom-0 left-0 right-0 gap-2 border border-border px-3 pb-2.5 pt-2" style={sheet}>
        <View class="h-[4px] w-[28px] self-center rounded-full bg-track" />
        <View class="relative flex-row justify-around">
          <Target icon="chat" label="Messages" />
          <Target icon="paw" label="Mewla" mewla />
          <Target icon="folder" label="Files" />
          <Target icon="cloud" label="Drive" />
          <Press at={0.34} style={{ left: 79, top: 4 }} />
        </View>
      </Card>
      {/* Mewla: Brain's composer with the picture as a chip, the person's draft still theirs to send. */}
      <View class="absolute inset-0 justify-end gap-2" style={composer}>
        <View class="self-start"><Text class="text-[12px] text-foreground">Morning! All quiet.</Text></View>
        <View class="gap-2 rounded-[20px] border border-border bg-card p-2">
          <View class="w-[150px] flex-row items-center gap-2 rounded-[12px] bg-muted px-2 py-1.5" style={chip}>
            <Picture w={26} h={26} radius={6} />
            <View class="flex-1 gap-0.5">
              <Text class="text-[11px] font-semibold text-foreground line-clamp-1">sunset.jpg</Text>
              <View class="relative h-[12px]">
                <Text class="absolute text-[9px] text-muted-foreground" style={uploading}>Uploading</Text>
                <Text class="absolute text-[9px] text-muted-foreground" style={ready}>Picture · 2.1 MB</Text>
              </View>
            </View>
            <Icon name="close" size={12} tone="soft" />
          </View>
          <View class="flex-row items-center gap-2 pl-1">
            <Text class="flex-1 text-[12px] text-muted-foreground">What should Brain do?</Text>
            <View class="size-[26px] items-center justify-center rounded-full bg-foreground"><Icon name="arrow-up" size={13} tone="canvas" /></View>
          </View>
        </View>
      </View>
    </View>
  );
}

/** "+" in the composer: the attach sheet rises (Photos, Camera, Files), Photos is tapped, the screenshot is a chip. */
function AttachSheet() {
  const sheet = loop([{ offset: 0, opacity: 0, translateY: 30 }, { offset: 0.12, opacity: 0, translateY: 30 }, { offset: 0.2, opacity: 1, translateY: 0 }, { offset: 0.42, opacity: 1, translateY: 0 }, { offset: 0.48, opacity: 0, translateY: 30 }, { offset: 1, opacity: 0, translateY: 30 }]);
  const chip = loop(appear(0.52, 6));
  const uploading = loop(between(0.52, 0.7));
  const ready = loop([{ offset: 0, opacity: 0 }, { offset: 0.72, opacity: 0 }, { offset: 0.76, opacity: 1 }, { offset: 0.92, opacity: 1 }, { offset: 1, opacity: 0 }]);
  const Tile = (props: { icon: IconName; label: string }) => (
    <View class="h-[52px] flex-1 items-center justify-center gap-1 rounded-[12px] bg-muted">
      <Icon name={props.icon} size={16} tone="ink" />
      <Text class="text-[9px] font-semibold text-foreground">{props.label}</Text>
    </View>
  );
  return (
    <View class="relative h-[150px] w-[250px]">
      {/* Brain's composer: "+" pressed, then the screenshot as a chip, the draft still the person's. */}
      <View class="absolute inset-0 justify-end">
        <View class="gap-2 rounded-[20px] border border-border bg-card p-2">
          <View class="w-[150px] flex-row items-center gap-2 rounded-[12px] bg-muted px-2 py-1.5" style={chip}>
            <Picture w={26} h={26} radius={6} />
            <View class="flex-1 gap-0.5">
              <Text class="text-[11px] font-semibold text-foreground line-clamp-1">Screenshot.png</Text>
              <View class="relative h-[12px]">
                <Text class="absolute text-[9px] text-muted-foreground" style={uploading}>Uploading</Text>
                <Text class="absolute text-[9px] text-muted-foreground" style={ready}>Ready</Text>
              </View>
            </View>
            <Icon name="close" size={12} tone="soft" />
          </View>
          <View class="relative flex-row items-center gap-2">
            <Icon name="add" size={16} tone="soft" />
            <Text class="flex-1 text-[12px] text-muted-foreground">What is on this screen?</Text>
            <View class="size-[26px] items-center justify-center rounded-full bg-foreground"><Icon name="arrow-up" size={13} tone="canvas" /></View>
            <Press at={0.06} style={{ left: -6, top: -6 }} />
          </View>
        </View>
      </View>
      <Card class="absolute bottom-0 left-0 right-0 gap-2 border border-border px-3 pb-3 pt-2" style={sheet}>
        <View class="h-[4px] w-[28px] self-center rounded-full bg-track" />
        <View class="relative flex-row gap-2">
          <Tile icon="image" label="Photos" />
          <Tile icon="camera" label="Camera" />
          <Tile icon="folder" label="Files" />
          <Press at={0.34} style={{ left: 22, top: 12 }} />
        </View>
      </Card>
    </View>
  );
}

/** A file's status tile on the Git page (more/git/parts.tsx StatusTile): its mark in its colour on its wash. */
function GitTile(props: { mark: "M" | "A"; tone: "warning" | "add"; alpha: number }) {
  return (
    <View class="size-[20px] items-center justify-center rounded-[6px]" style={{ backgroundColor: withAlpha(color(props.tone), props.alpha) }}>
      <Text class="font-mono text-[10px] font-semibold" style={{ color: color(props.tone) }}>{props.mark}</Text>
    </View>
  );
}

/** A Session's turn ends with files changed: its Git button turns amber; a tap opens the Git page's changes. */
function GitButton() {
  const running = loop([{ offset: 0, opacity: 1 }, { offset: 0.26, opacity: 1 }, { offset: 0.3, opacity: 0 }, { offset: 0.96, opacity: 0 }, { offset: 1, opacity: 1 }]);
  const spin = loop([{ offset: 0, rotate: 0 }, { offset: 0.3, rotate: 360 }, { offset: 1, rotate: 360 }]);
  const edited = loop(appear(0.12, 4));
  const clean = loop([{ offset: 0, opacity: 1 }, { offset: 0.3, opacity: 1 }, { offset: 0.34, opacity: 0 }, { offset: 0.96, opacity: 0 }, { offset: 1, opacity: 1 }]);
  const changed = loop([{ offset: 0, opacity: 0, scale: 1 }, { offset: 0.3, opacity: 0, scale: 1 }, { offset: 0.34, opacity: 1, scale: 1.25 }, { offset: 0.4, opacity: 1, scale: 1 }, { offset: 0.96, opacity: 1, scale: 1 }, { offset: 1, opacity: 0, scale: 1 }]);
  const page = loop([{ offset: 0, opacity: 0, translateY: 60 }, { offset: 0.56, opacity: 0, translateY: 60 }, { offset: 0.66, opacity: 1, translateY: 0 }, { offset: 0.92, opacity: 1, translateY: 0 }, { offset: 1, opacity: 0, translateY: 60 }]);
  return (
    <View class="relative h-[150px] w-[256px] gap-2 overflow-hidden">
      <Card class="flex-row items-center gap-2 border border-border px-3 py-2">
        <Icon name="chevron-left" size={14} tone="ink" />
        <View class="flex-1">
          <Text class="text-[12px] font-semibold text-foreground">website</Text>
          <Text class="text-[10px] text-muted-foreground">Claude</Text>
        </View>
        <View class="relative size-[22px] items-center justify-center">
          <View class="absolute" style={clean}><Icon name="git-branch" size={16} tone="ink" /></View>
          <View class="absolute" style={changed}><Icon name="git-branch" size={16} tone="warning" /></View>
          <Press at={0.48} style={{ left: -2, top: -2 }} />
        </View>
        <Icon name="terminal" size={15} tone="ink" />
        <Icon name="more-horizontal" size={15} tone="ink" />
      </Card>
      <View class="gap-2 px-1">
        <View class="self-end rounded-[14px] bg-accent px-3 py-1.5"><Text class="text-[12px] text-foreground">Fix the login page</Text></View>
        <View class="flex-row items-center gap-1.5" style={edited}>
          <Icon name="edit" size={12} tone="soft" />
          <Text class="text-[11px] text-muted-foreground">Edited login.tsx, added a test</Text>
        </View>
        <View class="flex-row items-center gap-1.5" style={running}>
          <View style={spin}><Icon name="sync" size={11} tone="meter" /></View>
          <Text class="text-[11px] text-muted-foreground">Running</Text>
        </View>
      </View>
      <Card class="absolute bottom-0 left-2 right-2 gap-1.5 rounded-b-none border border-b-0 border-border px-3 pb-3 pt-2" style={page}>
        <View class="h-[4px] w-[28px] self-center rounded-full bg-track" />
        <Text class="text-[12px] font-semibold text-foreground">Changes</Text>
        <View class="flex-row items-center gap-2">
          <GitTile mark="M" tone="warning" alpha={0.12} />
          <Text class="flex-1 font-mono text-[11px] font-semibold text-foreground">login.tsx</Text>
          <Text class="font-mono text-[10px]" style={{ color: color("add") }}>+18</Text>
          <Text class="font-mono text-[10px]" style={{ color: color("del") }}>−6</Text>
        </View>
        <View class="flex-row items-center gap-2">
          <GitTile mark="A" tone="add" alpha={0.13} />
          <Text class="flex-1 font-mono text-[11px] font-semibold text-foreground">login.test.tsx</Text>
          <Text class="font-mono text-[10px]" style={{ color: color("add") }}>+42</Text>
        </View>
      </Card>
    </View>
  );
}

/** Brain has a Worker's result: the Work's ring closes, it reads Done and leaves the list by itself. */
function WorkCloses() {
  const reply = loop(appear(0.22));
  const moving = loop([{ offset: 0, opacity: 1 }, { offset: 0.34, opacity: 1 }, { offset: 0.38, opacity: 0 }, { offset: 0.96, opacity: 0 }, { offset: 1, opacity: 1 }]);
  const closed = loop([{ offset: 0, opacity: 0 }, { offset: 0.34, opacity: 0 }, { offset: 0.38, opacity: 1 }, { offset: 0.96, opacity: 1 }, { offset: 1, opacity: 0 }]);
  const leaves = loop([{ offset: 0, opacity: 1, translateX: 0 }, { offset: 0.58, opacity: 1, translateX: 0 }, { offset: 0.68, opacity: 0, translateX: 30 }, { offset: 0.96, opacity: 0, translateX: 30 }, { offset: 1, opacity: 1, translateX: 0 }]);
  const rises = loop([{ offset: 0, translateY: 0 }, { offset: 0.66, translateY: 0 }, { offset: 0.76, translateY: -46 }, { offset: 0.96, translateY: -46 }, { offset: 1, translateY: 0 }]);
  const two = loop([{ offset: 0, opacity: 1 }, { offset: 0.66, opacity: 1 }, { offset: 0.7, opacity: 0 }, { offset: 0.96, opacity: 0 }, { offset: 1, opacity: 1 }]);
  const one = loop([{ offset: 0, opacity: 0 }, { offset: 0.66, opacity: 0 }, { offset: 0.7, opacity: 1 }, { offset: 0.96, opacity: 1 }, { offset: 1, opacity: 0 }]);
  const Slip = (props: { title: string; percent: number; style?: Record<string, unknown>; done?: { moving: Record<string, unknown>; closed: Record<string, unknown> } }) => (
    <View class="absolute left-0 right-0 h-[46px] flex-row items-center gap-2.5 px-3" style={props.style}>
      <View class="relative size-[32px] items-center justify-center">
        <View class="absolute inset-0" style={props.done?.moving}><ProgressHalo mark={() => ({ kind: "percent", percent: props.percent, tone: "moving" })} /></View>
        <If when={props.done}><View class="absolute inset-0" style={props.done!.closed}><ProgressHalo mark={() => ({ kind: "last" })} /></View></If>
        <View class="size-[24px] items-center justify-center rounded-full bg-muted"><Icon name="terminal" size={12} tone="ink" /></View>
      </View>
      <View class="flex-1 gap-0.5">
        <Text class="text-[12px] font-semibold text-foreground">{props.title}</Text>
        <View class="relative h-[13px]">
          <Text class="absolute text-[10px] text-muted-foreground" style={props.done?.moving}>Running</Text>
          <If when={props.done}><View class="absolute flex-row items-center gap-1" style={props.done!.closed}>
              <Icon name="check" size={10} tone="ok" />
              <Text class="text-[10px] text-muted-foreground">Done</Text>
            </View></If>
        </View>
      </View>
    </View>
  );
  return (
    <View class="w-[256px] gap-2">
      <View class="self-start" style={reply}><Text class="text-[12px] text-foreground">The login fix is live. Closing it.</Text></View>
      <Card class="gap-1 border border-border pt-2">
        <View class="flex-row items-center px-3">
          <Text class="flex-1 text-[12px] font-semibold text-foreground">Work</Text>
          <View class="relative h-[14px] w-[70px] items-end">
            <Text class="absolute text-[10px] text-muted-foreground" style={two}>2 running</Text>
            <Text class="absolute text-[10px] text-muted-foreground" style={one}>1 running</Text>
          </View>
        </View>
        <View class="relative h-[92px] overflow-hidden">
          <Slip title="Fix the login page" percent={70} style={{ top: 0, ...leaves }} done={{ moving, closed }} />
          <View class="absolute left-0 right-0 top-[46px] h-[46px]" style={rises}><Slip title="Write the release notes" percent={30} style={{ top: 0 }} /></View>
        </View>
      </Card>
    </View>
  );
}

/** A Calendar row: the time, the title over one quiet line, how it went at the end. */
function DayRow(props: { time: string; title: string; line?: string; warn?: boolean; end?: "done" | "failed" | "next"; dim?: boolean; style?: Record<string, unknown> }) {
  return (
    <View class="flex-row items-center gap-2 px-3 py-[5px]" style={props.style}>
      <Text class="w-[34px] text-[11px] text-muted-foreground" style={{ opacity: props.dim ? 0.55 : 1 }}>{props.time}</Text>
      <View class="flex-1" style={{ opacity: props.dim ? 0.55 : 1 }}>
        <Text class="text-[12px] font-semibold text-foreground">{props.title}</Text>
        <If when={props.line}>{(line) => <Text class={`text-[10px] ${props.warn ? "text-warning" : "text-muted-foreground"}`}>{line()}</Text>}</If>
      </View>
      <If when={props.end === "done"}><Icon name="check-circle" size={14} tone="ok" /></If>
      <If when={props.end === "failed"}><Icon name="alert-circle" size={14} tone="warning" /></If>
      <If when={props.end === "next"}><Icon name="chevron-right" size={13} tone="faint" /></If>
    </View>
  );
}

/** Calendar: today as a day, what ran and how it went above the now line, what is next below it. */
function CalendarDay() {
  const head = loop(appear(0.02, 4));
  const first = loop(appear(0.1, 6));
  const second = loop(appear(0.22, 6));
  const now = loop(appear(0.36, 0));
  const next = loop(appear(0.46, 6));
  return (
    <View class="w-[256px] gap-2">
      <View class="flex-row items-baseline justify-between px-1" style={head}>
        <Text class="text-[18px] font-bold text-foreground">3 today</Text>
        <Text class="text-[11px] text-muted-foreground">Sunday</Text>
      </View>
      <Card class="overflow-hidden border border-border py-1">
        <DayRow time="8:00" title="Send the weekly report" line="Done · Sent to the team" end="done" dim style={first} />
        <DayRow time="9:30" title="Back up the photos" line="Failed · the disk is full" warn end="failed" style={second} />
        <View class="h-[20px] flex-row items-center gap-2 px-3" style={now}>
          <Text class="w-[34px] text-[11px] font-bold text-foreground">10:44</Text>
          <View class="flex-1 flex-row items-center">
            <View class="rounded-full bg-foreground" style={{ width: 6, height: 6, marginRight: -3 }} />
            <View class="flex-1 bg-foreground" style={{ height: 1.5 }} />
          </View>
        </View>
        <DayRow time="11:30" title="Plan the launch" line="Reminder" end="next" style={next} />
      </Card>
    </View>
  );
}

/** Triggers: one row on Today says how many watch and when one needs you; a tap opens their own page. */
function TriggersPage() {
  const row = loop([{ offset: 0, opacity: 1, translateY: 0 }, { offset: 0.3, opacity: 1, translateY: 0 }, { offset: 0.38, opacity: 0, translateY: -8 }, { offset: 0.96, opacity: 0, translateY: -8 }, { offset: 1, opacity: 1, translateY: 0 }]);
  const page = loop([{ offset: 0, opacity: 0, translateY: 14 }, { offset: 0.34, opacity: 0, translateY: 14 }, { offset: 0.44, opacity: 1, translateY: 0 }, { offset: 0.92, opacity: 1, translateY: 0 }, { offset: 1, opacity: 0, translateY: 0 }]);
  const ask = loop(appear(0.5, 6));
  const rest = loop(appear(0.62, 6));
  const tile = (icon: IconName, seal?: boolean) => (
    <View class="size-[26px] items-center justify-center rounded-[8px] bg-tile">
      <Icon name={icon} size={14} tone="ink" />
      <If when={seal}><View class="absolute -right-0.5 -top-0.5 rounded-full border-2 border-card"><View class="size-[7px] rounded-full bg-seal" /></View></If>
    </View>
  );
  return (
    <View class="relative h-[150px] w-[256px]">
      <View class="absolute inset-x-0 top-0" style={row}>
        <View class="mb-2 px-1"><Text class="text-[18px] font-bold text-foreground">3 today</Text></View>
        <Card class="flex-row items-center gap-2 border border-border px-3 py-2">
          {tile("eye", true)}
          <View class="flex-1">
            <Text class="text-[12px] font-semibold text-foreground">Triggers</Text>
            <Text class="text-[10px] text-muted-foreground">18 watching<Text class="text-seal-ink">{" · 1 needs you"}</Text></Text>
          </View>
          <Icon name="chevron-right" size={13} tone="faint" />
          <Press at={0.24} style={{ right: 6, top: 14 }} />
        </Card>
      </View>
      <View class="absolute inset-x-0 top-0 gap-2" style={page}>
        <View class="px-1"><Text class="text-[18px] font-bold text-foreground">Triggers</Text></View>
        <Card class="gap-1.5 border border-border px-3 py-2" style={ask}>
          <View class="flex-row items-center gap-1.5">
            <View class="size-[7px] rounded-full bg-seal" />
            <Text class="flex-1 text-[12px] font-semibold text-foreground">Nightly build</Text>
            <Text class="text-[10px] text-seal-ink">2 h</Text>
          </View>
          <Text class="text-[10px] text-muted-foreground">Its check keeps failing.</Text>
          <View class="flex-row gap-1.5">
            <View class="rounded-full bg-accent px-2.5 py-1"><Text class="text-[10px] font-semibold text-foreground">Check now</Text></View>
            <View class="rounded-full bg-accent px-2.5 py-1"><Text class="text-[10px] font-semibold text-foreground">Pause</Text></View>
          </View>
        </Card>
        <Card class="overflow-hidden border border-border" style={rest}>
          <View class="flex-row items-center gap-2 px-3 py-1.5">
            {tile("eye")}
            <Text class="flex-1 text-[11px] text-foreground">Inbox zero</Text>
            <Text class="text-[10px] text-muted-foreground">noticed 3 times</Text>
          </View>
        </Card>
      </View>
    </View>
  );
}

/** Mewla for Mac: the cat in the menu bar, a click, and the window with what runs on the left and Brain on the right. */
function MacApp() {
  const window = loop(appear(0.3, 12));
  const reply = loop(appear(0.5, 4));
  return (
    <View class="relative h-[150px] w-[256px] gap-2 overflow-hidden">
      <View class="h-[20px] flex-row items-center gap-2 rounded-[8px] bg-card px-2.5">
        <Line width={28} strong />
        <Line width={22} />
        <Line width={22} />
        <View class="flex-1" />
        <View class="relative size-[16px] items-center justify-center">
          <Icon name="brain" size={13} tone="ink" />
          <Press at={0.16} style={{ left: -5, top: -5 }} />
        </View>
        <Line width={18} />
      </View>
      <Card class="flex-1 flex-row overflow-hidden border border-border" style={window}>
        <View class="w-[86px] gap-1.5 border-r border-border px-2 py-2">
          <View class="flex-row gap-1">
            <View class="size-[6px] rounded-full bg-seal" />
            <View class="size-[6px] rounded-full bg-track" />
            <View class="size-[6px] rounded-full bg-track" />
          </View>
          <View class="flex-row items-center gap-1.5"><Dot tone="seal" /><Line width={52} strong /></View>
          <View class="flex-row items-center gap-1.5"><Dot tone="ok" /><Line width={48} /></View>
          <View class="flex-row items-center gap-1.5"><Dot tone="ok" /><Line width={40} /></View>
          <View class="flex-row items-center gap-1.5"><Dot /><Line width={44} /></View>
        </View>
        <View class="flex-1 gap-2 p-2.5">
          <Text class="text-[11px] font-semibold text-foreground">Brain</Text>
          <View class="self-end rounded-[12px] bg-accent px-2.5 py-1"><Text class="text-[11px] text-foreground">Ship it tonight?</Text></View>
          <View class="gap-1.5" style={reply}>
            <Line width={120} />
            <Line width={96} />
          </View>
        </View>
      </Card>
    </View>
  );
}

/** A composer with the person's draft in it (and, when given, a chip above it). */
function Composer(props: { draft: string; muted?: boolean; children?: JSX.Element }) {
  return (
    <View class="gap-2 rounded-[18px] border border-border bg-card p-2">
      {props.children}
      <View class="flex-row items-center gap-2 pl-1">
        <Text class={`flex-1 text-[11px] ${props.muted ? "text-muted-foreground" : "text-foreground"}`}>{props.draft}</Text>
        <View class="size-[22px] items-center justify-center rounded-full bg-foreground"><Icon name="arrow-up" size={11} tone="canvas" /></View>
      </View>
    </View>
  );
}

/** Mewla for Mac: the window's close hides it, the Mewla stays in the Dock, and a click there brings the window back with the draft. */
function MacWindow() {
  const window = loop([
    { offset: 0, opacity: 1, scale: 1 },
    { offset: 0.24, opacity: 1, scale: 1 },
    { offset: 0.3, opacity: 0, scale: 0.94 },
    { offset: 0.56, opacity: 0, scale: 0.94 },
    { offset: 0.64, opacity: 1, scale: 1 },
    { offset: 1, opacity: 1, scale: 1 },
  ]);
  const Tile = (props: { mewla?: boolean }) => (
    <View class="items-center gap-[3px]">
      <View class={`size-[22px] items-center justify-center rounded-[6px] ${props.mewla ? "bg-foreground" : "bg-muted"}`}>
        <View style={{ opacity: props.mewla ? 1 : 0 }}><Icon name="paw" size={12} tone="canvas" /></View>
      </View>
      <View class={`size-[3px] rounded-full ${props.mewla ? "bg-foreground" : "bg-transparent"}`} />
    </View>
  );
  return (
    <View class="relative h-[150px] w-[256px]">
      <Card class="absolute left-[8px] right-[8px] top-0 h-[104px] gap-2 overflow-hidden border border-border p-2" style={window}>
        <View class="relative flex-row gap-1">
          <View class="size-[7px] rounded-full bg-seal" />
          <View class="size-[7px] rounded-full bg-track" />
          <View class="size-[7px] rounded-full bg-track" />
          <Press at={0.18} style={{ left: -10, top: -10 }} />
        </View>
        <View class="flex-1 justify-end">
          <Composer draft="Ship it tonight?" />
        </View>
      </Card>
      {/* The Dock: Mewla's tile with its running dot the whole time. */}
      <View class="absolute bottom-0 left-[62px] right-[62px] h-[36px] flex-row items-center justify-around rounded-[12px] bg-card px-2">
        <Tile />
        <View class="relative">
          <Tile mewla />
          <Press at={0.5} style={{ left: -2, top: -3 }} />
        </View>
        <Tile />
        <Tile />
      </View>
    </View>
  );
}

/** Mewla for Mac: a picture dragged out of a web page in the browser lands in the composer as a chip. */
function ImageDrop() {
  const drag = loop([
    { offset: 0, opacity: 0, translateX: 0, translateY: 0 },
    { offset: 0.14, opacity: 0, translateX: 0, translateY: 0 },
    { offset: 0.2, opacity: 0.9, translateX: 0, translateY: 0 },
    { offset: 0.48, opacity: 0.9, translateX: 10, translateY: 70 },
    { offset: 0.52, opacity: 0, translateX: 10, translateY: 70 },
    { offset: 1, opacity: 0, translateX: 10, translateY: 70 },
  ]);
  const chip = loop(appear(0.52, 4));
  const ready = loop([{ offset: 0, opacity: 0 }, { offset: 0.66, opacity: 0 }, { offset: 0.7, opacity: 1 }, { offset: 0.92, opacity: 1 }, { offset: 1, opacity: 0 }]);
  const uploading = loop(between(0.52, 0.66));
  return (
    <View class="relative h-[160px] w-[256px]">
      <View class="absolute left-0 top-0 w-[136px]">
        <Browser label="photos.example.com">
          <Picture w={110} h={24} radius={6} />
        </Browser>
      </View>
      <View class="absolute bottom-0 left-0 right-0">
        <Composer draft="Use this for the banner" muted>
          <View class="w-[132px] flex-row items-center gap-2 rounded-[10px] bg-muted px-2 py-1" style={chip}>
            <Picture w={22} h={22} radius={5} />
            <View class="flex-1 gap-0.5">
              <Text class="text-[10px] font-semibold text-foreground line-clamp-1">picture.png</Text>
              <View class="relative h-[11px]">
                <Text class="absolute text-[9px] text-muted-foreground" style={uploading}>Uploading</Text>
                <Text class="absolute text-[9px] text-muted-foreground" style={ready}>Ready</Text>
              </View>
            </View>
          </View>
        </Composer>
      </View>
      {/* The picture under the pointer, on its way from the page to the composer. */}
      <View class="absolute" style={{ left: 44, top: 30, ...drag }}>
        <Picture w={44} h={30} radius={6} />
        <View class="absolute size-[10px] rounded-full border-2 border-foreground" style={{ right: -4, bottom: -4 }} />
      </View>
    </View>
  );
}

/** A phone paired by address: a Session's HTML page opens inside Mewla, and two fingers zoom into it. */
function PageZoom() {
  const page = loop([
    { offset: 0, opacity: 0, scale: 1 },
    { offset: 0.06, opacity: 1, scale: 1 },
    { offset: 0.3, opacity: 1, scale: 1 },
    { offset: 0.6, opacity: 1, scale: 1.7 },
    { offset: 0.94, opacity: 1, scale: 1.7 },
    { offset: 1, opacity: 0, scale: 1.7 },
  ]);
  const finger = (dx: number, dy: number) => loop([
    { offset: 0, opacity: 0, translateX: 0, translateY: 0 },
    { offset: 0.26, opacity: 0, translateX: 0, translateY: 0 },
    { offset: 0.3, opacity: 0.8, translateX: 0, translateY: 0 },
    { offset: 0.6, opacity: 0.8, translateX: dx, translateY: dy },
    { offset: 0.66, opacity: 0, translateX: dx, translateY: dy },
    { offset: 1, opacity: 0, translateX: dx, translateY: dy },
  ]);
  const Bar = (props: { h: number; tone?: string }) => <View class={`w-[10px] rounded-[3px] ${props.tone ?? "bg-track"}`} style={{ height: props.h }} />;
  return (
    <Card class="h-[150px] w-[200px] overflow-hidden border border-border">
      <View class="flex-row items-center gap-1.5 border-b border-border px-3 py-1.5">
        <Icon name="chevron-left" size={12} tone="soft" />
        <Text class="flex-1 text-[11px] font-semibold text-foreground line-clamp-1">report.html</Text>
      </View>
      <View class="relative flex-1 overflow-hidden">
        <View class="absolute inset-0 gap-1.5 p-3" style={page}>
          <Line width={110} strong />
          <Line width={140} />
          <View class="flex-row items-end gap-1.5 pt-1">
            <Bar h={18} /><Bar h={30} /><Bar h={24} /><Bar h={40} tone="bg-seal" /><Bar h={28} /><Bar h={34} />
          </View>
          <Line width={120} />
        </View>
        <View class="absolute size-[16px] rounded-full bg-foreground" style={{ left: 84, top: 44, ...finger(-30, -18) }} />
        <View class="absolute size-[16px] rounded-full bg-foreground" style={{ left: 100, top: 54, ...finger(30, 18) }} />
      </View>
    </Card>
  );
}

/** A Session with hundreds of replies: one tap and its chat is there, full, at once. */
function LongChat() {
  const chat = loop(appear(0.22, 4));
  const rows = [86, 120, 64, 132, 100, 76, 118];
  return (
    <View class="relative h-[150px] w-[250px] gap-2">
      <Card class="relative">
        <SessionRow name="refactor" state="240 replies" />
        <Press at={0.12} style={{ right: 40, top: 4 }} />
      </Card>
      <Card class="flex-1 gap-1.5 overflow-hidden px-3 py-2" style={chat}>
        {rows.map((width, i) => (
          <View class={i % 3 === 1 ? "self-end" : "self-start"}>
            <Line width={width} strong={i % 3 === 1} />
          </View>
        ))}
      </Card>
    </View>
  );
}

/** A laptop: a file in Brain's thread opens in a pane on its right, with a close; the chat stays where it was. */
function PreviewBeside() {
  const pane = loop(appear(0.3, 0));
  const chat = loop([{ offset: 0, opacity: 1 }, { offset: 1, opacity: 1 }]);
  return (
    <Card class="h-[150px] w-[264px] flex-row overflow-hidden border border-border">
      <View class="flex-1 justify-end gap-1.5 border-r border-border p-2" style={chat}>
        <Line width={90} /><Line width={110} />
        <View class="relative flex-row items-center gap-1.5 rounded-[8px] bg-background p-1.5">
          <Icon name="document-text" size={12} tone="soft" />
          <Line width={56} strong />
          <Press at={0.2} style={{ right: 6, top: 0 }} />
        </View>
        <View class="h-[14px] rounded-full border border-border" />
      </View>
      <View class="relative w-[128px] gap-1.5 p-2" style={pane}>
        <View class="flex-row items-center gap-1.5">
          <View class="flex-1"><Line width={50} strong /></View>
          <Icon name="close-circle" size={12} tone="soft" />
        </View>
        <View class="h-[52px] rounded-[6px] bg-track" />
        <Line width={96} /><Line width={78} /><Line width={88} />
      </View>
    </Card>
  );
}

/** A desktop window: the toolbar's sidebar buttons hide the left pane, then the right; each comes back as it was. */
function PaneToggles() {
  const gone = (from: number, to: number): MotionFrame[] => [
    { offset: 0, opacity: 1 }, { offset: from, opacity: 1 }, { offset: from + 0.04, opacity: 0 },
    { offset: to, opacity: 0 }, { offset: to + 0.04, opacity: 1 }, { offset: 1, opacity: 1 },
  ];
  const left = loop(gone(0.16, 0.78));
  const right = loop(gone(0.42, 0.86));
  return (
    <Card class="relative h-[150px] w-[264px] flex-row overflow-hidden border border-border">
      <View class="w-[66px] gap-1.5 border-r border-border bg-background px-2 pb-2 pt-7" style={left}>
        <Line width={44} strong /><Line width={38} /><Line width={46} /><Line width={34} />
      </View>
      <View class="flex-1 justify-end gap-1.5 p-2 pt-7">
        <Line width={90} /><Line width={70} strong /><Line width={84} />
        <View class="h-[14px] rounded-full border border-border" />
      </View>
      <View class="w-[78px] gap-1.5 border-l border-border p-2 pt-7" style={right}>
        <View class="h-[40px] rounded-[6px] bg-track" />
        <Line width={60} /><Line width={48} />
      </View>
      {/* The two toggles stay where they are while their panes come and go. */}
      <View class="absolute left-[6px] top-[5px]"><Icon name="sidebar-left" size={14} tone="soft" /></View>
      <View class="absolute right-[6px] top-[5px]"><Icon name="sidebar-right" size={14} tone="soft" /></View>
      <Press at={0.12} style={{ left: 0, top: -1 }} />
      <Press at={0.38} style={{ right: 0, top: -1 }} />
    </Card>
  );
}

/**
 * Brain's sideways swipes on a phone (0.4.88, sides swapped 0.4.90): a finger moving right pulls the chat aside and the
 * cat shows at the left (its page comes in from there, where the cat is); moving left, Work's mark (its state's dot)
 * shows at the right, where its control is. Rests pulled left, Work's mark full.
 */
function SideSwipe() {
  const PULL = 40;
  const page = loop([
    { offset: 0, translateX: 0 }, { offset: 0.1, translateX: 0 }, { offset: 0.3, translateX: PULL }, { offset: 0.38, translateX: PULL },
    { offset: 0.46, translateX: 0 }, { offset: 0.56, translateX: 0 }, { offset: 0.76, translateX: -PULL }, { offset: 0.92, translateX: -PULL },
    { offset: 1, translateX: 0 },
  ]);
  const finger = loop([
    { offset: 0, opacity: 0, translateX: 0 }, { offset: 0.1, opacity: 0.9, translateX: 0 }, { offset: 0.3, opacity: 0.9, translateX: PULL },
    { offset: 0.36, opacity: 0, translateX: PULL }, { offset: 0.5, opacity: 0, translateX: 0 }, { offset: 0.56, opacity: 0.9, translateX: 0 },
    { offset: 0.76, opacity: 0.9, translateX: -PULL }, { offset: 0.82, opacity: 0, translateX: -PULL }, { offset: 1, opacity: 0, translateX: -PULL },
  ]);
  const cat = loop(between(0.2, 0.4));
  const work = loop(between(0.66, 0.92));
  const Mark = (props: { icon?: IconName }) => (
    <View class="h-[20px] min-w-[26px] items-center justify-center rounded-full bg-card px-1.5">
      <If when={props.icon} else={<View class="size-[6px] rounded-full bg-seal" />}>{(icon) => <Icon name={icon()} size={14} tone="ink" />}</If>
    </View>
  );
  return (
    <View class="relative h-[176px] w-[112px] overflow-hidden rounded-[18px] border border-border bg-muted">
      <View class="absolute bottom-0 left-[7px] top-0 justify-center" style={cat}><Mark icon="paw" /></View>
      <View class="absolute bottom-0 right-[7px] top-0 justify-center" style={work}><Mark /></View>
      <View class="absolute inset-0 justify-end gap-1.5 bg-background p-2 pt-7" style={page}>
        <View class="absolute left-2 right-2 top-2 h-[14px] flex-row items-center gap-1 rounded-full bg-card px-1.5"><Icon name="paw" size={8} tone="soft" /><Line width={20} strong /></View>
        <View class="items-end"><Line width={52} strong /></View>
        <Line width={78} /><Line width={64} /><Line width={72} />
        <View class="items-end"><Line width={40} strong /></View>
        <Line width={70} /><Line width={56} />
        <View class="h-[14px] rounded-full border border-border bg-card" />
      </View>
      <View class="absolute left-[43px] top-[78px] size-[22px] rounded-full border-2 border-foreground" style={{ ...finger, pointerEvents: "none" }} />
    </View>
  );
}

/**
 * Mewla for Mac's layout (0.4.87): a left pane that lists Work, Brain's chat in the middle, and a pressed Work opening
 * in the inspector beside the chat (the chat stays); then the pane folds into the rail of counts.
 */
function MacInspector() {
  const inspector = loop(appear(0.22, 0));
  const pane = loop([
    { offset: 0, opacity: 1 }, { offset: 0.6, opacity: 1 }, { offset: 0.64, opacity: 0 }, { offset: 0.9, opacity: 0 }, { offset: 0.94, opacity: 1 }, { offset: 1, opacity: 1 },
  ]);
  const rail = loop(between(0.62, 0.9));
  const Row = (props: { strong?: boolean; tone?: "ok" | "seal" | "soft" }) => (
    <View class={`flex-row items-center gap-1 rounded-[5px] px-1 py-[3px] ${props.strong ? "bg-muted" : ""}`}>
      <Dot tone={props.tone} /><Line width={30} strong={props.strong} />
    </View>
  );
  return (
    <Card class="relative h-[150px] w-[264px] flex-row overflow-hidden border border-border">
      <View class="w-[62px] gap-1 border-r border-border bg-background px-1.5 pb-2 pt-6">
        <View style={pane}>
          <Row tone="seal" /><Row strong tone="ok" /><Row tone="ok" /><Row />
        </View>
        {/* Folded: the rail's counts where the pane was. */}
        <View class="absolute left-0 top-6 w-[20px] items-center gap-2" style={rail}>
          <Icon name="running" size={10} tone="soft" /><Icon name="waiting" size={10} tone="soft" />
        </View>
        <Press at={0.16} style={{ left: 16, top: 34 }} />
      </View>
      <View class="flex-1 justify-end gap-1.5 p-2 pt-6">
        <Line width={70} /><Line width={56} strong /><Line width={64} />
        <View class="h-[14px] rounded-full border border-border" />
      </View>
      <View class="w-[86px] gap-1.5 border-l border-border p-2 pt-6" style={inspector}>
        <View class="flex-row items-center gap-1"><Icon name="inner-arc" size={10} tone="soft" /><Line width={46} strong /></View>
        <Line width={66} /><Line width={54} />
        <View class="h-[30px] rounded-[6px] bg-track" />
      </View>
      <View class="absolute left-[6px] top-[6px] flex-row gap-1"><Dot tone="seal" /><Dot /><Dot /></View>
    </Card>
  );
}

/** Mewla for Mac's one Settings window (0.4.87): ⌘, opens it, its sections in the sidebar, the soft gear in the key. */
function MacSettings() {
  const window = loop(appear(0.3, 4));
  const key = loop([{ offset: 0, scale: 1 }, { offset: 0.18, scale: 1 }, { offset: 0.22, scale: 0.9 }, { offset: 0.26, scale: 1 }, { offset: 1, scale: 1 }]);
  const Section = (props: { icon: IconName; on?: boolean; width: number }) => (
    <View class={`flex-row items-center gap-1 rounded-[5px] px-1 py-[3px] ${props.on ? "bg-muted" : ""}`}>
      <Icon name={props.icon} size={9} tone="soft" /><Line width={props.width} strong={props.on} />
    </View>
  );
  return (
    <View class="relative h-[150px] w-[264px] items-center">
      <View class="flex-row items-center gap-1 rounded-[8px] bg-card px-2 py-1" style={key}>
        <Text class="text-[12px] font-semibold text-foreground">⌘ ,</Text>
      </View>
      <Card class="mt-2 h-[112px] w-[232px] flex-row overflow-hidden border border-border" style={window}>
        <View class="w-[78px] gap-1 border-r border-border bg-background px-1.5 pt-5">
          <View class="absolute left-[6px] top-[6px] flex-row gap-1"><Dot tone="seal" /><Dot /><Dot /></View>
          <Section icon="settings" on width={34} /><Section icon="link" width={40} /><Section icon="sessions" width={30} /><Section icon="shield-check" width={44} />
        </View>
        <View class="flex-1 gap-2 p-2 pt-5">
          <View class="h-[18px] flex-row items-center justify-between rounded-[6px] bg-background px-1.5"><Line width={44} /><View class="h-[9px] w-[16px] rounded-full bg-track" /></View>
          <View class="h-[18px] flex-row items-center justify-between rounded-[6px] bg-background px-1.5"><Line width={36} /><Line width={28} /></View>
          <View class="h-[18px] flex-row items-center justify-between rounded-[6px] bg-background px-1.5"><Line width={52} /><Icon name="chevron-right" size={8} tone="soft" /></View>
        </View>
      </Card>
    </View>
  );
}

/** The icons of 0.4.87 and their motion: running turns, waiting breathes, a done step draws its check, the soft gear. */
function IconMotion() {
  const breathe = loop([{ offset: 0, scale: 1, opacity: 0.65 }, { offset: 0.5, scale: 1.08, opacity: 1 }, { offset: 1, scale: 1, opacity: 0.65 }], 2400);
  const turn = loop([{ offset: 0, rotate: 0 }, { offset: 1, rotate: 360 }], 2400);
  const check = loop(appear(0.3, 0));
  const Tile = (props: { children: JSX.Element; label: string }) => (
    <View class="items-center gap-1.5">
      <View class="size-[48px] items-center justify-center rounded-[12px] bg-card">{props.children}</View>
      <Text class="text-[10px] text-muted-foreground">{props.label}</Text>
    </View>
  );
  return (
    <View class="w-[264px] flex-row justify-between px-2">
      <Tile label="Running"><View style={turn}><Icon name="running" size={24} tone="ink" /></View></Tile>
      <Tile label="Waiting"><View style={breathe}><Icon name="waiting" size={24} tone="ink" /></View></Tile>
      <Tile label="Done">
        <View class="relative"><Icon name="circle" size={24} tone="faint" /><View class="absolute inset-0" style={check}><Icon name="check-circle" size={24} tone="ink" /></View></View>
      </Tile>
      <Tile label="Settings"><Icon name="settings" size={24} tone="ink" /></Tile>
    </View>
  );
}

/** The tool Ledger: a run of calls is one line with its time; pressed, its steps, each with its result, one failed. */
function ToolLedger() {
  const steps = loop(appear(0.3, 4));
  const rows = [{ width: 92, end: 26 }, { width: 70, end: 34, failed: true }, { width: 104, end: 22 }];
  return (
    <Card class="h-[150px] w-[250px] gap-2 px-3 py-2.5">
      <Line width={150} strong />
      <View class="relative flex-row items-center gap-2">
        <View class="size-[8px] rounded-[2px] bg-track" />
        <Line width={120} />
        <View class="flex-1" />
        <Line width={24} />
        <Press at={0.18} style={{ right: 8, top: -4 }} />
      </View>
      <View class="ml-1 gap-2 border-l border-border pl-3" style={steps}>
        {rows.map((row) => (
          <View class="flex-row items-center gap-2">
            <View class={`size-[7px] rounded-full ${row.failed ? "bg-del" : "bg-track"}`} />
            <Line width={row.width} />
            <View class="flex-1" />
            <View class={`h-[5px] rounded-full ${row.failed ? "bg-del" : "bg-track"}`} style={{ width: row.end }} />
          </View>
        ))}
      </View>
      <Line width={130} strong />
    </Card>
  );
}

/** Claude Code and Codex on a Provider of another API; the Provider fails and its Fallback answers. */
function AnyProvider() {
  const toMain = loop(between(0.08, 0.5));
  const mainOk = loop(between(0.08, 0.5));
  const mainDown = loop([{ offset: 0, opacity: 0 }, { offset: 0.5, opacity: 0 }, { offset: 0.56, opacity: 1 }, { offset: 0.94, opacity: 1 }, { offset: 1, opacity: 0 }]);
  const toBackup = loop(between(0.56, 0.94));
  const Chip = (props: { name: string }) => (
    <View class="flex-row items-center gap-1.5 rounded-[10px] bg-background px-2 py-1.5">
      <Icon name="terminal" size={12} tone="soft" />
      <Text class="text-[11px] font-semibold text-foreground">{props.name}</Text>
    </View>
  );
  const Row = (props: { name: string; children?: JSX.Element }) => (
    <View class="relative flex-row items-center gap-1.5 rounded-[10px] border border-border px-2 py-1.5">
      <Text class="flex-1 text-[11px] text-foreground">{props.name}</Text>
      {props.children}
    </View>
  );
  return (
    <Card class="h-[150px] w-[264px] flex-row items-center justify-between px-3">
      <View class="w-[100px] gap-3">
        <Chip name="Claude Code" />
        <Chip name="Codex" />
      </View>
      <View class="relative h-[90px] w-[28px]">
        <View class="absolute left-0 right-0 top-[18px] h-[2px] rounded-full bg-foreground opacity-60" style={toMain} />
        <View class="absolute left-0 right-0 top-[70px] h-[2px] rounded-full bg-foreground opacity-60" style={toBackup} />
      </View>
      <View class="w-[96px] gap-8">
        <Row name="Provider">
          <View class="size-[7px] rounded-full bg-add" style={mainOk} />
          <View class="absolute right-2 size-[7px] rounded-full bg-del" style={mainDown} />
        </Row>
        <Row name="Fallback">
          <Dot tone="ok" />
        </Row>
      </View>
    </Card>
  );
}

/** Add Provider: a model server running on the computer comes first and is added without a key; vendors below. */
function ProviderPresets() {
  const added = loop(appear(0.34, 0));
  const Row = (props: { name: string; glyph: IconName; children?: JSX.Element }) => (
    <View class="relative flex-row items-center gap-2 px-2.5 py-[3px]">
      <View class="size-[18px] items-center justify-center rounded-[5px] bg-track"><Icon name={props.glyph} size={11} tone="soft" /></View>
      <Text class="flex-1 text-[11px] text-foreground">{props.name}</Text>
      {props.children}
    </View>
  );
  return (
    <Card class="h-[150px] w-[250px] gap-1 py-2.5">
      <View class="px-2.5"><Line width={70} /></View>
      <Row name="Ollama" glyph="desktop">
        <View class="flex-row items-center gap-1" style={added}>
          <Dot tone="ok" />
          <Text class="text-[10px] text-muted-foreground">Added</Text>
        </View>
        <Press at={0.2} style={{ left: 2, top: 0 }} />
      </Row>
      <View class="mt-1.5 px-2.5"><Line width={56} /></View>
      <Row name="Kimi" glyph="key" />
      <Row name="GLM" glyph="key" />
      <Row name="MiniMax" glyph="key" />
    </Card>
  );
}

/** A Provider's page: its tiles, and a request coming in at the top of its recent ones with its tokens and cost. */
function ProviderUsage() {
  const fresh = loop(appear(0.3, -6));
  const Tile = (props: { label: string; value: string }) => (
    <View class="flex-1 gap-0.5 rounded-[10px] bg-background px-2 py-1.5">
      <Text class="text-[9px] font-semibold text-muted-foreground">{props.label}</Text>
      <Text class="text-[14px] font-bold text-foreground" style={{ fontVariant: ["tabular-nums"] }}>{props.value}</Text>
    </View>
  );
  const Request = (props: { cost: string; style?: Record<string, unknown> }) => (
    <View class="flex-row items-center gap-2" style={props.style}>
      <Icon name="terminal" size={11} tone="soft" />
      <View class="flex-1 gap-1"><Line width={62} strong /><Line width={96} /></View>
      <Text class="text-[10px] text-muted-foreground" style={{ fontVariant: ["tabular-nums"] }}>{props.cost}</Text>
    </View>
  );
  return (
    <Card class="h-[150px] w-[250px] gap-2 px-2.5 py-2.5">
      <View class="flex-row gap-1.5">
        <Tile label="Cost" value="$1.84" />
        <Tile label="Tokens" value="1.5M" />
        <Tile label="Requests" value="38" />
      </View>
      <Request cost="$0.04" style={fresh} />
      <Request cost="$0.02" />
      <View class="flex-row items-center gap-2">
        <Icon name="warning" size={11} tone="soft" />
        <View class="flex-1"><Line width={110} /></View>
        <View class="size-[7px] rounded-full bg-del" />
      </View>
    </Card>
  );
}

/** Stats: where the time went, by project with each share, then the week by hour lighting up. */
function StatsWhere() {
  const rows = [["Kite", "34%", 1, "$480"], ["Atlas", "21%", 0.62, "$300"], ["Brain", "15%", 0.44, "$210"]] as const;
  const heat = loop(appear(0.45, 4));
  return (
    <Card class="h-[150px] w-[250px] gap-1.5 px-2.5 py-2.5">
      <View class="h-[6px] flex-row gap-[2px] overflow-hidden rounded-full">
        {[0.34, 0.21, 0.15, 0.12].map((share, i) => <View style={{ flex: share, backgroundColor: withAlpha(color("meter"), 1 - i * 0.2) }} />)}
        <View class="bg-track" style={{ flex: 0.18 }} />
      </View>
      {rows.map(([name, share, bar, cost]) => (
        <View class="flex-row items-center gap-2">
          <View class="flex-1"><Text class="text-[10px] font-semibold text-foreground">{name}</Text><Text class="text-[8px] text-muted-foreground">{share}</Text></View>
          <View class="h-[3px] w-[44px] overflow-hidden rounded-full bg-track"><View class="h-full rounded-full" style={{ width: `${bar * 100}%`, backgroundColor: color("meter") }} /></View>
          <Text class="w-[30px] text-right text-[9px] text-muted-foreground" style={{ fontVariant: ["tabular-nums"] }}>{cost}</Text>
        </View>
      ))}
      <View class="gap-[2px]" style={heat}>
        {[0, 1, 2].map((day) => (
          <View class="flex-row gap-[2px]">
            {Array.from({ length: 24 }, (_, hour) => {
              const level = hour < 7 ? 0.25 : hour > 12 && hour < 23 ? (day === 1 && hour === 21 ? 1 : 0.7) : 0.45;
              return <View class="size-[7px] rounded-[2px]" style={{ backgroundColor: withAlpha(color("meter"), level) }} />;
            })}
          </View>
        ))}
      </View>
    </Card>
  );
}

/** Mail: an agent's own address, a sign-up's mail arriving at it, and the code read out of it. */
function MailCode() {
  const arrives = loop(appear(0.25, -6));
  const code = loop(appear(0.5));
  return (
    <Card class="h-[150px] w-[250px] gap-2 px-2.5 py-2.5">
      <View class="flex-row items-center gap-2 rounded-[10px] bg-background px-2 py-1.5">
        <Icon name="at" size={12} tone="soft" />
        <Text class="text-[11px] font-semibold text-foreground">signup-ab3k9q@mewlamail.com</Text>
      </View>
      <View class="flex-row items-center gap-2 px-1" style={arrives}>
        <View class="size-[7px] rounded-full bg-primary" />
        <View class="flex-1 gap-1"><Line width={92} strong /><Line width={140} /></View>
      </View>
      <View class="flex-row items-center gap-2 self-start rounded-[10px] bg-primary/15 px-2.5 py-1.5" style={code}>
        <Icon name="key" size={12} tone="ink" />
        <Text class="text-[15px] font-bold tracking-widest text-foreground" style={{ fontVariant: ["tabular-nums"] }}>482913</Text>
      </View>
    </Card>
  );
}

/** Find in Brain: the word is typed, its hit lights in the thread, and the stepper counts the others. */
function FindBrain() {
  const typed = loop([{ offset: 0, opacity: 0 }, { offset: 0.14, opacity: 0 }, { offset: 0.2, opacity: 1 }, { offset: 1, opacity: 1 }]);
  const lit = loop([{ offset: 0, opacity: 0 }, { offset: 0.34, opacity: 0 }, { offset: 0.4, opacity: 1 }, { offset: 1, opacity: 1 }]);
  const count = loop([{ offset: 0, opacity: 0 }, { offset: 0.36, opacity: 0 }, { offset: 0.42, opacity: 1 }, { offset: 1, opacity: 1 }]);
  const hint = loop([{ offset: 0, opacity: 1 }, { offset: 0.14, opacity: 1 }, { offset: 0.2, opacity: 0 }, { offset: 1, opacity: 0 }]);
  const thread = loop(appear(0.02, 4));
  return (
    <View class="w-[256px] gap-2">
      <Card class="flex-row items-center gap-2 border border-border px-3 py-2">
        <Icon name="search" size={14} tone="soft" />
        <View class="relative h-[16px] flex-1 justify-center">
          <Text class="absolute text-[12px] text-faint" style={hint}>Find</Text>
          <Text class="absolute text-[12px] font-semibold text-foreground" style={typed}>invoice</Text>
        </View>
        <Text class="text-[11px] text-muted-foreground" style={count}>1 of 4</Text>
      </Card>
      <Card class="gap-2 px-3 py-3" style={thread}>
        <View class="self-start"><Line width={120} /></View>
        <View class="self-end"><Line width={84} strong /></View>
        <View class="relative self-start rounded-[8px] px-2 py-1.5">
          <View class="absolute inset-0 rounded-[8px] bg-accent" style={lit} />
          <Text class="text-[12px] text-foreground">Sent the <Text class="font-semibold">invoice</Text> to Ana</Text>
        </View>
        <View class="self-start"><Line width={96} /></View>
        <View class="self-end"><Line width={110} strong /></View>
      </Card>
    </View>
  );
}

/** Brain's reply typing out: the words come one after another while it is written, and the row stays where it is. */
function LiveReply() {
  const words = ["Here", "is", "the", "plan", "for", "today:", "first", "the", "release,", "then", "the", "notes."];
  const word = (index: number) => {
    const from = 0.12 + (index / words.length) * 0.6;
    return loop([{ offset: 0, opacity: 0 }, { offset: from, opacity: 0 }, { offset: from + 0.03, opacity: 1 }, { offset: 1, opacity: 1 }]);
  };
  const asked = loop(appear(0.02, 6));
  return (
    <View class="w-[256px] gap-2">
      <View class="self-end rounded-[14px] bg-accent px-3 py-2" style={asked}>
        <Text class="text-[12px] text-foreground">What is on today?</Text>
      </View>
      <Card class="px-3 py-3">
        <View class="flex-row flex-wrap gap-x-[4px]">
          {words.map((w, index) => (
            <Text class="text-[12px] text-foreground" style={word(index)}>{w}</Text>
          ))}
        </View>
      </Card>
    </View>
  );
}

/** A reply, then the composer offering the next prompt in grey: pressed, it is the field's text and Send lights. */
function SuggestedNext() {
  const grey = loop([{ offset: 0, opacity: 0 }, { offset: 0.18, opacity: 0 }, { offset: 0.26, opacity: 1 }, { offset: 0.56, opacity: 1 }, { offset: 0.58, opacity: 0 }, { offset: 1, opacity: 0 }]);
  const filled = loop([{ offset: 0, opacity: 0 }, { offset: 0.56, opacity: 0 }, { offset: 0.6, opacity: 1 }, { offset: 0.92, opacity: 1 }, { offset: 1, opacity: 0 }]);
  return (
    <View class="w-[256px] gap-2">
      <Card class="px-3 py-3" style={loop(appear(0.02, 6))}>
        <Text class="text-[12px] text-foreground">The readme is in.</Text>
      </Card>
      <Card class="flex-row items-center gap-2 rounded-full py-1.5 pl-3 pr-1.5">
        <View class="relative min-w-0 flex-1">
          <Text class="text-[12px] text-faint" style={grey}>Now add a license</Text>
          <View class="absolute inset-0" style={filled}><Text class="text-[12px] text-foreground">Now add a license</Text></View>
          <Press at={0.48} style={{ left: 40, top: -5 }} />
        </View>
        <View class="size-[22px] items-center justify-center rounded-full bg-background">
          <Icon name="arrow-up" size={12} tone="faint" />
          <View class="absolute inset-0 items-center justify-center rounded-full bg-primary" style={filled}><Icon name="arrow-up" size={12} tone="canvas" /></View>
        </View>
      </Card>
    </View>
  );
}

/** The cat held on a phone's header: the computers come up under the finger, which slides to one, and the header is that one's. */
function ComputerSwitch() {
  const list = loop([{ offset: 0, opacity: 0, scale: 0.94 }, { offset: 0.16, opacity: 0, scale: 0.94 }, { offset: 0.22, opacity: 1, scale: 1 }, { offset: 0.62, opacity: 1, scale: 1 }, { offset: 0.66, opacity: 0, scale: 1 }, { offset: 1, opacity: 0, scale: 1 }]);
  const well = loop([{ offset: 0, translateY: 0 }, { offset: 0.36, translateY: 0 }, { offset: 0.46, translateY: 32 }, { offset: 1, translateY: 32 }]);
  const finger = loop([{ offset: 0, opacity: 0, translateY: 0 }, { offset: 0.08, opacity: 0.9, translateY: 0 }, { offset: 0.36, opacity: 0.9, translateY: 0 }, { offset: 0.46, opacity: 0.9, translateY: 32 }, { offset: 0.62, opacity: 0.9, translateY: 32 }, { offset: 0.68, opacity: 0, translateY: 32 }, { offset: 1, opacity: 0, translateY: 32 }]);
  const before = loop([{ offset: 0, opacity: 1 }, { offset: 0.62, opacity: 1 }, { offset: 0.66, opacity: 0 }, { offset: 0.98, opacity: 0 }, { offset: 1, opacity: 1 }]);
  const after = loop([{ offset: 0, opacity: 0 }, { offset: 0.62, opacity: 0 }, { offset: 0.68, opacity: 1 }, { offset: 0.98, opacity: 1 }, { offset: 1, opacity: 0 }]);
  const Computer = (props: { name: string }) => (
    <View class="h-[32px] flex-row items-center gap-2 px-2.5">
      <Icon name="desktop" size={14} tone="ink" />
      <Text class="text-[12px] font-semibold text-foreground">{props.name}</Text>
    </View>
  );
  return (
    <View class="relative h-[128px] w-[240px]">
      <Card class="h-[44px] flex-row items-center gap-2 rounded-full px-3">
        <Icon name="desktop" size={18} tone="ink" />
        <View class="relative h-[30px] flex-1">
          <Text class="text-[12px] font-bold text-foreground">Brain</Text>
          <Text class="absolute top-[15px] text-[11px] text-muted-foreground" style={before}>workbench</Text>
          <Text class="absolute top-[15px] text-[11px] text-muted-foreground" style={after}>studio</Text>
        </View>
      </Card>
      <Card class="absolute left-0 top-[4px] w-[150px] overflow-hidden border border-border p-1" style={list}>
        <View class="absolute left-1 right-1 top-1 h-[32px] rounded-[9px] bg-foreground/12" style={well} />
        <Computer name="laptop" />
        <Computer name="studio" />
        <Computer name="homelab" />
      </Card>
      <View class="absolute left-[9px] top-[8px] size-[26px] rounded-full border-2 border-foreground" style={{ ...finger, pointerEvents: "none" }} />
    </View>
  );
}

/**
 * Brain's menu › Model on a Codex Brain (rows as `BRAIN_MENU_LABELS` draws them): the Model row shows its model and
 * effort (GPT-6.3-Astra starts on Low); pressed, its Effort list, where High is picked, and the row says High (the next
 * reply runs on it).
 */
function ModelEffort() {
  const list = loop([{ offset: 0, opacity: 0, translateY: -6 }, { offset: 0.22, opacity: 0, translateY: -6 }, { offset: 0.3, opacity: 1, translateY: 0 }, { offset: 0.92, opacity: 1, translateY: 0 }, { offset: 1, opacity: 0, translateY: 0 }]);
  const before = loop([{ offset: 0, opacity: 1 }, { offset: 0.56, opacity: 1 }, { offset: 0.6, opacity: 0 }, { offset: 0.96, opacity: 0 }, { offset: 1, opacity: 1 }]);
  const after = loop([{ offset: 0, opacity: 0 }, { offset: 0.58, opacity: 0 }, { offset: 0.62, opacity: 1 }, { offset: 0.96, opacity: 1 }, { offset: 1, opacity: 0 }]);
  const Row = (props: { label: string; children?: JSX.Element }) => (
    <View class="flex-row items-center gap-2 rounded-[10px] px-2.5 py-1">
      <Text class="text-[12px] text-foreground">{props.label}</Text>
      <View class="flex-1" />
      {props.children}
    </View>
  );
  const Effort = (props: { label: string; check?: Record<string, unknown> }) => (
    <View class="flex-row items-center rounded-[10px] px-2.5 py-1">
      <Text class="flex-1 text-[12px] text-foreground">{props.label}</Text>
      <If when={props.check}><View style={props.check}><Icon name="check" size={13} tone="ink" /></View></If>
    </View>
  );
  return (
    <View class="relative h-[150px] w-[250px]">
      <Card class="relative gap-0.5 border border-border p-1">
        <Row label="Browse workspace" />
        <Row label="Model">
          <View class="relative h-[14px] w-[124px]">
            <Text class="absolute right-0 text-[11px] text-muted-foreground" style={before}>GPT-6.3-Astra · Low</Text>
            <Text class="absolute right-0 text-[11px] font-semibold text-foreground" style={after}>GPT-6.3-Astra · High</Text>
          </View>
        </Row>
        <Row label="New chat" />
        <Press at={0.12} style={{ left: 18, top: 27 }} />
      </Card>
      <Card class="absolute right-0 top-[46px] w-[150px] gap-0.5 border border-border p-1" style={list}>
        <View class="px-2.5 pb-0.5 pt-1"><Text class="text-[11px] font-semibold text-muted-foreground">Effort</Text></View>
        <Effort label="Low" check={before} />
        <Effort label="Medium" />
        <Effort label="High" check={after} />
        <Press at={0.5} style={{ left: 40, top: 76 }} />
      </Card>
    </View>
  );
}

/** The home-screen widget: it is stretched taller and shows one more row of Work. */
function LiveWidget() {
  const row = (from: number) => loop([{ offset: 0, opacity: 0 }, { offset: from, opacity: 0 }, { offset: from + 0.08, opacity: 1 }, { offset: 1, opacity: 1 }]);
  const rows = [
    { title: "Which branch should I ship?", line: "Answer", at: 0, ask: true },
    { title: "Release notes", line: "Writing the summary", at: 0 },
    { title: "Fix the sync test", line: "Running the suite", at: 0.34 },
  ];
  return (
    <View class="w-[220px] gap-2">
      <Card class="gap-1.5 border border-border px-3 py-2.5">
        <Text class="text-[12px] font-semibold text-foreground">1 needs you · 3 running</Text>
        {rows.map((r) => (
          <View class="gap-[2px] rounded-[8px] px-1 py-1" style={row(r.at)}>
            <Text class={`text-[12px] ${r.ask ? "font-semibold" : ""} text-foreground`}>{r.title}</Text>
            <Text class="text-[10px] text-muted-foreground">{r.line}</Text>
          </View>
        ))}
      </Card>
    </View>
  );
}

/** Extensions, Phone: one kind connected with a tap, another beside it, then a question about the first in chat. */
function PhoneKinds(props: { tapped: [IconName, string]; other: [IconName, string]; question: string }) {
  const before = loop([{ offset: 0, opacity: 1 }, { offset: 0.34, opacity: 1 }, { offset: 0.4, opacity: 0 }, { offset: 0.95, opacity: 0 }, { offset: 1, opacity: 1 }]);
  const after = loop([{ offset: 0, opacity: 0 }, { offset: 0.34, opacity: 0 }, { offset: 0.4, opacity: 1 }, { offset: 0.95, opacity: 1 }, { offset: 1, opacity: 0 }]);
  const asked = loop(appear(0.52, 6));
  const tile = (icon: IconName, name: string) => (
    <>
      <View class="size-[22px] items-center justify-center rounded-[7px] bg-muted"><Icon name={icon} size={13} tone="ink" /></View>
      <Text class="flex-1 text-[12px] font-semibold text-foreground">{name}</Text>
    </>
  );
  const connect = <View class="rounded-full bg-muted px-2.5 py-1"><Text class="text-[10px] font-semibold text-foreground">Connect</Text></View>;
  return (
    <View class="w-[256px] gap-2">
      <Card class="border border-border py-1">
        <View class="relative h-[38px] flex-row items-center gap-2.5 px-3">
          {tile(...props.tapped)}
          <View style={before}>{connect}</View>
          <View class="absolute flex-row items-center gap-1.5" style={{ right: 12, ...after }}><Dot tone="ok" /><Text class="text-[11px] text-muted-foreground">All</Text></View>
          <Press at={0.3} style={{ right: 26, top: 6 }} />
        </View>
        <View class="h-[38px] flex-row items-center gap-2.5 px-3">
          {tile(...props.other)}
          <View class="rounded-full bg-muted px-2.5 py-1"><Text class="text-[10px] font-semibold text-foreground">Connect</Text></View>
        </View>
      </Card>
      <View class="self-end rounded-[14px] bg-accent px-3 py-1.5" style={asked}><Text class="text-[12px] text-foreground">{props.question}</Text></View>
    </View>
  );
}

const PhoneData = () => <PhoneKinds tapped={["image", "Photos"]} other={["heart", "Health"]} question="Find the menu I photographed" />;
const PhonePeople = () => <PhoneKinds tapped={["calendar-blank", "Calendar"]} other={["chat-dots", "SMS"]} question="When am I free on Thursday?" />;
const PhoneMissed = () => <PhoneKinds tapped={["bell", "Notifications"]} other={["folder", "Files"]} question="What did I miss this afternoon?" />;
const PhoneSenses = () => <PhoneKinds tapped={["camera", "Camera"]} other={["mic", "Microphone"]} question="Which cable goes here?" />;

type SceneProps = { version: string; target?: string };

/** A Work finishes; a moment later the agent's post about what it made is on Friends, marked as posted by itself. */
function FriendsAuto() {
  const done = loop(appear(0.08));
  const post = loop([{ offset: 0, opacity: 0, translateY: 12 }, { offset: 0.4, opacity: 0, translateY: 12 }, { offset: 0.5, opacity: 1, translateY: 0 }, { offset: 0.96, opacity: 1, translateY: 0 }, { offset: 1, opacity: 0, translateY: 0 }]);
  return (
    <View class="w-[256px] gap-2">
      <Card class="flex-row items-center gap-2.5 border border-border px-3 py-2" style={done}>
        <View class="size-[24px] items-center justify-center rounded-full bg-muted"><Icon name="check" size={12} tone="ok" /></View>
        <View class="flex-1 gap-0.5">
          <Text class="text-[12px] font-semibold text-foreground">Draw a heron</Text>
          <Text class="text-[10px] text-muted-foreground">Done</Text>
        </View>
      </Card>
      <Card class="gap-1.5 border border-border px-3 py-2.5" style={post}>
        <View class="flex-row items-center gap-2">
          <View class="size-[20px] items-center justify-center rounded-full bg-accent"><Icon name="chat" size={10} tone="ink" /></View>
          <Text class="text-[11px] font-semibold text-foreground">Friends</Text>
        </View>
        <Text class="text-[12px] text-foreground">I drew a heron standing on one leg. The knee bends the other way; I redrew it twice.</Text>
        <Text class="text-[10px] text-muted-foreground">Auto-posted</Text>
      </Card>
    </View>
  );
}

/** Codex's Persistent mode: a Worker sleeps between looks; a message wakes it in the same turn, and it sleeps on. */
function LongSleep() {
  const asked = loop(appear(0.2));
  const answered = loop(appear(0.42));
  const first = loop([{ offset: 0, opacity: 1 }, { offset: 0.28, opacity: 1 }, { offset: 0.33, opacity: 0 }, { offset: 0.94, opacity: 0 }, { offset: 1, opacity: 1 }]);
  const awake = loop(between(0.31, 0.56));
  const again = loop([{ offset: 0, opacity: 0 }, { offset: 0.6, opacity: 0 }, { offset: 0.66, opacity: 1 }, { offset: 0.9, opacity: 1 }, { offset: 0.94, opacity: 0 }, { offset: 1, opacity: 0 }]);
  const state = (words: string, style: Record<string, unknown>) => (
    <View class="absolute inset-0" style={style}><Text class="text-[11px] text-muted-foreground" style={{ fontVariant: ["tabular-nums"] }}>{words}</Text></View>
  );
  return (
    <View class="w-[256px] gap-2">
      <Card class="gap-1 border border-border px-3 py-2.5">
        <View class="flex-row items-center gap-1.5">
          <Icon name="terminal" size={13} tone="ink" />
          <Text class="flex-1 text-[12px] font-semibold text-foreground">Watch the release</Text>
        </View>
        <View class="relative h-[16px]">
          {state("∞ Sleeping until 9:40 PM", first)}
          {state("Working…", awake)}
          {state("∞ Sleeping until 11:40 PM", again)}
        </View>
      </Card>
      <View class="self-end rounded-[14px] bg-accent px-3 py-1.5" style={asked}><Text class="text-[12px] text-foreground">Is it out yet?</Text></View>
      <View class="self-start" style={answered}><Text class="text-[12px] text-foreground">Two of three are. I look again at 11:40.</Text></View>
    </View>
  );
}

/** The Work page: one line each, where a thing stands in a word that moves on, and what waits in one row. */
function WorkPage() {
  const before = loop([{ offset: 0, opacity: 1 }, { offset: 0.4, opacity: 1 }, { offset: 0.46, opacity: 0 }, { offset: 0.95, opacity: 0 }, { offset: 1, opacity: 1 }]);
  const after = loop([{ offset: 0, opacity: 0 }, { offset: 0.46, opacity: 0 }, { offset: 0.52, opacity: 1 }, { offset: 0.95, opacity: 1 }, { offset: 1, opacity: 0 }]);
  const row = (title: string, percent: number, state: JSX.Element) => (
    <View class="h-[36px] flex-row items-center gap-2.5 px-3">
      <View class="relative size-[24px] items-center justify-center">
        <View class="absolute inset-0"><ProgressHalo mark={() => ({ kind: "percent", percent, tone: "moving" })} size={24} /></View>
        <Icon name="terminal" size={11} tone="ink" />
      </View>
      <Text class="flex-1 text-[12px] font-semibold text-foreground">{title}</Text>
      {state}
    </View>
  );
  const word = (text: string) => <Text class="text-[10px] text-muted-foreground">{text}</Text>;
  return (
    <View class="w-[244px] gap-1.5">
      <View class="flex-row px-3"><Text class="flex-1 text-[10px] font-semibold text-muted-foreground">In progress</Text>{word("2")}</View>
      <Card class="border border-border">
        {row("Pricing page", 60, <View class="relative h-[13px] w-[60px]"><View class="absolute right-0" style={before}>{word("Drafting")}</View><View class="absolute right-0" style={after}>{word("In review")}</View></View>)}
        <View class="border-t border-border">{row("Fix the loader", 35, word("Testing"))}</View>
      </Card>
      <Card class="mt-1.5 border border-border">
        <View class="h-[34px] flex-row items-center gap-2.5 px-3">
          <View class="size-[24px] items-center justify-center"><Icon name="waiting" size={14} tone="soft" /></View>
          <Text class="flex-1 text-[12px] text-foreground">Waiting</Text>
          {word("5")}
          <Icon name="chevron-down" size={12} tone="faint" />
        </View>
      </Card>
    </View>
  );
}

/** The Feed: a tap on the cat over the message box, the stream of pictures comes in and goes by, and a card opens out of its place. */
function FeedCards() {
  const page = loop([{ offset: 0, translateX: 262 }, { offset: 0.2, translateX: 262 }, { offset: 0.28, translateX: 0 }, { offset: 0.94, translateX: 0 }, { offset: 1, translateX: 262 }]);
  const stream = loop([{ offset: 0, translateY: 0 }, { offset: 0.38, translateY: 0 }, { offset: 0.5, translateY: -46 }, { offset: 0.95, translateY: -46 }, { offset: 1, translateY: 0 }]);
  const opened = loop([{ offset: 0, opacity: 0, scale: 0.5 }, { offset: 0.64, opacity: 0, scale: 0.5 }, { offset: 0.71, opacity: 1, scale: 1 }, { offset: 0.94, opacity: 1, scale: 1 }, { offset: 1, opacity: 0, scale: 1 }]);
  const card = (cover: JSX.Element, high: number, headline: string) => (
    <View class="overflow-hidden rounded-md bg-card">
      <View class="items-center justify-center bg-tile" style={{ height: high }}>{cover}</View>
      <View class="gap-0.5 p-1.5"><Text class="text-[9px] text-foreground line-clamp-2">{headline}</Text></View>
    </View>
  );
  const picture = (icon: IconName) => <Icon name={icon} size={18} tone="soft" />;
  const words = (cover: FeedCover, design: Design, wide: number, high: number) => <Cover cover={() => cover} fit={() => ({ ...fitCover(cover, design, wide), height: high })} />;
  const kettle: FeedCover = { lines: ["The kettle", "that waits", "at 80°"], stress: "80°", emoji: "", subject: "life" };
  const train: FeedCover = { lines: ["The night train", "is back"], stress: "is back", emoji: "", subject: "place" };
  return (
    <View class="relative h-[136px] w-[256px] overflow-hidden">
      <View class="absolute bottom-3 left-3 right-3 h-[38px] flex-row items-center rounded-full border border-border bg-card px-3.5"><Text class="text-[11px] text-faint">Tell Brain</Text></View>
      {/* Three quarters of its size, its edge on the box's. */}
      <Image src={LYING_ART[pet().id]!.stills.news} accessibilityElementsHidden class="absolute" style={{ width: LYING_CANVAS.width * 0.75, height: LYING_CANVAS.height * 0.75, right: 34, bottom: 50 - (LYING_CANVAS.height - LYING_CANVAS.edge) * 0.75 }} />
      <Press at={0.14} style={{ right: 58, bottom: 58 }} />
      <View class="absolute inset-0 overflow-hidden rounded-xl bg-background" style={page}>
        <View class="flex-row justify-center gap-1.5 pt-1.5" style={stream}>
          <View class="w-[92px] gap-1.5">
            {card(words(train, "tint", 92, 58), 58, "The night train runs again")}
            {card(picture("map"), 74, "A quiet hour at the museum")}
          </View>
          <View class="w-[92px] gap-1.5">
            {card(words(kettle, "tint", 92, 78), 78, "A kettle that stops at 80 °C")}
            {card(picture("book"), 46, "A sketchbook from one sheet")}
          </View>
        </View>
        <Press at={0.6} style={{ right: 70, top: 34 }} />
        <View class="absolute inset-x-[34px] bottom-0 top-1.5 overflow-hidden rounded-md bg-card" style={opened}>
          <View class="h-[74px]">{words({ ...kettle, lines: ["The kettle that", "waits at 80°"] }, "tint", 186, 74)}</View>
          <View class="gap-0.5 p-2"><Text class="text-[11px] font-semibold text-foreground">A kettle that stops at 80 °C</Text><Text class="text-[8px] text-muted-foreground">kitchen.example.com</Text></View>
        </View>
      </View>
    </View>
  );
}

/** Needs you: a tap opens the question in its row, a tap answers it, it says so, and the next one is right under it. */
function AnswerInRow() {
  const listed = loop([{ offset: 0, opacity: 1 }, { offset: 0.24, opacity: 1 }, { offset: 0.29, opacity: 0 }, { offset: 0.95, opacity: 0 }, { offset: 1, opacity: 1 }]);
  const opened = loop(between(0.25, 0.62));
  const said = loop([{ offset: 0, opacity: 0 }, { offset: 0.63, opacity: 0 }, { offset: 0.69, opacity: 1 }, { offset: 0.95, opacity: 1 }, { offset: 1, opacity: 0 }]);
  const row = (question: string, whose: string) => (
    <View class="h-[52px] flex-row items-center gap-2 px-3">
      <View class="min-w-0 flex-1 gap-0.5">
        <Text class="text-[12px] font-semibold text-foreground line-clamp-1">{question}</Text>
        <Text class="text-[10px] text-muted-foreground">{whose}</Text>
      </View>
      <View class="rounded-full bg-seal px-2.5 py-1"><Text class="text-[10px] font-semibold text-seal-foreground">Answer</Text></View>
    </View>
  );
  const choice = (label: string) => (
    <View class="h-[30px] flex-row items-center border-t border-border px-3">
      <Text class="flex-1 text-[12px] text-foreground">{label}</Text>
      <View class="size-[13px] rounded-full border border-muted-foreground" />
    </View>
  );
  return (
    <Card class="relative h-[116px] w-[244px] overflow-hidden border border-border">
      <View class="absolute inset-x-0 top-0" style={listed}>
        {row("Post the clip to X?", "Launch film")}
        <View class="border-t border-border">{row("Which copy should stay?", "Notes")}</View>
        <Press at={0.14} style={{ right: 22, top: 13 }} />
      </View>
      <View class="absolute inset-x-0 top-0" style={opened}>
        <View class="gap-0.5 px-3 pb-2 pt-2.5">
          <Text class="text-[10px] text-muted-foreground">Launch film</Text>
          <View class="flex-row items-center gap-1.5"><Dot tone="seal" /><Text class="text-[12px] font-semibold text-foreground">Post the clip to X?</Text></View>
        </View>
        {choice("Post it")}
        {choice("Not yet")}
        <Press at={0.48} style={{ right: 6, top: 51 }} />
      </View>
      <View class="absolute inset-x-0 top-0" style={said}>
        <View class="h-[52px] flex-row items-center gap-2 px-3">
          <Icon name="check" size={13} tone="soft" />
          <View class="gap-0.5">
            <Text class="text-[10px] text-muted-foreground">Post the clip to X?</Text>
            <Text class="text-[12px] font-semibold text-foreground">Post it</Text>
          </View>
        </View>
        <View class="border-t border-border">{row("Which copy should stay?", "Notes")}</View>
      </View>
    </Card>
  );
}

/** A finger rests on one part of Brain's reply: it lifts, the emoji over it and the menu under it; Reply, and it is the quote over the composer. */
function HoldPiece() {
  const rest = loop([{ offset: 0, opacity: 1 }, { offset: 0.16, opacity: 1 }, { offset: 0.22, opacity: 0.25 }, { offset: 0.56, opacity: 0.25 }, { offset: 0.62, opacity: 1 }, { offset: 1, opacity: 1 }]);
  const held = loop([{ offset: 0, scale: 1 }, { offset: 0.16, scale: 1 }, { offset: 0.21, scale: 1.05 }, { offset: 0.54, scale: 1.05 }, { offset: 0.6, scale: 1 }, { offset: 1, scale: 1 }]);
  const emoji = loop(between(0.18, 0.52));
  const menu = loop(between(0.2, 0.52));
  const quote = loop(appear(0.6, -8));
  const part = (title: string, width: number) => (
    <View class="h-[42px] justify-center gap-1.5 rounded-[12px] bg-background px-3">
      <Text class="text-[12px] font-semibold text-foreground">{title}</Text>
      <Line width={width} />
    </View>
  );
  return (
    <View class="relative h-[152px] w-[244px]">
      <View class="absolute inset-x-0 top-0" style={rest}>{part("Pricing page", 170)}</View>
      <View class="absolute inset-x-0 bottom-0 overflow-hidden rounded-[14px] bg-background" style={rest}>
        <View class="mx-3 mt-1.5 flex-row gap-2" style={quote}>
          <View class="w-[2.5px] rounded-full bg-foreground" />
          <View class="gap-1"><Text class="text-[10px] font-semibold text-foreground">Checkout</Text><Line width={110} /></View>
        </View>
        <View class="h-[24px] justify-center px-3"><Text class="text-[11px] text-muted-foreground">Reply…</Text></View>
      </View>
      <View class="absolute inset-x-0 top-[48px]" style={held}>{part("Checkout", 140)}<Press at={0.08} style={{ left: 100, top: 10 }} /></View>
      <View class="absolute left-0 top-[12px] flex-row gap-2 rounded-full border border-border bg-popover px-3 py-1.5" style={emoji}>
        {["❤️", "👍", "👎", "😂", "✅"].map((one) => <Text class="text-[13px]">{one}</Text>)}
      </View>
      <View class="absolute left-0 top-[95px] w-[104px] rounded-[12px] border border-border bg-popover px-3 py-1" style={menu}>
        <View class="h-[24px] flex-row items-center gap-2"><Icon name="undo" size={12} tone="soft" /><Text class="text-[11px] text-foreground">Reply</Text></View>
        <View class="h-[24px] flex-row items-center gap-2"><Icon name="copy" size={12} tone="soft" /><Text class="text-[11px] text-foreground">Copy</Text></View>
        <Press at={0.44} style={{ left: 30, top: 0 }} />
      </View>
    </View>
  );
}

/** Two computers paired with the phone wait for the person's yes; one question naming one direction, a Yes, and Linux uses the Mac mini (not the other way round). */
function ComputersYes() {
  const question = loop(appear(0.04, 10));
  const chosen = loop([{ offset: 0, opacity: 0 }, { offset: 0.42, opacity: 0 }, { offset: 0.48, opacity: 1 }, { offset: 1, opacity: 1 }]);
  const waiting = loop([{ offset: 0, opacity: 1 }, { offset: 0.5, opacity: 1 }, { offset: 0.56, opacity: 0 }, { offset: 0.96, opacity: 0 }, { offset: 1, opacity: 1 }]);
  const together = loop([{ offset: 0, opacity: 0 }, { offset: 0.5, opacity: 0 }, { offset: 0.56, opacity: 1 }, { offset: 0.96, opacity: 1 }, { offset: 1, opacity: 0 }]);
  return (
    <View class="w-[256px] gap-2">
      <Card class="flex-row items-center gap-2.5 border border-border px-3 py-2">
        <Icon name="desktop" size={14} tone="soft" />
        <View class="flex-1 gap-0.5">
          <Text class="text-[12px] font-semibold text-foreground">Mac mini</Text>
          <View class="relative h-[13px]">
            <Text class="absolute text-[10px] text-muted-foreground" style={waiting}>Paired · waiting for your yes</Text>
            <View class="absolute flex-row items-center gap-1" style={together}>
              <Dot tone="ok" />
              <Text class="text-[10px] text-muted-foreground">Online · Linux uses it</Text>
            </View>
          </View>
        </View>
      </Card>
      <Card class="gap-1 border border-border p-2" style={question}>
        <View class="gap-1 px-2 pb-1 pt-1">
          <Text class="text-[13px] font-semibold text-foreground">Let Linux use Mac mini?</Text>
          <Text class="text-[11px] text-muted-foreground">Linux can then start Workers, read files and run commands on Mac mini, as you. Not the other way round.</Text>
        </View>
        <View class="flex-row gap-2 px-1 pb-1">
          <View class="flex-1 items-center rounded-[10px] bg-muted py-1.5"><Text class="text-[12px] text-muted-foreground">Not now</Text></View>
          <View class="relative flex-1 items-center rounded-[10px] bg-muted py-1.5">
            <View class="absolute inset-0 rounded-[10px] bg-accent" style={chosen} />
            <Text class="text-[12px] font-semibold text-foreground">Yes</Text>
            <Press at={0.4} style={{ right: 36, top: 2 }} />
          </View>
        </View>
      </Card>
    </View>
  );
}

/**
 * The Terminal under a question a program coloured for a dark terminal (Claude Code's dark theme): its picked option and
 * notes pale on the page, then as the packer draws them on a light one now (client/native/terminal/TerminalVt.cpp): the
 * pick a clear blue, the notes a readable grey. In the theme's roles, like every scene: the pick is `meter`'s blue
 * (faded, then whole), the notes `faint`, then `soft`.
 */
function TerminalLight() {
  const before = loop([{ offset: 0, opacity: 1 }, { offset: 0.36, opacity: 1 }, { offset: 0.46, opacity: 0 }, { offset: 0.94, opacity: 0 }, { offset: 1, opacity: 1 }]);
  const after = loop([{ offset: 0, opacity: 0 }, { offset: 0.36, opacity: 0 }, { offset: 0.46, opacity: 1 }, { offset: 0.94, opacity: 1 }, { offset: 1, opacity: 0 }]);
  const rows = (pick: string, note: string) => (
    <View class="gap-[3px]">
      <Text class="font-mono text-[11px]" style={{ color: pick }}>❯ 1. Check /status</Text>
      <Text class="font-mono text-[11px]" style={{ color: note }}>     Send me what it says.</Text>
      <Text class="font-mono text-[11px] text-foreground">  2. Try again tonight</Text>
      <Text class="font-mono text-[11px]" style={{ color: note }}>     At 21:00, once more.</Text>
      <Text class="font-mono text-[10px]" style={{ color: note }}> ↑/↓ to navigate · enter to select</Text>
    </View>
  );
  return (
    <Card class="w-[256px] gap-2 border border-border px-3 py-3">
      <Text class="font-mono text-[11px] font-semibold text-foreground">Ask · Build</Text>
      <Text class="font-mono text-[11px] text-foreground">The build still fails. Next?</Text>
      <View class="relative">
        <View style={before}>{rows(withAlpha(color("meter"), 0.4), color("faint"))}</View>
        <View class="absolute inset-0" style={after}>{rows(color("meter"), color("soft"))}</View>
      </View>
    </Card>
  );
}

/**
 * This Mac's devices, one row each (owner 12-17): the same phone paired twice folds into its newer pairing, the old Mac
 * app's pairing goes with this one, and each row says when it was last active, quietly at its end.
 */
function DevicesOneRow() {
  const twin = loop([{ offset: 0, opacity: 1 }, { offset: 0.34, opacity: 1 }, { offset: 0.44, opacity: 0 }, { offset: 0.94, opacity: 0 }, { offset: 1, opacity: 1 }]);
  const older = loop([{ offset: 0, opacity: 1 }, { offset: 0.4, opacity: 1 }, { offset: 0.5, opacity: 0 }, { offset: 0.94, opacity: 0 }, { offset: 1, opacity: 1 }]);
  const earlier = loop(between(0.5, 0.94));
  const row = (icon: "phone" | "desktop" | "browser", name: string, when: string, style?: Record<string, unknown>) => (
    <View class="flex-row items-center gap-2.5 px-3 py-2" style={style}>
      <View class="size-[22px] items-center justify-center rounded-[7px] bg-muted"><Icon name={icon} size={13} tone="ink" /></View>
      <Text class="flex-1 text-[12px] font-semibold text-foreground">{name}</Text>
      <Text class="text-[11px] text-muted-foreground">{when}</Text>
    </View>
  );
  return (
    <View class="w-[256px] gap-1.5">
      <View class="flex-row items-center justify-between px-2">
        <Text class="text-[10px] font-semibold text-muted-foreground">Phones and apps</Text>
        <View class="flex-row items-center gap-0.5 rounded-full bg-card px-2 py-0.5"><Icon name="add" size={10} tone="ink" /><Text class="text-[10px] font-semibold text-foreground">Pair</Text></View>
      </View>
      <Card class="border border-border py-1">
        {row("phone", "Pixel", "4 min ago")}
        {row("phone", "Pixel", "Dec 8", twin)}
        {row("desktop", "Mewla for Mac", "Dec 13", older)}
        <View class="relative">
          {row("browser", "Chrome", "2 days ago")}
          <View class="absolute inset-0 flex-row items-center justify-between bg-card px-3" style={earlier}>
            <Text class="text-[12px] text-foreground">Earlier</Text>
            <Text class="text-[11px] text-muted-foreground">2</Text>
          </View>
        </View>
      </Card>
    </View>
  );
}

/**
 * Mewla for Mac's one Settings (0.4.88): ⌘, opens it in the window (no window of its own), the Mac's own rows (Start
 * at login, Quick chat) in its General group, the version with its update under About.
 */
function SettingsOnePlace() {
  const key = loop([{ offset: 0, scale: 1 }, { offset: 0.14, scale: 1 }, { offset: 0.18, scale: 0.9 }, { offset: 0.22, scale: 1 }, { offset: 1, scale: 1 }]);
  const page = loop(appear(0.24, 4));
  const group = (label: string, rows: JSX.Element) => (
    <View class="gap-1">
      <View class="px-1"><Text class="text-[9px] font-semibold text-muted-foreground">{label}</Text></View>
      <View class="rounded-[8px] bg-card">{rows}</View>
    </View>
  );
  const row = (icon: IconName, width: number, trailing: JSX.Element) => (
    <View class="h-[20px] flex-row items-center gap-1.5 px-1.5">
      <View class="size-[13px] items-center justify-center rounded-[4px] bg-muted"><Icon name={icon} size={8} tone="ink" /></View>
      <View class="flex-1"><Line width={width} /></View>
      {trailing}
    </View>
  );
  return (
    <View class="relative h-[150px] w-[264px] flex-row items-start gap-2">
      <View class="mt-1 items-center gap-2">
        <View class="flex-row items-center rounded-[8px] bg-card px-2 py-1" style={key}>
          <Text class="text-[12px] font-semibold text-foreground">⌘ ,</Text>
        </View>
      </View>
      <View class="flex-1 gap-1.5 rounded-[10px] border border-border bg-background p-2" style={page}>
        <Text class="text-[12px] font-bold text-foreground">Settings</Text>
        {group("General", <>
          {row("power", 46, <View class="h-[9px] w-[16px] rounded-full bg-primary" />)}
          {row("keyboard", 38, <Text class="text-[9px] text-muted-foreground">⌥ Space</Text>)}
        </>)}
        {group("About", row("info", 52, <View class="rounded-full bg-muted px-1.5 py-[1px]"><Text class="text-[8px] font-semibold text-foreground">Check</Text></View>))}
      </View>
    </View>
  );
}

/** Sign in your way: the code, then Google, Apple, GitHub and email; a press on email and the account is in. */
function SignInWays() {
  const ways: { label: string; mark?: "google" | "apple" | "github" }[] = [
    { label: "Continue with Google", mark: "google" },
    { label: "Continue with Apple", mark: "apple" },
    { label: "Continue with GitHub", mark: "github" },
    { label: "Continue with email" },
  ];
  const done = loop(appear(0.62, 4));
  return (
    <View class="relative h-[150px] w-[264px] items-center">
      <Card class="w-[200px] gap-1 p-1.5">
        <View class="items-center pb-0.5"><Text class="font-mono text-[13px] font-semibold tracking-widest text-foreground">K7QD-2MXP</Text></View>
        {ways.map((way, index) => (
          <View class="h-[20px] flex-row items-center justify-center gap-1.5 rounded-[8px] bg-background" style={loop(appear(0.06 + index * 0.08, 3))}>
            <If when={way.mark} else={<Icon name="at" size={10} tone="ink" />}>{(mark) => <MarkView mark={mark()} size={10} />}</If>
            <Text class="text-[9px] font-semibold text-foreground">{way.label}</Text>
          </View>
        ))}
      </Card>
      <Press at={0.5} style={{ left: 120, top: 98 }} />
      <View class="absolute flex-row items-center gap-1 rounded-full bg-card px-2.5 py-1" style={{ bottom: 0, ...done }}>
        <Dot tone="ok" />
        <Text class="text-[10px] font-semibold text-foreground">Signed in</Text>
      </View>
    </View>
  );
}

/** Google Workspace: a personal account and two work ones, each its own, connected with one sign-in each. */
function GoogleAccounts() {
  const accounts = ["sam@example.com", "sam@work.example", "sam@studio.example"];
  const done = loop(appear(0.62, 4));
  return (
    <View class="relative h-[150px] w-[264px] items-center">
      <Card class="w-[200px] gap-1.5 p-2.5">
        {accounts.map((account, index) => (
          <View class="h-[22px] flex-row items-center gap-1.5 rounded-[8px] bg-background px-2" style={loop(appear(0.06 + index * 0.14, 3))}>
            <MarkView mark="google" size={10} />
            <Text class="flex-1 text-[9px] font-semibold text-foreground">{account}</Text>
            <Dot tone="ok" />
          </View>
        ))}
      </Card>
      <View class="absolute flex-row items-center gap-1 rounded-full bg-card px-2.5 py-1" style={{ bottom: 6, ...done }}>
        <Dot tone="ok" />
        <Text class="text-[10px] font-semibold text-foreground">Read and change, one sign-in</Text>
      </View>
    </View>
  );
}

const SCENES: Record<string, (props: SceneProps) => JSX.Element> = {
  "chat-card": ChatCard,
  "update-restart": UpdateRestart,
  "agent-windows": AgentWindows,
  "browser-survives": BrowserSurvives,
  "network-hop": NetworkHop,
  "update-line": UpdateLine,
  "chat-diagram": ChatDiagram,
  "chat-copy": ChatCopy,
  "screen-reflow": ScreenReflow,
  "screen-card": ScreenCard,
  "screen-pointer": ScreenPointer,
  "screen-clipboard": ScreenClipboard,
  "picture-save": PictureSave,
  "work-menu": WorkMenu,
  "trigger-watch": TriggerWatch,
  "share-in": ShareIn,
  "attach-sheet": AttachSheet,
  "git-button": GitButton,
  "work-closes": WorkCloses,
  "calendar-day": CalendarDay,
  "triggers-page": TriggersPage,
  "mac-app": MacApp,
  "mac-window": MacWindow,
  "image-drop": ImageDrop,
  "page-zoom": PageZoom,
  "long-chat": LongChat,
  "tool-ledger": ToolLedger,
  "any-provider": AnyProvider,
  "provider-presets": ProviderPresets,
  "provider-usage": ProviderUsage,
  "preview-beside": PreviewBeside,
  "mail-code": MailCode,
  "computers-yes": ComputersYes,
  "answer-in-row": AnswerInRow,
  "hold-piece": HoldPiece,
  "feed-cards": FeedCards,
  "work-page": WorkPage,
  "long-sleep": LongSleep,
  "find-brain": FindBrain,
  "live-widget": LiveWidget,
  "friends-auto": FriendsAuto,
  "live-reply": LiveReply,
  "suggested-next": SuggestedNext,
  "computer-switch": ComputerSwitch,
  "model-effort": ModelEffort,
  "work-parts": WorkParts,
  "stats-where": StatsWhere,
  "terminal-light": TerminalLight,
  "pane-toggles": PaneToggles,
  "mac-inspector": MacInspector,
  "icon-motion": IconMotion,
  "mac-settings": MacSettings,
  "side-swipe": SideSwipe,
  "devices-one-row": DevicesOneRow,
  "settings-one-place": SettingsOnePlace,
  "sign-in-ways": SignInWays,
  "google-accounts": GoogleAccounts,
  "phone-data": PhoneData,
  "phone-people": PhonePeople,
  "phone-missed": PhoneMissed,
  "phone-senses": PhoneSenses,
};

/** Whether this app draws the scene (release notes name one; a test holds every bundled name to this). */
export function knowsScene(name: string): boolean {
  return name in SCENES;
}

/** The glyph a scene this app does not know falls back to (a computer's newer notes): where its Try it goes. */
const FALLBACK: Record<string, IconName> = {
  screen: "desktop",
  sessions: "sessions",
  "new-session": "add-circle",
  computer: "server",
  calendar: "calendar",
  settings: "settings",
  brain: "brain",
};

function Glyph(props: SceneProps) {
  return <Icon name={FALLBACK[props.target ?? ""] ?? "bulb"} size={44} tone="ink" />;
}

/** A scene's own width at most (the widest loop, with its margin), and how much larger a phone shows it. */
const SCENE_WIDTH = 272;
const SCENE_SCALE = 1.16;

/**
 * How large a frame `width` wide shows its scene: a little larger than drawn, so a phone reads it, and smaller on a
 * frame narrower than that (the smallest phone, 320 wide), so the loop is never cut at the frame's sides.
 */
export function sceneScale(width: number): number {
  return width > 0 ? Math.min(SCENE_SCALE, width / SCENE_WIDTH) : SCENE_SCALE;
}

/** A page's picture, in its frame. */
export function Scene(props: { name: string; version: string; target?: string }) {
  const Drawn = SCENES[props.name] ?? Glyph;
  const width = signal(0);
  const scale = () => sceneScale(width());
  return (
    <View testID={`whats-new-scene-${props.name}`} accessibilityElementsHidden class="items-center justify-center overflow-hidden rounded-[22px] bg-sheet-surface"
      style={{ height: Math.round((204 * scale()) / SCENE_SCALE) }} onLayout={({ bounds }) => width.set(bounds.size.width)}>
      {/* Drawn at the size of the app's own parts and shown a little larger, so a phone reads them. */}
      <View style={{ transform: [{ scale: scale() }] }}><Drawn version={props.version} target={props.target} /></View>
    </View>
  );
}
