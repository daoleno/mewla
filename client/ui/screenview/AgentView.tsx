import { cleanup, computed, createAnimatedValue, effect, Image, PanResponder, platform, reduceMotion, safeArea, Scroll, signal, Text, untracked, View, windowSize } from "nsh";
import { Button } from "nsh/base";
import { BackHandler } from "nsh/mobile";
import { CAPSULE } from "../../core/shell/capsule";
import { backMark } from "../../core/tray/model";
import { motion } from "../../core/motion/tokens";
import { screenActs, siteName, standsAsPage, stepWords, type Still } from "../../core/screen/still";
import { mayUseScreen } from "../../core/sessions/workerStatusPresentation";
import { Icon } from "../kit/Icon";
import { headerSize } from "../kit/density";
import { inFront } from "../kit/inFront";
import { Spinner } from "../kit/kit";
import { createMenuAnchor, showMenu, type MenuItem } from "../kit/Menu";
import { curve } from "../kit/moves";
import { isMacApp } from "../mac/app";
import { canShowFullSize, needsSoftKeyboard } from "../more/screen/RemoteView";
import { createStage, StageBody, type Stage } from "../more/screen/Stage";
import { ZoomImage } from "../more/files/FilePreview";
import { agentDisplays, displayOfWorker } from "../screenfloat/agentDisplays";
import { current, workers } from "../session";
import { Capsule } from "../shell/Capsule";
import { MoreAction } from "../shell/HeaderAction";
import { leftShown, MAC_RAIL_WIDTH, macRail, onPhoneLayout, paneWidth, wide } from "../shell/layout";
import { CapsuleBack, PageHeader, PageStack } from "../shell/NavPage";
import { tray } from "../tray/state";
import { agentView, agentViewUp, reserved, type AgentViewRequest } from "./open";
import { phoneViewShape, phoneViewTop } from "./room";
import { createTurns, followStills } from "./stills";

/** From this width the still is shown whole rather than across: a phone's page across a desktop would be a poster. */
const WIDE = 700;
/** The card's picture is cut to this shape (chat/ScreenPicture.tsx). */
const CARD_SHAPE = 16 / 10;
/** Over the whole app on a phone; on wide over the pages and under the pane toggles (shell/PaneToggles.tsx, 20). */
const OVER = 40;
const UNDER_TOGGLES = 15;
/** The live picture may be laid out for this view a moment after it comes: the still waits for that, this long at most. */
const LAID_OUT_MS = 1_600;
/** With no live picture by then, the view says so, and the still keeps up with the page. */
const LATE_MS = 3_000;
/** Pulled down this far, or flicked, it closes. */
const PULL = 110;
const FLICK = 0.6;

/** The one full view over the app (Shell.tsx): the chat under it stays as it is, so closing is back in its place at once. */
export function AgentViewHost() {
  // Keep the exact WebView that owns the prepared peer. Cold opens are independent.
  const item = () => agentView() ?? reserved();
  return <Each of={item() ? [item()!] : []} key={(r) => r.slot ? -r.slot : r.run}>{(request) => <AgentView request={request()} />}</Each>;
}

function AgentView(props: { request: AgentViewRequest }) {
  const { worker, still, from } = untracked(() => props.request);
  const active = () => props.request.run !== 0;
  const server = untracked(current)?.id;
  const stage = createStage({ server: current, active: () => active() && props.request.live, standby: () => !active(), focus: worker, over: true });
  // The page went while the person looked on (its window, or the agent's last page in it): its last picture stays.
  const emptied = () => {
    const id = stage.current()?.id;
    return Boolean(id && displayOfWorker(stage.displays() ?? [], id)?.blank) && !mayUseScreen(workers().find((w) => w.id === id));
  };
  const over = computed(() => props.request.live && !stage.issue() && stage.displays() !== null && (!stage.current() || emptied()));
  const live = () => props.request.live && !over();
  /** The picture under the live one: the card's as it was pressed, the last kept one once the agent is done. */
  const last = signal<Still | null>(still);
  let watched = worker;
  effect(() => {
    const id = stage.current()?.id;
    if (id) watched = id;
  });
  effect(() => {
    const at = current();
    if (active() && at && (over() || (!props.request.live && !still))) return untracked(() => followStills(at, watched, { live: false, fit: phoneViewShape }, async (kept) => last.set(kept)));
  });
  // Opened from its line, with no picture in hand: the page as it was last, if it stands as a page here, until it is live.
  if (active() && props.request.live && !still) {
    const at = untracked(current);
    if (at) cleanup(followStills(at, worker, { live: false, fit: phoneViewShape }, async (kept) => {
      if (!untracked(ready) && !untracked(last) && standsAsPage(kept, untracked(() => ({ width: room(), height: windowSize().height - top() })))) last.set(kept);
    }));
  }
  // 0: the card's picture in the chat; 1: the whole view.
  const open = createAnimatedValue(0);
  const pull = createAnimatedValue(0);
  const leaving = signal(false);
  // On wide it is a page of the right pane, as every other: the tray's pane and the toggles stay.
  const before = () => (leftShown() ? paneWidth() : macRail() ? MAC_RAIL_WIDTH : 0);
  const left = () => before() + safeArea().left;
  const room = () => windowSize().width - left() - safeArea().right;
  const bar = signal(0);
  const top = () => (onPhoneLayout() ? phoneViewTop() : bar());
  /** The still's width here: the view's, and on a wide window no more than shows it whole. */
  const width = () => {
    const shown = last();
    return room() < WIDE || !shown ? room() : Math.min(room(), (windowSize().height - top()) * (shown.width / shown.height));
  };
  const side = () => (room() - width()) / 2;
  /** The last picture is of a page in another shape than this view (a desktop's on a phone): it is shown as a picture. */
  const framed = () => !live() && !!last() && !standsAsPage(last()!, { width: room(), height: windowSize().height - top() });
  const home = signal(from);

  /** The live picture is there, in this view's shape (or it will not be: what the stage says then is shown). */
  const ready = signal(false);
  let patience: ReturnType<typeof setTimeout> | undefined;
  effect(() => {
    const session = stage.session();
    const phase = session?.phase();
    const laidOut = session?.reflow().on;
    const issue = stage.issue();
    untracked(() => {
      if (!active() || !live() || ready()) return;
      if (issue || phase === "lost" || session?.locked()) return ready.set(true);
      if (phase !== "live") return;
      if (laidOut) return ready.set(true);
      patience ??= setTimeout(() => ready.set(true), LAID_OUT_MS);
    });
  });
  cleanup(() => clearTimeout(patience));

  // A live picture that takes long, or finds no way here at all: never a still that passes for it.
  const overdue = signal(false);
  effect(() => {
    if (!active() || !props.request.live) return;
    const lateness = setTimeout(() => overdue.set(true), LATE_MS);
    return () => clearTimeout(lateness);
  });
  const waits = computed(() => active() && live() && !ready() && (overdue() || !last()));
  const fresh = createTurns();
  effect(() => {
    const at = current();
    if (!waits() || !at || !inFront()) return;
    return untracked(() => followStills(at, stage.current()?.id ?? worker, { live: true, fit: phoneViewShape }, fresh.show));
  });
  cleanup(fresh.end);

  const go = (to: 0 | 1) => {
    if (untracked(reduceMotion)) return open.timing(to, { duration: motion.dur.fast, easing: "linear" });
    return open.timing(to, { duration: to ? motion.dur.move : motion.dur.base + 40, easing: curve(to ? "enter" : "move") });
  };
  // It grows once its picture is drawn, so its first frame is the card and not an empty sheet.
  const drawn = signal(false);
  let revealed = false;
  effect(() => {
    const request = props.request;
    clearTimeout(patience);
    patience = undefined;
    revealed = false;
    leaving.set(false);
    ready.set(false);
    overdue.set(false);
    home.set(request.from);
    last.set(request.still);
    drawn.set(!!request.run && !request.still);
    pull.set(0);
    if (!request.run) return;
    const undrawn = setTimeout(() => drawn.set(true), 200);
    return () => clearTimeout(undrawn);
  });
  effect(() => {
    if (active() && drawn()) untracked(() => void go(1).then(({ finished }) => finished && !leaving() && active() && agentViewUp.set(true)));
  });
  // The WebView can be playing behind the still while layout catches up.
  // Record the first reveal of this card, never a later switch or resume.
  effect(() => {
    const session = stage.session();
    if (revealed || !drawn() || !ready() || leaving() || !live() || stage.current()?.id !== worker || session?.phase() !== "live") return;
    revealed = true;
    session.revealed(props.request.pressedAt);
  });

  const close = async () => {
    if (untracked(leaving)) return;
    leaving.set(true);
    stage.setTyping(false);
    home.set(await props.request.place().catch(() => null));
    agentViewUp.set(false);
    await go(0);
    if (untracked(agentView)?.run === props.request.run) agentView.set(null);
  };
  cleanup(() => agentViewUp.set(false));
  // Another computer: this one's view goes with it.
  effect(() => {
    if (current()?.id !== server) untracked(() => agentView.set(null));
  });
  effect(() => { if (active()) onAndroidBack(() => { void close(); return true; }); });

  const drag = PanResponder.create({
    onMoveShouldSetPanResponder: (_e, g) => g.dy > 6 && g.dy > Math.abs(g.dx),
    onPanResponderMove: (_e, g) => pull.set(Math.max(0, g.dy)),
    onPanResponderRelease: (_e, g) => {
      if (g.dy > PULL || (g.dy > 24 && g.vy > FLICK)) {
        void pull.timing(0, { duration: motion.dur.base, easing: curve("move") });
        void close();
      } else void pull.spring(0, motion.spring);
    },
    onPanResponderTerminate: () => void pull.spring(0, motion.spring),
  });

  // The picture goes from the card's place to the top of the view, both as wide as they are: one scale, one move.
  const flat = computed(() => reduceMotion() || !home());
  const scale = () => (flat() ? 1 : open.interpolate({ inputRange: [0, 1], outputRange: [home()!.width / width(), 1] }));
  const x = () => (flat() ? 0 : open.interpolate({ inputRange: [0, 1], outputRange: [home()!.x - left() - side() * (home()!.width / width()), 0] }));
  const y = () => (flat() ? 0 : open.interpolate({ inputRange: [0, 1], outputRange: [home()!.y - top(), 0] }));
  const early = open.interpolate({ inputRange: [0, 0.45], outputRange: [0, 1], extrapolate: "clamp" });
  const late = open.interpolate({ inputRange: [0.35, 1], outputRange: [0, 1], extrapolate: "clamp" });
  // Grown out of a card that stays where it is, the picture is whole from the first frame; with no card, it fades.
  const shows = () => (!drawn() ? 0 : flat() || leaving() ? open.interpolate({ inputRange: [0, leaving() && !flat() ? 0.25 : 1], outputRange: [0, 1], extrapolate: "clamp" }) : 1);

  return (
    <View testID={active() ? "agent-view" : "agent-standby"} accessibilityElementsHidden={!active()} class="absolute bottom-0 right-0 top-0" style={{ left: before(), zIndex: before() || wide() ? UNDER_TOGGLES : OVER, opacity: active() ? 1 : 0, pointerEvents: !active() || leaving() ? "none" : "auto" }} role="dialog" accessibilityLabel={props.request.title}>
      <View class="absolute inset-0 bg-background" style={{ opacity: early }} onPress={() => {}} accessibilityElementsHidden />
      {/* The app's own header (a Session's), drawn before the picture: its fade is for a page that scrolls under it, and this one does not. */}
      <View class="absolute bottom-0 top-0" style={{ left: safeArea().left, width: room(), opacity: late, transform: [{ translateY: pull }], pointerEvents: "box-none" }}>
        <View style={{ height: top() || undefined }} {...drag.panHandlers}>
          <If when={active()}><Header stage={stage} title={props.request.title} live={live()} waits={waits} worker={worker} onClose={() => void close()} onHeight={(height) => bar.set(height)} /></If>
        </View>
      </View>
      <View class="absolute bottom-0 overflow-hidden" style={{ left: safeArea().left, width: room(), top: top(), transformOrigin: "top left", opacity: shows(), transform: [{ translateX: x() }, { translateY: y() }, { translateY: pull }, { scale: scale() }] }}>
        <View class={`absolute inset-0 ${framed() ? "bg-background" : "bg-black"}`} style={{ opacity: early, backgroundColor: stage.issue() || framed() ? undefined : last()?.edge }} />
        <If when={live() || (over() && !last())}>
          <View testID={active() ? "agent-view-live" : "agent-standby-live"} class="absolute inset-0" style={{ opacity: ready() || over() ? 1 : 0 }}>
            <StageBody stage={stage} serverName={current()?.name ?? "This computer"} />
          </View>
        </If>
        <If when={last()}>{(picture) => <Cover src={picture().src} shape={picture().width / picture().height} width={width} side={side} over={() => live() && ready()} zoom={!live()} framed={framed()} rest={early} fresh={fresh} onDrawn={() => drawn.set(true)} />}</If>
        <If when={waits()}>
          <View testID="agent-view-wait" class="absolute inset-0 items-center justify-center" style={{ pointerEvents: "none" }}>
            <View class="size-11 items-center justify-center rounded-full bg-black/60"><Spinner size={20} tone="onBlackSoft" /></View>
          </View>
        </If>
      </View>
    </View>
  );
}

/** Android's Back while the view is up; a browser has its own back (NSH's web runtime has no `BackHandler.on`). */
function onAndroidBack(listener: () => boolean): void {
  if (platform.os === "web") return;
  cleanup(BackHandler.on("press", listener));
}

/**
 * The card's picture, at the view's width and from its top, until the live one is there. Its first part has the card's
 * own shape, so the first frame is the card; what the card cut off comes as it grows. Newer ones (`fresh`) stand over it.
 */
function Cover(props: { src: string; shape: number; width: () => number; side: () => number; over: () => boolean; zoom: boolean; framed: boolean; fresh: ReturnType<typeof createTurns>; onDrawn: () => void; rest: ReturnType<ReturnType<typeof createAnimatedValue>["interpolate"]> }) {
  const height = () => props.width() / props.shape;
  const cut = () => Math.min(height(), props.width() / CARD_SHAPE);
  const image = () => <Image src={props.src} fadeDuration={0} onLoad={props.onDrawn} accessibilityElementsHidden style={{ width: props.width(), height: height() }} />;
  const newer = (n: 1 | 2, still: () => Still | null) => (
    <If when={still()}>
      <View class="absolute inset-0 bg-background" style={{ zIndex: props.fresh.top() === n ? 1 : 0, backgroundColor: still()!.edge }}>
        <Image testID="agent-view-newer" src={still()!.src} fadeDuration={0} onLoad={() => props.fresh.drawn(n)} accessibilityElementsHidden
          class="absolute left-0 top-0" style={{ width: props.width(), height: (props.width() * still()!.height) / still()!.width }} />
      </View>
    </If>
  );
  return (
    <If when={!props.zoom} else={<View class="absolute inset-0">
      <If when={props.framed} else={<ZoomImage testID="agent-view-last" src={props.src} name="The last picture" onFail={() => {}} />}>
        <FramedStill src={props.src} shape={props.shape} />
      </If>
    </View>}>
      <View testID="agent-view-still" class="absolute bottom-0 top-0" style={{ left: props.side(), width: props.width(), opacity: props.over() ? 0 : 1, pointerEvents: "none", transitionProperty: "opacity", transitionDuration: motion.dur.base }}>
        <If when={height() > cut() + 1}><View class="absolute left-0 top-0" style={{ opacity: props.rest }}>{image()}</View></If>
        <View class="absolute left-0 top-0 overflow-hidden" style={{ width: props.width(), height: cut() }}>{image()}</View>
        <View class="absolute inset-0" style={{ opacity: props.rest }}>
          {newer(1, props.fresh.first)}
          {newer(2, props.fresh.second)}
        </View>
      </View>
    </If>
  );
}

/** From the edges of the view to a picture in its frame. */
const FRAME_GAP = 16;

/** A page in another shape than the view is a picture of one: whole, in a frame, on the app's own ground. Two fingers bring it closer. */
function FramedStill(props: { src: string; shape: number }) {
  const box = signal({ width: 0, height: 0 });
  const width = () => Math.max(0, Math.min(box().width - 2 * FRAME_GAP, (box().height - 2 * FRAME_GAP - safeArea().bottom) * props.shape));
  return (
    <View class="flex-1" onLayout={({ bounds }) => box.set({ width: bounds.size.width, height: bounds.size.height })}>
      <Scroll keyboardShouldPersistTaps="handled" class="flex-1" contentClass="grow items-center" contentStyle={{ paddingTop: FRAME_GAP }} maximumZoomScale={4} minimumZoomScale={1} accessibilityLabel="Zoomable image preview">
        <View testID="agent-view-framed" class="overflow-hidden rounded-(--radius-control) border border-border bg-ph" style={{ width: width(), aspectRatio: props.shape }}>
          <Image testID="agent-view-last" src={props.src} fadeDuration={0} accessibilityLabel="The last picture" class="h-full w-full" />
        </View>
      </Scroll>
    </View>
  );
}

/**
 * The app's header on it: a phone's capsule as a Session's (Back, the name, what it does and where under it, ⋯), else the
 * bar every page has. Back goes to the chat, where the picture came from.
 */
function Header(props: { stage: Stage; title: string; live: boolean; waits: () => boolean; worker: string; onClose: () => void; onHeight: (height: number) => void }) {
  const stage = props.stage;
  const agent = () => stage.current();
  const display = () => displayOfWorker(agentDisplays(), agent()?.id ?? props.worker);
  /** Another agent's screen was picked in the switcher: it is called what it is. */
  const name = () => (agent() && agent()!.id !== props.worker ? agent()!.name : props.title);
  const site = () => siteName(stage.host() || display()?.page);
  const said = () => {
    if (!props.live) return "Done";
    if (props.waits()) return "Connecting";
    if (agent()?.stopped) return ["Stopped", site()].filter(Boolean).join(" · ");
    const found = workers().find((w) => w.id === (agent()?.id ?? props.worker));
    const acts = screenActs(display(), mayUseScreen(found));
    const words = acts ? stepWords(display()?.step, name()) : "";
    return [words, words.includes(site()) ? "" : site()].filter(Boolean).join(" · ") || "Its screen";
  };
  const several = () => stage.agents().length > 1;
  const size = headerSize();
  const phone = onPhoneLayout();
  const anchor = createMenuAnchor();
  const held = signal(false);
  /** Its turn is over: there is nothing to stop. */
  const ended = (id: string) => ["done", "failed"].includes(workers().find((w) => w.id === id)?.status ?? "");
  const items = (): MenuItem[] => {
    const a = agent();
    if (!props.live || !a) return [];
    return [
      ...(stage.canFront() && !a.front ? [{ id: "front", label: `Show on ${current()?.name ?? "this computer"}`, disabled: stage.busy() }] : []),
      ...(needsSoftKeyboard() ? [{ id: "keyboard", label: "Keyboard", disabled: !stage.live() }] : []),
      ...(stage.live() && canShowFullSize() ? [{ id: "full", label: "Full size" }] : []),
      ...(stage.session()?.phase() === "lost" ? [{ id: "reconnect", label: "Reconnect" }] : []),
      ...(a.handoff ? [{ id: "done", label: "Close this page", disabled: stage.busy() }]
        : a.stopped ? [{ id: "resume", label: "Resume", disabled: stage.busy() }]
        : ended(a.id) ? [] : [{ id: "stop", label: "Stop", destructive: true, disabled: stage.busy() }]),
    ];
  };
  const menu = async () => {
    held.set(true);
    const picked = await showMenu({ title: name(), items: untracked(items), anchor: anchor.node(), testID: "agent-view-menu" }).finally(() => held.set(false));
    // The keyboard is the picture's again, with no click on it first.
    untracked(stage.session)?.takeKeys();
    if (picked === "front") void stage.front();
    else if (picked === "keyboard") stage.setTyping(true);
    else if (picked === "full") void untracked(stage.session)?.fullSize(`Display of ${untracked(agent)?.name ?? ""}`);
    else if (picked === "reconnect") untracked(stage.session)?.connect();
    else if (picked === "done") void stage.close();
    else if (picked === "resume") void stage.resume();
    else if (picked === "stop") void stage.stop();
  };
  const box = phone || !size.action ? CAPSULE.action.size : size.action;
  const more = () => (
    <If when={items().length > 0}>
      <If when={isMacApp()} else={
        <Button ref={anchor.ref} testID="agent-view-more" accessibilityLabel="More" onPress={() => void menu()} hitSlop={CAPSULE.action.slop} style={{ width: box, height: box, marginRight: phone ? CAPSULE.action.end : 0 }}
          class="shrink-0 items-center justify-center rounded-full hover:bg-accent active:bg-accent focus-visible:ring-2 focus-visible:ring-ring">
          <Icon name="more-horizontal" size={size.actionIcon} tone="ink" />
        </Button>}>
        <MoreAction ref={anchor.ref} testID="agent-view-more" label="More" held={held()} onPress={() => void menu()} />
      </If>
    </If>
  );
  const words = () => (
    <Button testID="agent-view-title" accessibilityLabel={`${name()}, ${said()}${several() ? ", switch agent" : ""}`} disabled={!several()} onPress={() => stage.setSwitcher(true)}
      class={`min-w-0 flex-1 flex-row items-center gap-1 disabled:opacity-100 ${phone ? "rounded-full active:bg-accent" : "rounded-lg hover:bg-accent disabled:hover:bg-transparent"}`} style={phone ? { height: CAPSULE.control, paddingLeft: CAPSULE.padding, paddingRight: 6 } : undefined}>
      <View class={size.oneLine ? "min-w-0 shrink flex-row items-baseline gap-1.5" : "min-w-0 shrink"}>
        <Text role="header" class={phone ? "font-semibold text-foreground line-clamp-1" : `min-w-0 ${size.name} text-foreground line-clamp-1`} style={phone ? { fontSize: CAPSULE.name.size, lineHeight: CAPSULE.name.line } : undefined}>{name()}</Text>
        <Text testID="agent-view-says" class={`${phone ? "text-caption" : size.sub} text-muted-foreground line-clamp-1`}>{said()}</Text>
      </View>
      <If when={several()}><Icon name="chevron-down" size={14} tone="faint" /></If>
    </Button>
  );
  const mark = () => backMark(tray().state.kind);
  return (
    <If when={phone} else={
      <View style={{ paddingTop: safeArea().top }} onLayout={({ bounds }) => props.onHeight(bounds.size.height)}>
        <PageHeader titleView={words()} right={more()} width={() => null} canGoBack={() => true} back={props.onClose} close={() => null} enlarge={() => null} restore={() => null} mark={mark} edge="main" />
      </View>}>
      <PageStack.Provider value={{ canGoBack: () => true, back: props.onClose }}>
        <Capsule testID="agent-view-header" collapsed={() => false} twoLines={() => true}>
          <CapsuleBack testID="agent-view-back" />
          {words()}
          {more()}
        </Capsule>
      </PageStack.Provider>
    </If>
  );
}
