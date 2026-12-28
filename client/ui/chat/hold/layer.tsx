import { cleanup, host, createAnimatedValue, effect, keyboardFrame, Overlay, platform, reduceMotion, safeArea, Scroll, signal, Text, token, untracked, View, windowSize, type AnimatedValue, type GestureResponderEvent, type JSX } from "nsh";
import { Button } from "nsh/base";
import { HOLD, holdItemAt, placeAtPointer, placeHold, placeMore, type Box, type HoldPlace } from "../../../core/chat/holdLayout";
import { MORE_EMOJI, QUICK_EMOJI } from "../../../core/chat/emoji";
import { motion } from "../../../core/motion/tokens";
import { curve } from "../../kit/moves";
import { Icon, type IconName } from "../../kit/Icon";
import { PRESS, PRESSED } from "../../kit/press";
import { haptic } from "../../shell/haptics";

/** One line of the held piece's menu. */
export interface HoldRow {
  id: string;
  label: string;
  icon: IconName;
  /** `from`: where the lifted piece stands, for what flies on from there. */
  onPress: (from: Box) => void;
  /** The piece leaves toward the composer instead of going back down. */
  flies?: boolean;
}

export interface HoldRequest {
  id: string;
  /** The held piece as it stands in the thread, in the window. */
  box: Box;
  press: { x: number; y: number };
  side: "start" | "end";
  /** Bare words get a surface as they lift; a card or a bubble brings its own. */
  bare: boolean;
  /** Bare, and it begins with a Work's heading. */
  headed?: boolean;
  /** The piece drawn again, on the layer. */
  render: () => JSX.Element;
  rows: readonly HoldRow[];
  /** The emoji on it now, and what a pick does ("" takes it back). None: no row of emoji. */
  emoji?: { on: string; pick: (emoji: string) => void };
  /** A right click: the menu stands at the pointer and nothing lifts. */
  pointer?: boolean;
  /** Opened by a tap (the badge): no finger is down to slide. */
  tapped?: boolean;
}

interface Held extends HoldRequest {
  run: number;
  place: HoldPlace;
}

/** A piece is held in some thread: what a sideways pull and other gestures wait for. */
export const holding = signal(false);

const LIFT = motion.held.lift;
const POP = motion.held.open;
/** How much the piece grows as it lifts. */
const GROW = 1.02;
/** Room a bare piece's surface has around its words; a Work's part begins with its heading's own room. */
const BARE = { x: 10, top: 10, bottom: 12 } as const;
const BARE_WORK = { x: 10, top: -2, bottom: 12 } as const;
const NONE = { x: 0, top: 0, bottom: 0 } as const;
const padOf = (request: HoldRequest) => (!request.bare ? NONE : request.headed ? BARE_WORK : BARE);

/**
 * The held piece over its thread (owner 12-28): it lifts, the rest dims, the emoji stand over it and the menu under it.
 * One for each thread; `open` from a piece (`Holdable`), `View` over everything. The finger that held may slide on to
 * an item and let go there: the piece's own touches come here (`move`, `lift`).
 */
export function createHoldLayer() {
  const held = signal<Held | null>(null);
  const leaving = signal(false);
  const flying = signal(false);
  /** What the sliding finger is on. */
  const over = signal<{ emoji: number } | { row: number } | null>(null);
  const more = signal(false);
  const lift = createAnimatedValue(0);
  const pop = createAnimatedValue(0);
  /** 0 the piece at its place, 1 gone to the composer. */
  const fly = createAnimatedValue(0);
  /** The piece whose text is being selected (Select text), the system's way. */
  const selecting = signal<string | null>(null);
  effect(() => holding.set(held() !== null));
  cleanup(() => holding.set(false));
  const stands = new Set<{ id: () => string; at: () => Promise<Box | null> }>();
  const visited = signal<string | null>(null);
  let leaves: ReturnType<typeof setTimeout> | undefined;
  cleanup(() => clearTimeout(leaves));
  let runs = 0;
  let down = false;

  const settle = (value: AnimatedValue, to: number, spring: typeof LIFT | typeof POP) => (untracked(reduceMotion) ? value.timing(to, { duration: motion.dur.fast, easing: "linear" }) : value.spring(to, spring));

  const open = (request: HoldRequest) => {
    const window = untracked(windowSize);
    const safe = untracked(safeArea);
    const keyboard = untracked(keyboardFrame).height;
    const rows = request.rows.length;
    const pad = padOf(request);
    const piece = { x: request.box.x - pad.x, y: request.box.y - pad.top, width: request.box.width + 2 * pad.x, height: request.box.height + pad.top + pad.bottom };
    const place: HoldPlace = request.pointer
      ? { ...placeAtPointer({ window, at: request.press, rows, bare: !request.emoji }), piece, offset: 0, cut: { above: false, below: false } }
      : placeHold({ window, top: safe.top, bottom: Math.max(safe.bottom, keyboard), piece, press: request.press, side: request.side, rows });
    lift.set(0);
    pop.set(0);
    fly.set(0);
    over.set(null);
    more.set(false);
    leaving.set(false);
    flying.set(false);
    down = !request.pointer && !request.tapped;
    selecting.set(null);
    held.set({ ...request, run: (runs += 1), place });
    if (!request.pointer) haptic.impact("light");
    void settle(lift, 1, LIFT);
    void settle(pop, 1, POP);
  };

  const close = (away = false) => {
    const now = untracked(held);
    if (!now || untracked(leaving)) return;
    leaving.set(true);
    down = false;
    const gone = () => {
      if (untracked(held)?.run === now.run) held.set(null);
    };
    void pop.timing(0, { duration: away ? motion.held.clear : motion.dur.fast, easing: curve("exit") });
    if (away) flying.set(true);
    if (away && !untracked(reduceMotion)) void fly.timing(1, { duration: motion.held.fly, easing: curve("move") }).then(gone);
    else void lift.timing(0, { duration: motion.held.drop, easing: curve("exit") }).then(gone);
  };

  const row = (index: number) => {
    const now = untracked(held);
    const item = now?.rows[index];
    if (!now || !item || untracked(leaving)) return;
    close(item.flies);
    item.onPress(now.place.piece);
  };
  const pick = (emoji: string) => {
    const now = untracked(held);
    if (!now?.emoji || untracked(leaving)) return;
    haptic.impact("light");
    close();
    now.emoji.pick(now.emoji.on === emoji ? "" : emoji);
  };
  const openMore = () => {
    haptic.selection();
    more.set(true);
  };

  /** The finger that held, sliding: the item it is on grows, with a tick as it changes. */
  const move = (at: { x: number; y: number }) => {
    const now = untracked(held);
    if (!now || !down || untracked(leaving)) return;
    const found = holdItemAt(now.place, now.rows.length, at);
    const item = found && "emoji" in found && !now.emoji ? null : found;
    const before = untracked(over);
    if (JSON.stringify(item) === JSON.stringify(before)) return;
    over.set(item);
    if (item) haptic.selection();
  };
  /** The finger let go: on an item it picks it; anywhere else the menu stays. */
  const release = () => {
    if (!down) return;
    down = false;
    const item = untracked(over);
    over.set(null);
    if (!item) return;
    if ("row" in item) return row(item.row);
    if (item.emoji === HOLD.cells - 1) return openMore();
    pick(QUICK_EMOJI[item.emoji]!);
  };

  function EmojiCell(props: { emoji: string; index: number; width: number; height: number; on: boolean }) {
    // They come one after another, from the side the row hangs at.
    const start = Math.min(0.5, props.index * 0.07);
    const grow = pop.interpolate({ inputRange: [start, 1], outputRange: [0.3, 1], extrapolate: "clamp" });
    const lit = () => { const o = over(); return o !== null && "emoji" in o && o.emoji === props.index; };
    // The one under the finger stands over it, where it is seen.
    return (
      <Button testID={`hold-emoji-${props.index}`} accessibilityLabel={props.on ? `Take back ${props.emoji}` : `React ${props.emoji}`} onPress={() => pick(props.emoji)} style={{ width: props.width, height: props.height - 2 }} class="items-center justify-center">
        <View class={`items-center justify-center rounded-full ${props.on ? "bg-accent" : ""}`} style={{ width: props.width - 4, height: props.width - 4, transform: [{ scale: grow }] }}>
          <Text style={{ fontSize: props.width * 0.62, lineHeight: props.width * 0.78, transform: [{ translateY: lit() ? -40 : 0 }, { scale: lit() ? 1.5 : 1 }], transitionProperty: "transform", transitionDuration: motion.dur.fast }}>{props.emoji}</Text>
        </View>
      </Button>
    );
  }

  function EmojiRow(props: { held: Held }) {
    const at = props.held.place.emoji;
    const cell = (at.width - 12) / HOLD.cells;
    const end = props.held.side === "end";
    const plus = () => { const o = over(); return o !== null && "emoji" in o && o.emoji === HOLD.cells - 1; };
    return (
      <View testID="hold-emoji" role="toolbar" accessibilityLabel="Emoji" class="absolute flex-row rounded-full border border-border bg-popover px-1.5 shadow-float" style={{
        left: at.x, top: at.y, width: at.width, height: at.height, opacity: pop.interpolate({ inputRange: [0, 0.6], outputRange: [0, 1], extrapolate: "clamp" }),
        transformOrigin: end ? "right bottom" : "left bottom", transform: [{ scale: pop.interpolate({ inputRange: [0, 1], outputRange: [0.7, 1] }) }],
      }}>
        {QUICK_EMOJI.map((emoji, index) => <EmojiCell emoji={emoji} index={index} width={cell} height={at.height} on={props.held.emoji?.on === emoji} />)}
        <Button testID="hold-emoji-more" accessibilityLabel="More emoji" onPress={openMore} style={{ width: cell, height: at.height - 2 }} class="items-center justify-center">
          <View class={`size-8 items-center justify-center rounded-full ${plus() ? "bg-foreground/[0.14]" : "bg-accent"}`}><Icon name="add" size={18} tone="soft" /></View>
        </Button>
      </View>
    );
  }

  /** All the emoji, in the row's place: it opens from it. */
  function MoreEmoji(props: { held: Held }) {
    const window = untracked(windowSize);
    const safe = untracked(safeArea);
    const { box: at, from } = placeMore(props.held.place, { top: safe.top + 8, bottom: window.height - Math.max(safe.bottom, untracked(keyboardFrame).height) - 8 }, 232);
    const grown = createAnimatedValue(0);
    void settle(grown, 1, LIFT);
    const cell = Math.floor((at.width - 16) / 7);
    return (
      <View testID="hold-emoji-all" class="absolute overflow-hidden rounded-(--radius-group) border border-border bg-popover shadow-float" style={{
        left: at.x, top: at.y, width: at.width, height: at.height, opacity: grown.interpolate({ inputRange: [0, 0.5], outputRange: [0, 1], extrapolate: "clamp" }),
        transformOrigin: from === "above" ? "50% 100%" : "50% 0%", transform: [{ scale: grown.interpolate({ inputRange: [0, 1], outputRange: [0.9, 1] }) }],
      }}>
        <Scroll keyboardShouldPersistTaps="handled" class="flex-1" contentClass="flex-row flex-wrap p-2" scrollbar={false}>
          {MORE_EMOJI.map((emoji) => (
            <Button accessibilityLabel={`React ${emoji}`} onPress={() => pick(emoji)} class="items-center justify-center rounded-xl active:bg-accent" style={{ width: cell, height: 44 }}>
              <Text style={{ fontSize: cell * 0.52, lineHeight: cell * 0.66 }}>{emoji}</Text>
            </Button>
          ))}
        </Scroll>
      </View>
    );
  }

  function Menu(props: { held: Held }) {
    const at = props.held.place.menu;
    const line = (at.height - 2 * HOLD.menuPad) / Math.max(1, props.held.rows.length);
    const small = Boolean(props.held.pointer);
    return (
      // Unnamed on a phone: iOS makes a named menu one element to VoiceOver, its rows out of reach.
      <View testID="hold-menu" role="menu" accessibilityLabel={small ? "Message" : undefined} class="absolute overflow-hidden rounded-(--radius-group) border border-border bg-popover shadow-float" style={{
        left: at.x, top: at.y, width: at.width, height: at.height, paddingTop: HOLD.menuPad - 1, opacity: pop.interpolate({ inputRange: [0, 0.6], outputRange: [0, 1], extrapolate: "clamp" }),
        transformOrigin: `${Math.round(Math.max(0, Math.min(1, (props.held.press.x - at.x) / at.width)) * 100)}% 0%`, transform: [{ scale: pop.interpolate({ inputRange: [0, 1], outputRange: [0.7, 1] }) }],
      }}>
        {props.held.rows.map((item, index) => {
          const lit = () => { const o = over(); return o !== null && "row" in o && o.row === index; };
          return (
            <Button testID={`hold-${item.id}`} role="menuitem" accessibilityLabel={item.label} onPress={() => row(index)} style={{ ...PRESS, height: line }} activeStyle={PRESSED}
              class={`mx-1.5 flex-row items-center gap-3 ${small ? "rounded-lg px-2.5" : "rounded-(--radius-control) px-3"} hover:bg-accent active:bg-accent ${lit() ? "bg-accent" : ""}`}>
              <Icon name={item.icon} size={small ? 16 : 20} tone="ink" />
              <Text class={`min-w-0 flex-1 text-foreground line-clamp-1 ${small ? "text-sub" : "text-body"}`}>{item.label}</Text>
            </Button>
          );
        })}
      </View>
    );
  }

  /** The piece itself, lifted: where it stood first, then where there is room for all of it. */
  function Lifted(props: { held: Held }) {
    const { place, box, bare } = props.held;
    const pad = padOf(props.held);
    const from = box.y - pad.top + place.offset - place.piece.y;
    const window = untracked(windowSize);
    // Into the composer as it stands, where its quote comes: a keyboard then takes both up together.
    const foot = Math.max(untracked(safeArea).bottom, untracked(keyboardFrame).height);
    const landing = { x: 26 - place.piece.x, y: window.height - foot - 10 - 52 - 44 - place.piece.y };
    const surface = bare ? "rounded-(--radius-group) border border-border bg-background dark:bg-card" : props.held.side === "end" ? "rounded-(--radius-bubble)" : "rounded-(--radius-group)";
    const cut = place.cut;
    // A piece as wide as the page keeps clear of its edges.
    const grow = Math.max(1, Math.min(GROW, (window.width - 12) / place.piece.width));
    return (
      <View testID="hold-piece" class="absolute" accessibilityElementsHidden importantForAccessibility="no-hide-descendants" style={{
        left: place.piece.x, top: place.piece.y, width: place.piece.width, height: place.piece.height, pointerEvents: "none",
        opacity: fly.interpolate({ inputRange: [0, 0.7, 1], outputRange: [1, 1, 0], extrapolate: "clamp" }),
        transformOrigin: "0% 0%",
        transform: [
          { translateX: fly.interpolate({ inputRange: [0, 1], outputRange: [0, landing.x] }) },
          { translateY: fly.interpolate({ inputRange: [0, 1], outputRange: [0, landing.y] }) },
          { scale: fly.interpolate({ inputRange: [0, 1], outputRange: [1, 0.5] }) },
        ],
      }}>
      <View class="flex-1" style={{
        transform: [
          { translateY: lift.interpolate({ inputRange: [0, 1], outputRange: [from, 0] }) },
          { scale: lift.interpolate({ inputRange: [0, 1], outputRange: [1, grow] }) },
        ],
      }}>
        <View class={`absolute inset-0 shadow-float ${surface}`} style={{ opacity: lift.interpolate({ inputRange: [0, 1], outputRange: [0, 1], extrapolate: "clamp" }) }} />
        <View class={`flex-1 overflow-hidden ${bare ? "rounded-(--radius-group)" : surface}`}>
          <View style={{ position: "absolute", left: pad.x, top: pad.top - place.offset, width: box.width, height: box.height }}>{props.held.render() as never}</View>
          <If when={cut.above}><Fade edge="top" bare={bare} /></If>
          <If when={cut.below}><Fade edge="bottom" bare={bare} /></If>
        </View>
      </View>
      </View>
    );
  }

  function Layer() {
    // The thread went (another page, another computer): what was held goes with it.
    cleanup(() => held.set(null));
    // A turned phone or a resized window moves what was held from under its menu.
    let size = untracked(windowSize);
    effect(() => {
      const now = windowSize();
      if (now.width !== size.width) untracked(() => held.set(null));
      size = now;
    });
    return (
      <Each of={held() ? [held()!] : []} key={(item) => item.run}>{(item) => {
        const now = untracked(item);
        return (
          <Overlay closing={leaving()} onCancel={() => close()} class="absolute inset-0" style={{ left: 0, right: 0, top: 0, bottom: 0 }}>
            <View testID="hold-layer" class="flex-1">
              <Button testID="hold-scrim" accessibilityLabel="Close" onPress={() => close()} class="absolute inset-0">
                <View class="flex-1" style={now.pointer ? undefined : { backgroundColor: token("scrim-held"), backdropFilter: "blur(4px)", opacity: lift.interpolate({ inputRange: [0, 1], outputRange: [0, 1], extrapolate: "clamp" }).mul(fly.interpolate({ inputRange: [0, 0.7], outputRange: [1, 0], extrapolate: "clamp" })) }} />
              </Button>
              <If when={now.emoji && !more()}><EmojiRow held={now} /></If>
              <If when={!more()}><Menu held={now} /></If>
              {/* Last: on its way to the composer it passes over the menu, never under it. */}
              <If when={!now.pointer}><Lifted held={now} /></If>
              <If when={more()}><MoreEmoji held={now} /></If>
            </View>
          </Overlay>
        );
      }}</Each>
    );
  }

  // A right click on selectable text is the browser's own menu to NSH: the page's host says where it was instead
  // (web/host.js), and the piece there opens its menu.
  const places = new Set<{ at: () => Promise<Box | null>; menu: (press: { x: number; y: number }) => void }>();
  if (platform.os === "web" && platform.desktop) {
    cleanup(host.on<{ x: number; y: number }>("web.holdMenu", (press) => {
      for (const place of places) void place.at().then((box) => {
        if (box && press.x >= box.x && press.x <= box.x + box.width && press.y >= box.y && press.y <= box.y + box.height) place.menu(press);
      });
    }));
  }

  return {
    open,
    place: (place: { at: () => Promise<Box | null>; menu: (press: { x: number; y: number }) => void }) => {
      places.add(place);
      return () => void places.delete(place);
    },
    close,
    move,
    release,
    /** Where a piece stands now, by its name; null when its row is not drawn. */
    stand: (id: () => string, at: () => Promise<Box | null>) => {
      const stand = { id, at };
      stands.add(stand);
      return () => void stands.delete(stand);
    },
    standsAt: (id: string): Promise<Box | null> => [...stands].find((stand) => untracked(stand.id) === id)?.at() ?? Promise.resolve(null),
    /** The piece a quote led to, tinted for a moment. */
    visited: () => visited(),
    visit: (id: string) => {
      visited.set(id);
      clearTimeout(leaves);
      leaves = setTimeout(() => visited.set(null), motion.held.visited);
    },
    held: () => held() !== null,
    /** The piece drawn on the layer now, so its place in the thread is empty until it is back, or its copy has landed in the composer. */
    lifted: () => (held() && !held()!.pointer ? held()!.id : null),
    /** It went to the composer: its place fills softly again, where one put back down is simply there. */
    flown: () => flying(),
    selecting: () => selecting(),
    /** Starts selecting in piece `id`; null ends it, if it is still `was`'s. */
    select: (id: string | null, was?: string) => {
      if (id === null && was !== undefined && untracked(selecting) !== was) return;
      selecting.set(id);
    },
    /** The finger that opened it is still down: its touches are the layer's. */
    owns: () => down,
    /** The thread's scroll or the system took the finger. */
    lost: () => {
      down = false;
      over.set(null);
    },
    Layer,
  };
}
export type HoldLayer = ReturnType<typeof createHoldLayer>;

const FADE = [0.96, 0.8, 0.6, 0.4, 0.2, 0.08];
function Fade(props: { edge: "top" | "bottom"; bare: boolean }) {
  const steps = props.edge === "top" ? FADE : [...FADE].reverse();
  return <View class={`absolute left-0 right-0 ${props.edge === "top" ? "top-0" : "bottom-0"}`}>{steps.map((opacity) => <View class={`h-[5px] ${props.bare ? "bg-background dark:bg-card" : "bg-card"}`} style={{ opacity }} />)}</View>;
}

/** Where a touch is, in the window. */
export const touchAt = (e: GestureResponderEvent) => ({ x: e.pageX, y: e.pageY });
