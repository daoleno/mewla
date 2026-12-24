import { cleanup, computed, createMotion, effect, platform, reduceMotion, safeArea, Scroll, signal, Text, untracked, View, windowSize, type ScrollRef } from "nsh";
import { openPermissions } from "../permissions/jump";
import type { PermissionItem } from "../../core/permissions/items";
import { OneLine } from "../kit/OneLine";
import { PRESS, PRESSED } from "../kit/press";
import { motion } from "../../core/motion/tokens";
import { animateLayout, curve } from "../kit/moves";
import { held, holdLists, orderOf, type TrayOrder } from "../../core/tray/settle";
import type { JSX, Signal } from "nsh";
import { Button } from "nsh/base";
import { BackHandler, isAvailable as mobile } from "nsh/mobile";
import { forgetConnectionIssue } from "../more/settings/computers";
import { current, currentTransport, resumeConnection, workersHydrated } from "../session";
import { delayed, Rows, Spinner } from "../kit/wait";
import { haptic } from "../shell/haptics";
import { decideApproval, answerPrompt } from "../../core/conversation/turn";
import { isPromptGoneError, PROMPT_GONE_NOTICE } from "../../core/timeline/claudeChoiceModel";
import { filterTray, liveFilter, TODAY_SHOWN, type TrayFilter, type TrayNoticeAction, type TrayRequest, type TrayRow as Row, type TrayTarget } from "../../core/tray/model";
import { Icon, type IconName } from "../kit/Icon";
import { PillButton } from "../kit/kit";
import { sheetsOpen } from "../shell/AppSheet";
import { workList } from "../work/state";
import { catOpen, homeShown, openBrainTerminal, openCalendarItem, openPage, openSession, openTrigger, openWorkDetail, trayOpen } from "../shell/nav";
import { createMenuAnchor, showMenu } from "../kit/Menu";
import { rowKey } from "../../core/tray/pane";
import { chatTextLinks } from "../chat/LinkedText";
import { brainFiles } from "../chat/links";
import { keyboardLift } from "../kit/keyboardLift";
import { NeedsYou } from "./NeedsYou";
import { SelectedWell } from "./SelectedWell";
import { servicesOpen } from "../sessions/ServicesSheet";
import { createSideDismiss, type SideDismiss } from "../home/SideDismiss";
import { MacPane, RowEnd, RowHair, RowText, RowTile } from "./rowParts";
import { denseSidebar } from "../shell/layout";
import { progressMarkLabel } from "../../core/work/judgedProgress";
import { createNews, inFront, newsOfRow, shownNews } from "./news";
import { createRowsSeen, SeenRow, type RowsSeen } from "./rowsSeen";
import { tray } from "./state";

/** Where the tray's rows open their pages: pushed over home (the phone's overlay) or in place of the page above Brain (the left pane). */
export type TrayOpeners = {
  session: (workerId: string) => void;
  work: (workId: string) => void;
  /** Several Works for one thing: the page that lists them. */
  thing: (thing: string) => void;
  item: (itemId: string) => void;
  trigger: (triggerId: string) => void;
  calendar: () => void;
  allSessions: () => void;
  computer: () => void;
};

/** The phone's tray pushes (SPEC §3.2: Back returns to the open tray). */
const PUSH: TrayOpeners = {
  session: (workerId) => openSession(workerId),
  work: (workId) => openWorkDetail(workId),
  thing: (thing) => openPage({ name: "workThing", thing }),
  item: (itemId) => openCalendarItem(itemId),
  trigger: (triggerId) => openTrigger(triggerId),
  calendar: () => openPage({ name: "calendar" }),
  allSessions: () => openPage({ name: "allSessions" }),
  computer: () => openPage({ name: "computer" }),
};

export type TrayProps = {
  onPairAgain: () => void;
  onNewSession: () => void;
  /** "Show in chat" of Brain's own question: its card at the foot of the thread (the tray has closed). */
  onShowCard: (requestKey: string) => void;
  /** "Show in chat" of what Brain asked in a reply: that card, in Brain's thread. */
  onShowAsk: (askId: string) => void;
  /** Brain can't start: switch Brain to the agent the computer suggests. */
  onUseExecutor?: (executorId: string) => void;
  /** Brain can't start: the "Brain host" sheet. */
  onSwitchExecutor?: () => void;
  /** Where its top hangs under a capsule header (SPEC §11); home's header's bottom otherwise. */
  top?: () => number;
};

/**
 * How the phone's tray came: risen from the bottom (the Mac's perch and a window narrower than a phone's layout), or in
 * from the right, where its control is (a tap on it, or a finger moving left on Brain's thread, ui/home/SidePull.tsx).
 * It leaves the way it came: a finger moving right, Back, the scrim.
 */
const trayEntry = signal<"rise" | "side">("rise");

/** Opens the tray from the right, as its control's tap and a swipe to the left on Brain bring it. */
export function openTraySideways(): void {
  if (untracked(trayOpen)) return;
  trayEntry.set("side");
  trayOpen.set(true);
}

/** Home's header row (SPEC §11 Home header): 52 pt under the top safe area. */
export const HOME_HEADER_HEIGHT = 52;

/** The top safe area home's header sits under: a phone's status bar; none in a browser or a desktop window. */
export function homeHeaderInset(): number {
  return mobile ? safeArea().top : 0;
}

/** Android's Back while the tray lives; a browser has its own back (NSH's web runtime has no `BackHandler.on`). */
function onAndroidBack(listener: () => boolean): void {
  if (platform.os === "web") return;
  cleanup(BackHandler.on("press", listener));
}

/** A row in Mewla for Mac's pane (RESULT-DESIGN-PAIRS #6): radius 9, on the material; hover and selected the well. */
const MAC_ROW = "gap-[9px] overflow-hidden rounded-lg px-2 py-1";
/** What waits is listed as it is up to this many; more fold into one row. */
const WAITING_LISTED = 3;
/** The longest a resting finger holds the tray's order, should its lifting never be reported. */
const FINGER_MAX = 30_000;

/** A section label (caption 600, soft) with an optional link at the right ("Calendar ›", "All ›"). */
/** A section's name and how many rows it has; `flush` on a page, whose words already start at the group's edge. */
export function Label(props: { title: string; count?: number; flush?: boolean; link?: string; onLink?: () => void; testID?: string }) {
  const mac = MacPane();
  return (
    // Mewla for Mac (win.css `.lp .label`): 11.5/600, 10 above and 4 below, 8 in.
    <View class={`${mac ? "mb-1 mt-[10px] min-h-[15px] px-2" : `mb-2 mt-6 min-h-[18px] ${props.flush ? "px-1" : "px-4"}`} flex-row items-center justify-between`}>
      <Text role="header" class={`${mac ? "text-mac-small" : "text-caption"} font-semibold text-muted-foreground`}>{props.title}</Text>
      <If when={props.count !== undefined}><Text class={`${mac ? "text-mac-small" : "text-caption"} font-semibold text-muted-foreground`} style={{ fontVariant: ["tabular-nums"] }}>{String(props.count)}</Text></If>
      <If when={props.link}>{(link) => <Button style={PRESS} activeStyle={PRESSED} testID={props.testID} onPress={props.onLink} class={`min-h-[44px] ${mac ? "-my-[14.5px]" : "-my-3"} flex-row items-center justify-center pl-4 active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring`}>
          <Text class={`${mac ? "text-mac-small" : "text-caption"} font-semibold text-muted-foreground`}>{link()}</Text>
          <Icon name="chevron-right" size={14} tone="soft" />
        </Button>}</If>
    </View>
  );
}

function Group(props: { children: JSX.Element; testID?: string }) {
  // On the Mac's pane the rows sit on the material, no card, 40 apart (win.css `.lp .rows`).
  return <View testID={props.testID} class={MacPane() ? "" : "overflow-hidden rounded-(--radius-group) bg-sheet-surface"}>{props.children}</View>;
}

/**
 * A tray row (SPEC §11 Tray row): 68 pt with a line under its title, 50 without (In progress, Stuck: the end says where
 * it stands); a 28 pt tile, the end. A Work its one Worker runs has two targets: the row opens the Work, the Worker's
 * logo (with its ring) opens its Session (owner 11-19 16:10). `plain`: under a fold, no tile, its title where the others' are.
 */
export function TrayRow(props: { row: () => Row; onPress: () => void; onTile: (target: TrayTarget) => void; selected?: boolean; last?: boolean; plain?: boolean }) {
  const row = props.row;
  const mac = MacPane();
  /** A Work that says a sentence (New, Waiting). */
  const whole = () => (row().target.open === "work" || row().target.open === "thing") && !!row().line;
  const size = () => (mac ? `${MAC_ROW} ${row().line || row().where ? "min-h-[40px]" : "min-h-[32px]"} ${props.plain ? "pl-[33px]" : ""}` : `gap-3.5 pr-4 ${props.plain ? "pl-[58px]" : "pl-4"} ${row().line || row().where ? "min-h-[68px] py-3" : "min-h-[50px] py-2"}`);
  return (
    <Button style={PRESS} activeStyle={PRESSED} testID="tray-row" accessibilityLabel={[row().title, row().count ? `${row().count} tasks` : "", row().where?.away ? `${row().where!.name}, offline` : "", row().line, row().end, row().mark ? progressMarkLabel(row().mark!) : ""].filter(Boolean).join(", ")} selected={props.selected} onPress={props.onPress}
      class={`${size()} flex-row items-center hover:bg-accent active:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 ${row().past ? "opacity-55" : ""}`}>
      <If when={props.selected}><SelectedWell /></If>
      {/* Mewla for Mac's Today (w-home, mac.js `todayRow`): the time where the tile goes, then the title; a running one ends with the ring. */}
      <If when={mac && row().tile.kind === "calendar"} else={<>
        {/* The Mac's pane: one target per row (the row opens the Work in the inspector, its Workers' Sessions from there). */}
        <If when={mac || props.plain ? undefined : row().tileTarget} else={<If when={!props.plain}><RowTile tile={() => row().tile} mark={() => row().mark} /></If>}>
          {(target) => <Button style={PRESS} activeStyle={PRESSED} testID="tray-row-session" accessibilityLabel="Open its Session" onPress={() => props.onTile(target())} class="-m-2 rounded-full p-2 active:opacity-60 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">
            <RowTile tile={() => row().tile} mark={() => row().mark} />
          </Button>}
        </If>
        <RowText row={row} whole={whole()} />
        <If when={!whole()}><RowEnd row={row} /></If>
      </>}>
        <Text testID="tray-today-time" class="text-mac-small text-muted-foreground line-clamp-1" style={{ width: /[AP]M/i.test(row().time ?? row().end) ? 58 : 40, fontVariant: ["tabular-nums"] }}>{row().time ?? row().end}</Text>
        <Text class="min-w-0 flex-1 text-mac-row font-semibold line-clamp-1">{row().title}</Text>
        <If when={row().live}><Spinner size={16} label="Running" /></If>
      </If>
      <If when={!(mac || props.selected || props.last)}><RowHair /></If>
    </Button>
  );
}

/** A section folded into one row that opens in place: its mark, its name, how many, a chevron. */
function Fold(props: { name: string; label: string; icon: IconName; warn?: boolean; count: () => number; open: Signal<boolean>; children: JSX.Element }) {
  const mac = MacPane();
  // The computer lists a hundred ended things at most: past 99 the number would only be the limit.
  const count = () => (props.count() > 99 ? "99+" : String(props.count()));
  return (
    <View testID={`tray-${props.name}`}>
      <Button style={PRESS} activeStyle={PRESSED} testID={`tray-${props.name}-toggle`} accessibilityLabel={`${props.label}, ${count()}`} accessibilityState={{ expanded: props.open() }}
        onPress={() => { animateLayout(); props.open.set(!props.open()); }}
        class={`group ${mac ? `${MAC_ROW} min-h-[32px]` : "min-h-[52px] gap-3.5 px-4"} flex-row items-center hover:bg-accent active:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2`}>
        <View class={`${mac ? "size-4" : "size-7"} items-center justify-center`}><Icon name={props.icon} size={mac ? 16 : 22} tone={props.warn ? "warning" : "soft"} /></View>
        <Text class={`flex-1 ${mac ? "text-mac-row text-muted-foreground" : "text-body"}`}>{props.label}</Text>
        <Text class={`${mac ? "text-mac-small font-semibold" : "text-sub"} text-muted-foreground`} style={{ fontVariant: ["tabular-nums"] }}>{count()}</Text>
        <Icon name={props.open() ? "chevron-up" : "chevron-down"} size={mac ? 14 : 18} tone="faint" />
        <If when={!mac}><RowHair /></If>
      </Button>
      <If when={props.open()}>{props.children}</If>
    </View>
  );
}

/** The tray's first group when something is wrong: what, why, and the fix (ink first). */
function Notice(props: { onAction: (id: TrayNoticeAction) => void }) {
  const notice = () => tray().notice!;
  return (
    <View testID="tray-notice" class="mt-2 min-h-[68px] gap-3 rounded-(--radius-group) bg-sheet-surface px-4 py-3.5">
      <View class="flex-row items-start gap-3.5">
        <Icon name={notice().kind === "offline" ? "cloud-offline" : notice().kind === "pair" ? "link" : "alert"} size={24} tone="soft" />
        <View class="min-w-0 flex-1">
          <Text class="text-body font-semibold">{notice().title}</Text>
          <If when={notice().detail}><Text class="mt-0.5 text-sub text-muted-foreground">{notice().detail}</Text></If>
        </View>
      </View>
      <View class="flex-row flex-wrap gap-2 pl-[38px]">
        {notice().actions.map((action, index) => (
          <PillButton testID={`tray-notice-${action.id}`} title={action.label} kind={index === 0 ? "ink" : "ghost"} small onCanvas={false} onPress={() => props.onAction(action.id)} />
        ))}
      </View>
    </View>
  );
}

export type TrayBodyProps = TrayProps & {
  /** Where rows open their pages. */
  open: TrayOpeners;
  /** The overlay closes when a row leaves for Brain's thread; the pane never opens, so never closes. */
  onLeave?: () => void;
  /** The row whose page is in the right pane (`core/tray/pane` keys); the pane only. */
  selected?: () => string | null;
  /** The pane's smaller title (17/600) and its own scroll padding. */
  pane?: boolean;
  /** The person has it open: the pane when it is not hidden, the phone's tray until it closes. */
  opened?: () => boolean;
  /** Nothing lies over it: no page pushed from it, no other overlay of home's. */
  onTop?: () => boolean;
  /** The phone's tray brought sideways: the swipe that closes it and, with project chips, moves between them. */
  swipe?: SideDismiss;
};

/**
 * The tray itself (SPEC §1.2, §3.2): its title ("Work"), the options glyph and +, the notice, Needs you, New, In
 * progress, Today, then one group of folded rows: Stuck, Waiting, Done and All Sessions. The phone's overlay and the
 * wide layout's left pane both show it; Mewla for Mac's has All Sessions on its dock instead.
 */
export function TrayBody(props: TrayBodyProps) {
  // The left pane on Mewla for Mac and on a desktop browser draws at the Mac's sizes (owner 12-17: one left pane); the phone's
  // tray, a foldable's pane and the perch keep theirs.
  const mac = Boolean(props.pane) && denseSidebar();
  // What opens in place, not kept.
  const stuckOpen = signal(false);
  const waitingOpen = signal(false);
  const doneOpen = signal(false);
  const filter = signal<TrayFilter>({});
  const busy = signal("");
  const said = signal("");
  const menuAnchor = createMenuAnchor();
  const links = chatTextLinks(brainFiles((text) => said.set(text)));
  const keyboard = keyboardLift();
  const openRow = (row: Row) => openTarget(row.target);
  const openTarget = (target: TrayTarget) => {
    if (target.open === "session") return props.open.session(target.workerId);
    if (target.open === "work") return props.open.work(target.workId);
    if (target.open === "thing") return props.open.thing(target.thing);
    return props.open.item(target.itemId);
  };
  const openRequest = (request: TrayRequest) => {
    // A permission card's row: Settings › Permissions at its grant, which goes back once the grant counts.
    if (request.kind === "grant" && request.permission) {
      props.onLeave?.();
      return openPermissions({ item: request.permission as PermissionItem });
    }
    if (request.workerId) return props.open.session(request.workerId);
    if (request.where === "trigger" && request.triggerId) return props.open.trigger(request.triggerId);
    if (request.itemId) return props.open.item(request.itemId);
  };
  const approve = async (request: TrayRequest): Promise<boolean> => {
    const tap = request.oneTap;
    const transport = currentTransport();
    if (!tap || !transport) return false;
    busy.set(request.key);
    said.set("");
    try {
      if (tap.kind === "approval") await decideApproval(transport, tap.workerId, tap.approvalId, tap.optionId);
      else await answerPrompt(transport, tap.workerId, tap.promptId, { number: tap.number });
      haptic.impact("light");
      return true;
    } catch (error) {
      said.set(isPromptGoneError(error) ? PROMPT_GONE_NOTICE : `Didn't reach ${current()?.name || "your computer"}`);
      return false;
    } finally {
      busy.set("");
    }
  };
  const noticeAction = (id: TrayNoticeAction) => {
    switch (id) {
      case "try_again": forgetConnectionIssue(); return resumeConnection();
      case "details": return props.open.computer();
      case "pair_again": return props.onPairAgain();
      case "open_terminal": {
        const worker = untracked(tray).notice?.actions.find((action) => action.id === "open_terminal")?.worker;
        return worker ? openBrainTerminal(worker) : undefined;
      }
      case "use_suggested": {
        const executor = untracked(tray).notice?.actions.find((action) => action.id === "use_suggested")?.executor;
        return executor ? props.onUseExecutor?.(executor) : undefined;
      }
      case "switch_executor": return props.onSwitchExecutor?.();
    }
  };
  const menu = async () => {
    const action = await showMenu({ title: "Tray", anchor: menuAnchor.node(), testID: "tray-menu-popover", items: [{ id: "services", label: "Services" }] });
    if (action === "services") servicesOpen.set(true);
  };
  // New stays as it is while the person looks (ui/tray/news.ts); beside Brain's thread its replies may be on screen.
  // What of it was seen is what stood on screen, not what New holds (rowsSeen.tsx).
  let scroll: ScrollRef | null = null;
  const open = () => props.opened?.() ?? true;
  const news = createNews({ open, reading: () => Boolean(props.pane) && homeShown(), seen: () => rowsSeen.take() });
  const m = news.model;
  // The filter as the screen shows it: a picked count or project whose button has gone no longer filters
  // (core/tray/model `liveFilter`), and it is let go, so it does not come back on by itself when its count returns.
  const shown = () => liveFilter(m(), filter());
  effect(() => {
    const next = shown();
    if (next !== untracked(filter)) filter.set(next);
  });
  // What the counts and the project chips leave in view (core/tray/model `filterTray`), held in the order it had while
  // the person touches or scrolls the list and for `list.settle` after (craft S11, core/tray/settle.ts); then it takes
  // its own order once, as one move.
  // A finger resting on the list holds it for as long as it rests: the settle counts from when it lifts or the
  // scroll ends (SPEC §16.2: a list reorders `list.settle` after the last touch; wave-4 designer veto). A scroll that
  // takes the finger cancels its touch while it is still down, so a cancel is no lift; a finger whose lifting is never
  // reported holds it no longer than FINGER_MAX.
  const touchedAt = signal(0);
  const settled = signal(0);
  let downAt = 0;
  let settleTimer: ReturnType<typeof setTimeout> | undefined;
  cleanup(() => clearTimeout(settleTimer));
  const settleLater = (after: number) => {
    clearTimeout(settleTimer);
    settleTimer = setTimeout(() => {
      if (downAt && Date.now() - downAt < FINGER_MAX) return settleLater(motion.list.settle);
      downAt = 0;
      animateLayout();
      settled.set(untracked(settled) + 1);
    }, after);
  };
  const touch = () => {
    rowsSeen.moved();
    touchedAt.set(Date.now());
    settleLater(motion.list.settle);
  };
  const fingerDown = () => {
    downAt = Date.now();
    touch();
  };
  const fingerUp = () => {
    downAt = 0;
    touch();
  };
  const holding = () => (downAt > 0 && Date.now() - downAt < FINGER_MAX) || held(untracked(touchedAt), Date.now(), motion.list.settle);
  let lastOrder: TrayOrder | null = null;
  const f = computed(() => {
    settled();
    const lists = filterTray(m(), shown());
    const out = lastOrder && holding() ? holdLists(lists, lastOrder) : lists;
    lastOrder = orderOf(out);
    return out;
  });
  const newRows = () => shownNews(f().fresh, news.all());
  const rowsSeen: RowsSeen = createRowsSeen({
    looking: () => inFront() && open() && (props.onTop?.() ?? true) && !sheetsOpen(),
    box: () => scroll,
    insets: () => ({ bottom: keyboard.lift() > 0 ? 0 : safeArea().bottom }),
    news: (key) => newsOfRow(workList(), key),
    watch: () => [newRows(), workList()],
  });
  const pick = (next: TrayFilter) => filter.set(next);
  // A swipe on the list moves between the project chips, All first (ui/home/SideDismiss.tsx): the chips are the tabs.
  const tabs = () => [undefined, ...m().projects];
  props.swipe?.bind({
    index: () => Math.max(0, tabs().indexOf(shown().project)),
    count: () => (m().projects.length ? tabs().length : 1),
    go: (by) => pick({ ...untracked(shown), project: tabs()[Math.max(0, tabs().indexOf(untracked(shown).project)) + by] }),
  });
  cleanup(() => props.swipe?.bind(null));
  const swiped = (list: JSX.Element): JSX.Element => {
    const swipe = props.swipe;
    if (!swipe) return <View class="flex-1">{list}</View>;
    return <swipe.Pan testID="tray-pan"><View class="flex-1" style={{ transform: [{ translateX: swipe.pageOffset }] }}>{list}</View></swipe.Pan>;
  };
  const listed = () => m().needs.length + m().fresh.length + m().progress.length + m().stuck.length + m().waiting.length + m().today.length + m().done.length > 0;
  const folded = () => f().waiting.length > WAITING_LISTED;
  const moreNews = () => f().fresh.length - newRows().length;
  // The Mac's pane has the last group only while something is folded into it.
  const foot = () => !mac || f().stuck.length > 0 || folded() || f().done.length > 0;
  const firstRead = delayed(() => !workersHydrated() && !m().notice && !listed());
  const selected = (key: string) => props.selected?.() === key;
  // The last row of its group has no hair under it. Rows are kept by their key:
  // the model is made again every second (elapsed times tick), and a row made anew re-makes its glyphs and logo,
  // which flashes on the web (a new canvas is blank until drawn).
  const rows = (list: () => readonly Row[], options: { more?: boolean; plain?: boolean } = {}) => (
    <Each of={list()} key={rowKey}>
      {(item, index) => <TrayRow row={item} selected={selected(rowKey(item()))} plain={options.plain} last={!options.more && index() === list().length - 1} onPress={() => openRow(item())} onTile={openTarget} />}
    </Each>
  );
  const bar = mac ? "size-7" : props.pane ? "size-10" : "size-11";
  return (
    <MacPane.Provider value={mac}>
      <View class={`flex-row items-center ${mac ? "min-h-[37px] gap-0.5 pb-0 pl-[14px] pr-1.5 pt-1.5" : props.pane ? "min-h-[52px] gap-0.5 px-4 pr-2" : "gap-2 px-4 pb-1 pt-4"}`}>
        {/* One word: the counts are on the section labels below, and the state control above says what needs you. */}
        <Text testID="tray-title" role="header" class={`flex-1 line-clamp-1 ${mac ? "text-mac-row font-semibold text-muted-foreground" : props.pane ? "text-body font-semibold" : "text-title font-bold tracking-title"}`}>Work</Text>
        {/* The mock's order: the options glyph (Services), then + (New Session). */}
        <Button style={PRESS} activeStyle={PRESSED} ref={menuAnchor.ref} testID="tray-menu" accessibilityLabel="Options" onPress={() => void menu()} class={`${bar} items-center justify-center rounded-full hover:bg-accent active:opacity-70 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2`}><Icon name="options" size={mac ? 16 : 24} tone="ink" /></Button>
        <Button style={PRESS} activeStyle={PRESSED} testID="tray-new" accessibilityLabel="New session" onPress={props.onNewSession} class={`${bar} items-center justify-center rounded-full hover:bg-accent active:opacity-70 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2`}><Icon name="add" size={mac ? 16 : 24} tone="ink" /></Button>
      </View>
      <If when={m().projects.length}><ProjectChips filter={shown} onPick={pick} /></If>
      {/* The keyboard for an answer's own words: the list ends where it begins. */}
      {swiped(<View class="flex-1" ref={keyboard.ref} onLayout={keyboard.onLayout}><Scroll ref={(node) => { scroll = node; }} testID="tray-scroll" onLayout={() => rowsSeen.soon()} onScroll={touch} onScrollEnd={fingerUp} onTouchStartCapture={fingerDown} onTouchEndCapture={fingerUp} class="flex-1" contentClass={mac ? "px-2.5" : "px-4"} style={{ marginBottom: keyboard.lift(), paddingBottom: (keyboard.lift() > 0 ? 0 : safeArea().bottom) + 16 }} keyboardShouldPersistTaps="handled">
        <If when={m().notice}><Notice onAction={noticeAction} /></If>
        {/* The first read (SPEC §16.4 Tray): three placeholder rows from `wait.quiet` until the Workers are in. */}
        <If when={firstRead()}>
          <View testID="tray-placeholder" class="mt-4"><Rows count={3} /></View>
        </If>
        <If when={said()}><View style={PRESS} activeStyle={PRESSED} testID="tray-said" onPress={() => said.set("")} class="mt-2 px-4 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring"><Text class="text-sub text-muted-foreground">{said()}</Text></View></If>
        <View class={m().dimmed ? "opacity-45" : ""}>
          <NeedsYou needs={() => f().needs} open={props.open} links={links} label={(count) => <Label title="Needs you" count={count || undefined} />} group={(children) => <Group>{children}</Group>} selected={selected}
            busy={busy} onApprove={approve} onOpen={openRequest} say={(text) => said.set(text)} onUnfiltered={() => pick({})}
            onShowAsk={(id) => { props.onLeave?.(); props.onShowAsk(id); }} onShowCard={(key) => { props.onLeave?.(); props.onShowCard(key); }} />
          <If when={f().fresh.length}><View testID="tray-new" onLayout={() => rowsSeen.soon()}>
              <Label title="New" count={f().fresh.length} />
              <Group>
                <Each of={newRows()} key={rowKey}>
                  {(item, index) => <SeenRow rows={rowsSeen} id={rowKey(item())}><TrayRow row={item} selected={selected(rowKey(item()))} last={!moreNews() && index() === newRows().length - 1} onPress={() => openRow(item())} onTile={openTarget} /></SeenRow>}
                </Each>
                <If when={moreNews() > 0}><Button style={PRESS} activeStyle={PRESSED} testID="tray-new-more" onPress={() => { animateLayout(); news.all.set(true); }}
                  class={`${mac ? `${MAC_ROW} min-h-[32px] pl-[33px]` : "min-h-[50px] pl-[58px] pr-4"} flex-row items-center hover:bg-accent active:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2`}>
                  <Text class={`${mac ? "text-mac-row" : "text-body"} text-muted-foreground`}>{`${moreNews()} more`}</Text>
                </Button></If>
              </Group>
            </View></If>
          <If when={f().progress.length}><View testID="tray-progress">
              <Label title="In progress" count={f().progress.length} />
              <Group>{rows(() => f().progress)}</Group>
            </View></If>
          <If when={f().waiting.length && !folded()}><View testID="tray-waiting">
              <Label title="Waiting" count={f().waiting.length} />
              <Group>{rows(() => f().waiting.map((row) => ({ ...row, tile: { kind: "waiting" as const }, tileTarget: undefined })))}</Group>
            </View></If>
          <If when={f().today.length}><View testID="tray-today">
              <Label title="Today" link="Calendar" testID="tray-calendar" onLink={props.open.calendar} />
              <Group>{rows(() => f().today.slice(0, TODAY_SHOWN))}</Group>
            </View></If>
          <If when={foot()}><View class={mac ? "mt-1" : "mt-6"}><Group>
              <If when={f().stuck.length}><Fold name="stuck" label="Stuck" icon="alert-circle" warn count={() => f().stuck.length} open={stuckOpen}>{rows(() => f().stuck, { more: true })}</Fold></If>
              <If when={folded()}><Fold name="waiting" label="Waiting" icon="waiting" count={() => f().waiting.length} open={waitingOpen}>{rows(() => f().waiting, { more: true, plain: true })}</Fold></If>
              <If when={f().done.length}><Fold name="done" label="Done" icon="check-circle" count={() => f().done.length} open={doneOpen}>{rows(() => f().done, { more: true })}</Fold></If>
              <If when={!mac}><Button style={PRESS} activeStyle={PRESSED} testID="tray-all-sessions" selected={selected("all")} onPress={props.open.allSessions}
                class="min-h-[52px] flex-row items-center gap-3.5 px-4 hover:bg-accent active:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2">
                <If when={selected("all")}><SelectedWell /></If>
                <View class="size-7 items-center justify-center"><Icon name="sessions" size={22} tone="soft" /></View>
                <Text class="flex-1 text-body">All Sessions</Text>
                <Icon name="chevron-right" size={18} tone="faint" />
              </Button></If>
            </Group></View></If>
        </View>
      </Scroll></View>)}
    </MacPane.Provider>
  );
}

/** The projects the open Work is under, as chips that filter (shown only with two or more): never a level. */
function ProjectChips(props: { filter: () => TrayFilter; onPick: (next: TrayFilter) => void }) {
  const m = () => tray();
  const chip = (name: string | undefined, label: string) => {
    const on = () => props.filter().project === name;
    return (
      <Button style={PRESS} activeStyle={PRESSED} testID={name ? "tray-project" : "tray-project-all"} accessibilityLabel={label} selected={on()} hitSlop={{ top: 6, bottom: 6 }}
        onPress={() => props.onPick({ ...props.filter(), project: name })}
        class={`h-8 max-w-[240px] shrink-0 flex-row items-center rounded-full px-3 active:opacity-70 ${on() ? "bg-foreground" : "bg-sheet-surface"} hover:opacity-90 focus-visible:ring-2 focus-visible:ring-ring`}>
        <Text class={`shrink text-sub font-semibold line-clamp-1 ${on() ? "text-background" : ""}`}>{label}</Text>
      </Button>
    );
  };
  // The chip row keeps the picked chip in view, as a swipe on the list moves it along (Telegram's folders).
  let row: ScrollRef | undefined;
  let scrolled = 0;
  let viewport = untracked(windowSize).width;
  const places = new Map<string, { x: number; width: number }>();
  // Only a change of the picked chip moves the row (and the first open): `props.filter()` reads the tray model, which is
  // made again every second, so this effect runs on every tick and must not pull a row the finger left back.
  let kept: string | undefined;
  effect(() => {
    const key = props.filter().project ?? "";
    untracked(() => {
      if (key === kept) return;
      const place = places.get(key);
      if (!row || !place || !viewport) return; // not laid out yet: the next run tries again
      kept = key;
      const margin = 16;
      if (place.x < scrolled + margin) row.scrollTo({ x: Math.max(0, place.x - margin), animated: true });
      else if (place.x + place.width > scrolled + viewport - margin) row.scrollTo({ x: place.x + place.width - viewport + margin, animated: true });
    });
  });
  const placed = (key: string) => ({ bounds }: { bounds: { origin: { x: number }; size: { width: number } } }) => places.set(key, { x: bounds.origin.x, width: bounds.size.width });
  return (
    <Scroll testID="tray-projects" ref={(node) => (row = node)} horizontal scrollbar={false} keyboardShouldPersistTaps="handled" class="max-h-[44px] grow-0" contentClass="flex-row items-center gap-1.5 px-4 pb-1.5"
      onScroll={({ offset, size }) => { scrolled = offset.x; viewport = size.width; }} scrollEventThrottle={32}>
      <View class="shrink-0" onLayout={placed("")}>{chip(undefined, "All")}</View>
      <Each of={m().projects} key={(project) => project}>{(project) => <View class="shrink-0" onLayout={placed(untracked(project))}>{chip(untracked(project), untracked(project))}</View>}</Each>
    </Scroll>
  );
}

/**
 * Home's tray on a phone and a narrow window (SPEC §1.2, §3.2): home's own overlay, not a sheet:
 * it rises from the bottom over a scrim that dims home, header included, and stays open with its
 * scroll while a page pushed from it is on the stack, so Back from a Session lands on it again.
 * Its top hangs just under home's header and it fills to the screen's bottom whatever it lists
 * (tray-light-390.png), so the index always opens at the same place under the control that opened it.
 * On wide the tray is the left pane instead (ui/shell/LeftPane.tsx).
 */
export function Tray(props: TrayProps & { /** Its own open state (the Mac's perch), else home's `trayOpen`. */ opened?: Signal<boolean> }) {
  const opened = props.opened ?? trayOpen;
  // Back closes the tray only while home is the page shown: a pushed page's Back is its stack's.
  onAndroidBack(() => {
    if (!untracked(opened) || !untracked(homeShown)) return false;
    opened.set(false);
    return true;
  });
  const close = () => opened.set(false);
  // Every way it closes (the scrim, Back, a row leaving for Brain, the rail, a link) sets `opened`; the overlay stays
  // while it leaves (SPEC §16.3: leaving fades over `dur.base`, the panel going down along `ease.exit`), so it never cuts.
  const shown = signal(untracked(opened));
  const leaving = signal(false);
  effect(() => {
    const open = opened();
    untracked(() => {
      if (open) {
        leaving.set(false);
        shown.set(true);
      } else if (shown()) {
        if (reduceMotion()) shown.set(false);
        else leaving.set(true);
      }
    });
  });
  const gone = () => {
    if (untracked(opened)) return;
    leaving.set(false);
    shown.set(false);
    trayEntry.set("rise");
  };
  // Read in the JSX: a component runs once.
  return <><If when={shown()}><View testID="tray-overlay" class="absolute inset-0" style={{ pointerEvents: leaving() ? "none" : "auto" }}>
      <TrayScrim leaving={leaving} onPress={close} />
      <TrayPanel {...props} opened={() => opened()} onTop={() => Boolean(props.opened) || (homeShown() && !catOpen())} onClose={close} leaving={leaving} onGone={gone} />
    </View></If></>;
}

/** The scrim that dims home under the tray: it fades in as the panel rises and out as it goes. */
function TrayScrim(props: { leaving: () => boolean; onPress: () => void }) {
  const fade = createMotion({ enter: { keyframes: { opacity: [0, 1] }, duration: motion.dur.base, easing: curve("enter") } });
  let went = false;
  effect(() => {
    const going = props.leaving();
    if (going) went = true;
    if (going || went) void fade.play({ keyframes: { opacity: going ? [1, 0] : [0, 1] }, duration: motion.dur.base, easing: curve(going ? "exit" : "enter") });
    if (!going) went = false;
  });
  return <View testID="tray-scrim" class="absolute inset-0 bg-scrim" style={fade.style} onPress={props.onPress} accessibilityLabel="Close the tray" role="button" />;
}

/** The panel: made each time the tray opens, so it rises once per opening and not when a pushed page pops back to it. */
function TrayPanel(props: TrayProps & Pick<TrayBodyProps, "opened" | "onTop"> & { onClose: () => void; leaving: () => boolean; onGone: () => void }) {
  const top = () => props.top?.() ?? homeHeaderInset() + HOME_HEADER_HEIGHT;
  const travel = untracked(() => windowSize().height - top());
  // It rises from the bottom (`dur.move`, `ease.enter`: it travels most of the screen) and goes down the same way;
  // brought from its control's side it comes in from the right, on the swipe's spring, and goes back there: a finger
  // moving right takes it along.
  const side = untracked(trayEntry) === "side";
  const across = () => windowSize().width;
  const dismiss = createSideDismiss({ from: "right", onClose: props.onClose });
  const rise = createMotion({ enter: side ? { keyframes: { translateX: [untracked(across), 0] }, spring: motion.spring } : { keyframes: { translateY: [travel, 0] }, duration: motion.dur.move, easing: curve("enter") } });
  // Opened again while it goes: it comes back from where it is (a touch interrupts, never restarts, SPEC §16.3).
  let went = false;
  effect(() => {
    const going = props.leaving();
    untracked(() => {
      const channel = side ? "translateX" : "translateY";
      const end = side ? across() : windowSize().height - top();
      if (going) {
        went = true;
        void rise.play({ keyframes: { [channel]: [0, end] }, duration: motion.dur.base, easing: curve("exit") }).then(({ finished }) => finished && props.onGone());
      } else if (went) {
        went = false;
        void rise.play({ keyframes: { [channel]: [end, 0] }, spring: motion.spring });
      }
    });
  });
  // It left: at rest for the next opening (a finger's offset is gone with it).
  effect(() => {
    if (props.leaving()) return;
    untracked(dismiss.rest);
  });
  return (
    <View testID="tray" class="absolute bottom-0 left-0 right-0 rounded-t-(--radius-sheet) bg-sheet" style={{ top: top(), transform: [...rise.transform, { translateX: dismiss.offset }] }}>
      <TrayBody {...props} open={PUSH} onLeave={props.onClose} swipe={side ? dismiss : undefined} />
    </View>
  );
}
