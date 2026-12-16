import { cleanup, computed, createMotion, effect, keyboardFrame, PanResponder, reduceMotion, safeArea, signal, Storage, Text, untracked, View, windowSize, type GestureResponderEvent, type JSX } from "nsh";
import { Button } from "nsh/base";
import { motion } from "../../core/motion/tokens";
import {
  DEFAULT_FLOAT_CORNER,
  DOCK,
  FLOAT_CORNER_KEY,
  FLOAT_DEFAULT,
  FLOAT_SIZE_KEY,
  anchoredScale,
  clampFloatFraction,
  dismissedDown,
  FLOAT_CONTROLS_MS,
  floatOrigin,
  floatSize,
  nearestFloatCorner,
  parseFloatCorner,
  parseFloatFraction,
  pinchedFloatWidth,
  resizedFloatWidth,
  toggledFloatFraction,
  type FloatCorner,
} from "../../core/screen/float";
import { Icon } from "../kit/Icon";
import { showAlert } from "../shell/alert";
import { slotFrame } from "../../core/screen/dock";
import { paneBottom } from "../shell/below";
import { desktopFrame, floatsShown, previewWidths, rightPaneHeight, rightPaneWidth } from "../shell/layout";
import { toolbarHeight } from "../shell/panes";
import { besideShown } from "../shell/nav";
import { screenSlot } from "../shell/screenSlot";

const EDGE = 12;
/** Under the page header. */
const HEADER = 56;
/** The chat composer, with room for a few lines of draft: the window stays above it. */
const COMPOSER = 140;
/** The corner grip's touch area, in the window's inner corner. */
const HANDLE = 36;
/** Two taps this close together are a double tap. */
const DOUBLE_TAP_MS = 300;
/** How far (pt) a finger may wander and still be a tap on the picture. */
const TAP_SLOP = 6;
/** A flick carries the window this much further than the finger (velocity × this). */
const FLICK = 0.08;
const ENTER = [...motion.ease.enter] as [number, number, number, number];
const EXIT = [...motion.ease.exit] as [number, number, number, number];
/** One breath of the attention ring, in and out as v0.3.1's. */
const BREATH_MS = 700;

/** One entry of the window's menu: in ⋯ (an action sheet), or, when Stop is the only one, Stop on its own. */
export interface FloatMenuItem {
  id: string;
  label: string;
  destructive?: boolean;
  run: () => void;
}

export interface ScreenFloatProps {
  /** Width over height of the picture; the window is exactly that shape. */
  ratio: () => number;
  title: () => string;
  /** How many screens may show here, and which this is; more than one, a tap on the title goes to the next. */
  count: () => number;
  index: () => number;
  onCycle: () => void;
  menu: () => FloatMenuItem[];
  /** Opens this screen's full view. */
  onOpen: () => void;
  /** Closes the window for this screen's Worker. */
  onHide: () => void;
  /** Keyboard toggle for a screen the person can type on, while there is one. */
  keyboard?: () => { open: boolean; toggle: () => void } | null;
  /** Room under the picture the hosted view needs (its key bar while the system keyboard is up). */
  extraHeight?: () => number;
  /** The person is typing on the screen with the keyboard up: the chat's composer is not in the way. */
  typing?: () => boolean;
  /** Something asks for the person: a ring in the seal colour. */
  attention?: () => boolean;
  /** What lies under the window's area at the bottom (the tab bar). */
  bottomInset?: () => number;
  /** What lies left of the window's area (the wide layout's left pane): it floats in the right pane. */
  leftInset?: () => number;
  /** The screen is laid out for its view (an agent's display): in a slot on wide it fills the slot, whatever its shape. */
  fills?: () => boolean;
  /** Draws the live view into the picture's exact size. */
  children: (picture: () => { width: number; height: number }) => JSX.Element;
}

const corner = signal<FloatCorner>(DEFAULT_FLOAT_CORNER);
const fraction = signal(FLOAT_DEFAULT);
let loaded = false;
/** Where the person left the window, as the Expo app kept it (the upgrade copies its keys). */
function loadPlace(): void {
  if (loaded) return;
  loaded = true;
  void Promise.all([Storage.getItem(FLOAT_CORNER_KEY), Storage.getItem(FLOAT_SIZE_KEY)])
    .then(([savedCorner, savedSize]) => {
      corner.set(parseFloatCorner(savedCorner));
      fraction.set(parseFloatFraction(savedSize));
    })
    .catch(() => undefined);
}

/** The distance between the first two fingers. */
function spread(e: GestureResponderEvent): number | null {
  const touches = e.nativeEvent?.touches ?? e.touches;
  if (!touches || touches.length < 2) return null;
  return Math.hypot(touches[0].pageX - touches[1].pageX, touches[0].pageY - touches[1].pageY);
}

/**
 * The one floating window for every agent screen: Phone use, an agent's display, the Mac. Like a system
 * picture-in-picture, the picture is the whole window: it follows a finger and settles in the nearest corner,
 * a pinch or the inner corner resizes it, a swipe down past the bottom hides it. Its few controls
 * (the title, Stop or ⋯, Hide and Open) come with the window and with a tap, and fade by themselves; a tap on the picture while they show opens the
 * screen's full view. Mounted once above the app's sections by ScreenFloatHost.
 */
export function ScreenFloat(props: ScreenFloatProps) {
  loadPlace();
  const extra = () => props.extraHeight?.() ?? 0;
  untracked(() => floatsShown.set(floatsShown() + 1));
  cleanup(() => untracked(() => floatsShown.set(Math.max(0, floatsShown() - 1))));
  // In its slot on wide (ui/shell/screenSlot.ts, core/screen/dock.ts): a strip at the right of the right pane, or below
  // the preview, which the page leaves free; the window stays there, the handle beside it sizes it.
  const docked = () => screenSlot() !== null;
  const place = () => corner();
  const ratio = () => (props.ratio() > 0 ? props.ratio() : 9 / 20);
  /** The window's picture in its slot, in the window's coordinates; null while it floats. */
  const dockFrame = () => {
    const slot = screenSlot();
    if (!slot) return null;
    const window = windowSize();
    const right = window.width - safeArea().right;
    const paneEnd = paneBottom() ?? window.height - safeArea().bottom;
    const top = paneEnd - rightPaneHeight();
    // A tablet's keyboard (Brain's composer focused) takes the strip's bottom: the window stays above it.
    const keyboard = keyboardFrame().height;
    const bottom = Math.max(top, Math.min(paneEnd, keyboard > 0 ? window.height - keyboard : Infinity));
    const column = besideShown() ? previewWidths().preview : rightPaneWidth();
    // On a desktop window the strip leaves the top bar to the right column's toggle (ui/shell/PaneToggles.tsx).
    const band = slot.kind === "strip" && desktopFrame() ? toolbarHeight() - DOCK.gap : 0;
    const rect = slot.kind === "strip"
      ? { left: right - slot.width, top: top + band, width: slot.width, height: bottom - top - band }
      : { left: right - column, top: paneEnd - slot.height, width: column, height: slot.height };
    const frame = slotFrame({ width: rect.width, height: rect.height - extra() }, DOCK.gap, props.fills?.() ?? false, ratio());
    return { x: rect.left + frame.x, y: rect.top + frame.y, width: frame.width, height: frame.height };
  };
  const area = () => {
    const window = windowSize();
    const insets = safeArea();
    const keyboard = keyboardFrame().height;
    return {
      left: Math.max(insets.left, props.leftInset?.() ?? 0),
      top: insets.top + HEADER,
      right: window.width - insets.right,
      bottom: window.height - (keyboard > 0 ? keyboard : Math.max(insets.bottom, props.bottomInset?.() ?? 0)) - (props.typing?.() ? 0 : COMPOSER),
    };
  };
  // The picture has the screen's exact shape (or, in a slot, the slot's, which a display takes), so it fills the
  // window; the window never reaches the composer or the keyboard.
  const picture = () => {
    const frame = dockFrame();
    if (frame) return { width: frame.width, height: frame.height };
    const a = area();
    return floatSize(ratio(), fraction(), { width: a.right - a.left, height: windowSize().height }, Math.max(0, a.bottom - a.top - 2 * EDGE - extra()));
  };
  const size = () => ({ width: picture().width, height: picture().height + extra() });
  const origin = () => {
    const frame = dockFrame();
    return frame ? { x: frame.x, y: frame.y } : floatOrigin(place(), area(), size(), EDGE);
  };

  // Every move is the window's transform, run natively: the layout changes only when a finger lets go.
  const glide = createMotion();
  const settle = (from: { tx: number; ty: number; scale?: number }) => {
    glide.translateX.set(from.tx);
    glide.translateY.set(from.ty);
    glide.scale.set(from.scale ?? 1);
    void glide.play({ keyframes: { translateX: [from.tx, 0], translateY: [from.ty, 0], scale: [from.scale ?? 1, 1] }, spring: motion.spring });
  };

  // The controls: shown as the window comes (so the person sees whose it is and where Stop is) and by a tap, gone a
  // few seconds later.
  const controls = signal(false);
  const fade = createMotion({ initial: { opacity: 0 } });
  let hideTimer: ReturnType<typeof setTimeout> | null = null;
  const stopHideTimer = () => {
    if (hideTimer !== null) clearTimeout(hideTimer);
    hideTimer = null;
  };
  const hideControls = () => {
    stopHideTimer();
    void fade.play({ keyframes: { opacity: [1, 0] }, duration: motion.dur.base, easing: EXIT }).then(({ finished }) => finished && controls.set(false));
  };
  const showControls = () => {
    stopHideTimer();
    if (!untracked(controls)) {
      controls.set(true);
      void fade.play({ keyframes: { opacity: [0, 1] }, duration: motion.dur.fast, easing: ENTER });
    }
    hideTimer = setTimeout(hideControls, FLOAT_CONTROLS_MS);
  };
  cleanup(stopHideTimer);
  untracked(showControls);

  // A tap shows the controls; with them showing, a tap opens the full view; two quick taps go between the default
  // and the large size.
  let lastTap = 0;
  let pendingOpen: ReturnType<typeof setTimeout> | null = null;
  const cancelOpen = () => {
    if (pendingOpen !== null) clearTimeout(pendingOpen);
    pendingOpen = null;
  };
  cleanup(cancelOpen);
  const toggleSize = () => {
    const next = toggledFloatFraction(untracked(fraction));
    fraction.set(next);
    void Storage.setItem(FLOAT_SIZE_KEY, String(next)).catch(() => undefined);
  };
  const tapPicture = () => {
    const now = Date.now();
    if (now - lastTap < DOUBLE_TAP_MS && !untracked(docked)) {
      lastTap = 0;
      cancelOpen();
      toggleSize();
      return;
    }
    lastTap = now;
    if (!untracked(controls)) {
      showControls();
      return;
    }
    cancelOpen();
    pendingOpen = setTimeout(() => {
      pendingOpen = null;
      props.onOpen();
    }, DOUBLE_TAP_MS);
  };

  // The whole window follows a finger; two fingers resize it. Let go, it settles in the nearest corner, or, swiped
  // down past the bottom, it goes.
  let pinch: { from: number; width: number } | null = null;
  let resized: number | null = null;
  const commitWidth = (visual: number) => {
    const a = untracked(area);
    fraction.set(clampFloatFraction(visual / Math.max(1, a.right - a.left)));
    void Storage.setItem(FLOAT_SIZE_KEY, String(untracked(fraction))).catch(() => undefined);
    const after = untracked(size);
    // From the size the finger left it at, at the same corner, to the size it is now.
    settle(anchoredScale(untracked(place), after, visual / Math.max(1, after.width)));
  };
  const scaleTo = (width: number) => {
    const now = untracked(size);
    const s = width / Math.max(1, now.width);
    const shift = anchoredScale(untracked(place), now, s);
    glide.scale.set(s);
    glide.translateX.set(shift.tx);
    glide.translateY.set(shift.ty);
  };
  // The corner grip has the finger: the window does not take it over.
  let gripping = false;
  // The window has the finger from the first touch on the picture (no button there to hand it over: on Android the
  // picture's native view would keep it, and the page under the window would scroll); one that barely moves is a tap.
  let moved = false;
  const pan = PanResponder.create({
    onStartShouldSetPanResponder: () => !gripping,
    onStartShouldSetPanResponderCapture: (e) => !gripping && spread(e) !== null && !untracked(docked),
    // The controls take a tap; a move of a few points is the window's, wherever it began.
    onMoveShouldSetPanResponderCapture: (e, g) => !gripping && ((spread(e) !== null && !untracked(docked)) || Math.abs(g.dx) > 6 || Math.abs(g.dy) > 6),
    onPanResponderGrant: () => {
      glide.stop();
      pinch = null;
      resized = null;
      moved = false;
    },
    onPanResponderMove: (e, g) => {
      if (!moved && Math.abs(g.dx) <= TAP_SLOP && Math.abs(g.dy) <= TAP_SLOP && spread(e) === null) return;
      // In its slot the window stays: a drag there is neither a tap nor a move.
      if (untracked(docked)) {
        moved = true;
        return;
      }
      if (!moved) cancelOpen();
      moved = true;
      untracked(() => {
        const apart = docked() ? null : spread(e);
        if (apart !== null) {
          pinch ??= { from: apart, width: size().width };
          resized = pinchedFloatWidth(pinch.width, pinch.from, apart, area().right - area().left);
          scaleTo(resized);
          return;
        }
        if (pinch) return; // a finger of a pinch that lifts first does not drag the window
        glide.translateX.set(g.dx);
        glide.translateY.set(g.dy);
      });
    },
    onPanResponderRelease: (_e, g) => {
      if (!moved) {
        tapPicture();
        return;
      }
      if (untracked(docked)) return;
      untracked(() => {
        if (resized !== null) {
          commitWidth(resized);
          pinch = null;
          resized = null;
          return;
        }
        if (pinch) {
          pinch = null;
          settle({ tx: 0, ty: 0 });
          return;
        }
        const start = origin();
        const left = { x: start.x + g.dx, y: start.y + g.dy };
        const box = size();
        const center = { x: left.x + g.vx * FLICK + box.width / 2, y: left.y + g.vy * FLICK + box.height / 2 };
        if (dismissedDown(center, { dx: g.dx, dy: g.dy }, area())) {
          void glide.play({ keyframes: { translateX: [g.dx, g.dx], translateY: [g.dy, windowSize().height - start.y], opacity: [1, 0] }, duration: motion.dur.base, easing: EXIT }).then(() => {
            props.onHide();
            glide.reset();
          });
          return;
        }
        const next = nearestFloatCorner(center, area());
        const end = floatOrigin(next, area(), box, EDGE);
        corner.set(next);
        settle({ tx: left.x - end.x, ty: left.y - end.y });
        void Storage.setItem(FLOAT_CORNER_KEY, next).catch(() => undefined);
      });
    },
    onPanResponderTerminate: () => {
      pinch = null;
      resized = null;
      settle({ tx: 0, ty: 0 });
    },
  });

  // The inner corner resizes with one finger along the diagonal, the shape locked; a flick carries on a little.
  let startWidth = 0;
  const handle = PanResponder.create({
    onStartShouldSetPanResponder: () => true,
    onPanResponderTerminationRequest: () => false,
    onPanResponderGrant: () => {
      gripping = true;
      glide.stop();
      startWidth = untracked(size).width;
    },
    onPanResponderMove: (_e, g) => untracked(() => scaleTo(clampWidth(resizedFloatWidth(startWidth, ratio(), { x: g.dx, y: g.dy }, place())))),
    onPanResponderRelease: (_e, g) => {
      gripping = false;
      untracked(() => commitWidth(clampWidth(resizedFloatWidth(startWidth, ratio(), { x: g.dx + g.vx * FLICK, y: g.dy + g.vy * FLICK }, place()))));
    },
    onPanResponderTerminate: () => {
      gripping = false;
      settle({ tx: 0, ty: 0 });
    },
  });
  const clampWidth = (width: number) => {
    const span = area().right - area().left;
    return clampFloatFraction(width / Math.max(1, span)) * span;
  };

  const tapTitle = () => {
    showControls();
    if (props.count() > 1) props.onCycle();
  };
  const openMenu = async (items: FloatMenuItem[]) => {
    stopHideTimer();
    const answer = await showAlert({
      title: props.title(),
      presentation: "actionSheet",
      actions: [...items.map((item) => ({ id: item.id, label: item.label, role: item.destructive ? ("destructive" as const) : undefined })), { id: "cancel", label: "Cancel", role: "cancel" as const }],
    }).catch(() => null);
    items.find((item) => item.id === answer?.action)?.run();
    if (untracked(controls)) hideTimer = setTimeout(hideControls, FLOAT_CONTROLS_MS);
  };
  // Stop alone stands as its own button; with more to choose from, all of it is in ⋯.
  const stop = () => {
    const items = props.menu();
    return items.length === 1 && items[0].id === "stop" ? items[0] : null;
  };

  const cycles = () => props.count() > 1;
  // The grip sits in the corner opposite the one the window is anchored to, so dragging it outward grows the window.
  const handleLeft = () => place().endsWith("right");
  const handleTop = () => place().startsWith("bottom");
  const icon = "size-11 items-center justify-center rounded-full active:bg-white/20";

  // Until the window's size is known the float would have none: nothing to press, so nothing is drawn.
  const sized = computed(() => windowSize().width > 0);
  return <View class="absolute" style={{ left: 0, top: 0 }}>{sized() ? untracked(frame) : null}</View>;

  function frame() {
  return (
    <View
      {...pan.panHandlers}
      testID="screen-float"
      accessibilityLabel={`Screen of ${props.title()}`}
      class="absolute overflow-hidden rounded-2xl bg-black shadow-float"
      style={{ left: origin().x, top: origin().y, width: size().width, height: size().height, opacity: glide.opacity, transform: glide.transform }}
    >
      <View style={{ width: picture().width, height: picture().height + extra() }}>{props.children(picture)}</View>
      {/* Over the picture: its touches are the window's (a tap, a drag, a pinch), never the remote page's. */}
      <View testID="screen-float-picture" accessibilityLabel={`Show controls for ${props.title()}`} role="button" class="absolute inset-x-0 top-0" style={{ height: picture().height }} />
      <If when={controls()}>
        {/* Between the buttons, a tap goes through to the picture (it opens the full view). */}
        <View testID="screen-float-controls" class="absolute inset-x-0 top-0 justify-between" style={{ height: picture().height, opacity: fade.opacity, backgroundColor: "rgba(0,0,0,0.38)", pointerEvents: "box-none" }}>
          <View class="flex-row items-center pr-0.5" style={{ paddingLeft: handleTop() && handleLeft() && !docked() ? HANDLE - 4 : 12, pointerEvents: "box-none" }}>
            <Button testID="screen-float-title" accessibilityLabel={cycles() ? `${props.title()}, ${props.index() + 1} of ${props.count()}, show the next` : props.title()} onPress={tapTitle} class="min-h-[44px] min-w-0 flex-1 justify-center">
              <Text class="text-sub font-semibold text-white line-clamp-1">{cycles() ? `${props.title()}  ${props.index() + 1}/${props.count()}` : props.title()}</Text>
            </Button>
            <Button testID="screen-float-hide" accessibilityLabel="Hide" onPress={props.onHide} class={icon}>
              <Icon name="close" size={18} tone="onBlack" />
            </Button>
          </View>
          <View class="flex-row items-center justify-between px-0.5 pb-0.5" style={{ paddingLeft: !handleTop() && handleLeft() && !docked() ? HANDLE - 4 : 2, paddingRight: !handleTop() && !handleLeft() && !docked() ? HANDLE - 4 : 2, pointerEvents: "box-none" }}>
            <View class="flex-row items-center" style={{ pointerEvents: "box-none" }}>
              <If when={stop()}>{(item) => <Button testID="screen-float-stop" accessibilityLabel={`Stop ${props.title()}`} onPress={() => item().run()} class={icon}><Icon name="stop" size={18} tone="seal" /></Button>}</If>
              <If when={props.keyboard?.()}>{(kb) => <Button testID="screen-float-keyboard" accessibilityLabel={kb().open ? "Hide keyboard" : "Show keyboard"} onPress={() => kb().toggle()} class={`${icon} ${kb().open ? "bg-white/20" : ""}`}><Icon name="keyboard" size={18} tone="onBlack" /></Button>}</If>
              <If when={!stop() && props.menu().length > 0}><Button testID="screen-float-options" accessibilityLabel={`Options for ${props.title()}`} onPress={() => void openMenu(props.menu())} class={icon}>
                  <Icon name="more-horizontal" size={18} tone="onBlack" />
                </Button></If>
            </View>
            <Button testID="screen-float-open" accessibilityLabel={`Open ${props.title()}`} onPress={props.onOpen} class="size-11 items-center justify-center rounded-full bg-white/20 active:bg-white/30">
              <Icon name="expand" size={18} tone="onBlack" />
            </Button>
          </View>
        </View>
      </If>
      {/* A hairline, so the black window keeps its edge on a dark page; no frame of its own. */}
      <View class="absolute inset-0 rounded-2xl border border-white/10" style={{ pointerEvents: "none" }} />
      <If when={props.attention?.()}><AttentionRing /></If>
      {/* Docked, the strip sets the size. The grip is drawn with the controls; its corner resizes at any time. */}
      <If when={!docked()}>
        <View {...handle.panHandlers} testID="screen-float-resize" accessibilityLabel="Resize" class="absolute items-center justify-center"
          style={{ width: HANDLE, height: HANDLE, ...(handleLeft() ? { left: 0 } : { right: 0 }), ...(handleTop() ? { top: 0 } : { bottom: 0 }) }}>
          <If when={controls()}><View style={{
            width: 12, height: 12, opacity: fade.opacity, borderColor: "rgba(255,255,255,0.9)",
            ...(handleLeft() ? { borderLeftWidth: 2.5 } : { borderRightWidth: 2.5 }),
            ...(handleTop() ? { borderTopWidth: 2.5 } : { borderBottomWidth: 2.5 }),
            ...(handleLeft() && handleTop() ? { borderTopLeftRadius: 6 } : handleLeft() ? { borderBottomLeftRadius: 6 } : handleTop() ? { borderTopRightRadius: 6 } : { borderBottomRightRadius: 6 }),
          }} /></If>
        </View>
      </If>
    </View>
  );
  }
}

/** A ring in the seal colour that keeps breathing while something asks for the person, natively; with less motion asked for, it stays lit. */
function AttentionRing() {
  const breath = createMotion();
  effect(() => {
    if (reduceMotion()) {
      breath.reset();
      return;
    }
    void breath.play({ keyframes: { opacity: [1, 0.2] }, duration: BREATH_MS, easing: "easeInOut", iterations: "infinite", direction: "alternate" });
  });
  cleanup(() => breath.stop());
  return <View testID="screen-float-attention" class="absolute inset-0 rounded-2xl border-[3px] border-seal" style={{ pointerEvents: "none", opacity: breath.opacity }} />;
}
