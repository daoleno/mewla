import type { HoldHost } from "../chat/hold/Holdable";
import { holding } from "../chat/hold/layer";
import { ComposerQuote, replyingTo, replyTo } from "../chat/hold/quote";
import { emojiOn, react } from "../chat/hold/reactions";
import { cleanup, computed, effect, fontScale, keyboardFrame, keymap, openUrl, platform, safeArea, untracked, signal, Text, View, type JSX, type Signal } from "nsh";
import { AboutWorkChip, brainAboutWork } from "../work/AboutWork";
import { motion } from "../../core/motion/tokens";
import { Toast } from "../kit/Toast";
import { CAPSULE, CAPSULE_TEXT_MAX, capsuleInset, capsuleLargeText, capsuleRailInset } from "../../core/shell/capsule";
import { brainThreadReadingScope } from "../../core/timeline/readingPlace";
import { Capsule, CapsulePage, createCapsule, type CapsuleReading } from "../shell/Capsule";
import { Button } from "nsh/base";
import { NavPage, PageStack } from "../shell/NavPage";
import { paneHeaderEdges, paneRowInsets } from "../shell/PaneToggles";
import { pageColumnWidth } from "../../core/web/places";
import { afterLights, STRIP, stripCorner } from "../../core/mac/strip";
import { Composer as ChatComposer, createComposerText } from "../chat/Composer";
import type { PictureLoader } from "../chat/ChatImage";
import { ChangeComicChip, ComicShareSheet } from "../chat/comic/ComicSheets";
import { askChange, changingComic, comicNotice, comicsOn, startComic } from "../chat/comic/state";
import type { ComicSource } from "../../core/comics/api";
import { focusComposer, typingWanted } from "../shell/desktop/keys";
import { feedOn } from "../feed/state";
import { createMessageEdit, EditChip, editOnTap } from "../chat/messageEdit";
import { bringRequestBack, durableAnswered, RequestStack, requestsInView, threadNewest, threadRequests, threadSealed } from "../chat/RequestCard";
import { ChatTimeline } from "../chat/Timeline";
import { cardActionMessage, type CardAnswer } from "../../core/genui/card";
import { derived, preparedRows } from "../kit/derived";
import { ThreadWait } from "../chat/ThreadWait";
import { brainFiles, brainHostIdentity } from "../chat/links";
import { chatTextLinks } from "../chat/LinkedText";
import { chatImage } from "../chat/assets";
import { stopTurn } from "../../core/conversation/turn";
import { brainAgentInstalls, brainHostOpenButNotReady, brainSurface, isBrainThreadCacheKey, newBrainChat } from "../../core/brain";
import { offeredSuggestion } from "../../core/conversation/suggestion";
import { createChatTimeline } from "../../core/conversation/timeline";
import type { BrainWorkResultEvent } from "../../core/timeline/brainWorkEvent";
import type { BrainCurrentWork } from "../../core/timeline/types";
import { workForCards } from "../../core/timeline/model";
import { markWorkRead, workDetail } from "../../core/work/brainWork";
import { sheetsOpen } from "../shell/AppSheet";
import { besideShown, goHome, homeShown, openBrainTerminal, openPage, openSession, openWorkDetail, catOpen, trayOpen } from "../shell/nav";
import { pageVisible } from "../web/pageVisible";
import { lastEditablePrompt } from "../../core/web/composer";
import { workspaceRoute } from "../more/files/routes";
import { brain, brainChat, brainDraft, brainThread, connection, current, currentTransport, openBrainThread, routedBrainThread, servers, shownConnection, workers } from "../session";
import { ResultActions, type WorkCardHandlers } from "../chat/TimelineRows";
import type { BrainOpenWork, ResultAction } from "../../core/work/types";
import type { WorkCardModel } from "../../core/timeline/workCardModel";
import { sessionRowModel } from "../../core/sessions/listRow";
import { workWorkerLines, type WorkWorkerLine } from "../../core/work/workers";
import { openWorkerLine } from "../work/links";
import { presentWorker } from "../../core/sessions/workerPresentation";
import { Sheet } from "../kit/Sheet";
import { GlanceChipRow } from "../mac/GlanceChip";
import { dropGlance, glance } from "../mac/glance";
import { PillButton } from "../kit/kit";
import { UpdateButton } from "../update/UpdateButton";
import { clock } from "../calendar/clock";
import { Icon } from "../kit/Icon";
import { linkHooks } from "../kit/wait";
import { openCatPage, openCatSideways } from "../update/hint";
import { CatPanel } from "./CatPanel";
import { BoxCat } from "./BoxCat";
import { ComputerMark, HomeCat } from "./Cat";
import { askHost, askNotice, askPlace } from "./asks";
import { ComputerName, HoldToSwitch } from "../computer/Switcher";
import { canSwitch } from "../computer/quickSwitch";
import { createSidePull } from "./SidePull";
import { MoreAction } from "../shell/HeaderAction";
import { isMacApp } from "../mac/app";
import { MacNoAgent } from "../mac/NoAgent";
import { MacReady } from "../mac/Ready";
import { MacWaking } from "../mac/Starting";
import { macLightsRow } from "../mac/local";
import { windowZoom } from "../mac/zoom";
import { StateControl } from "../tray/StateControl";
import { ChatUpdateRow, chatUpdate } from "../update/ChatUpdateRow";
import { ProviderOutageRow, providerOutage } from "./ProviderOutageRow";
import { HOME_HEADER_HEIGHT, homeHeaderInset, openTraySideways, Tray } from "../tray/Tray";
import { BrainCantStart, BrainCantStartNotice, BrainChatFailed, BrainChatUnavailable, BrainHostSheet, BrainMenu, brainChatState, brainChatUnavailable, brainComposerBlock, createBrainComposer, currentBrain, MentionPanel } from "../brain";
import { newSessionOpen } from "../screens/NewSession";
import { tray } from "../tray/state";
import { sawNews } from "../tray/news";
import { workList } from "../work/state";
import { inspectorFloats, leftShown, MAC_RAIL_WIDTH, macRail, onPhoneLayout, previewWidths, rail, stackWidth, wide } from "../shell/layout";
import { createMenuAnchor } from "../kit/Menu";
import type { UpdateLineItem } from "../../core/timeline/updateLines";
import { brainComposing, brainNeedsPerson, lines as updateLines } from "../whatsnew/state";
import { density, headerSize } from "../kit/density";
import { FileDrop } from "../chat/FileDrop";
import { attachIncoming, type IncomingFiles } from "../more/files/incoming";
import { bindFindKeys, closeFind, FindBar, FindCover, findCovers, FindFloat, FindHeader, findOpen, openFind, openFindAt } from "../history/Find";

const startingChat = signal(false);
const notice = signal("");
/** Brain's thread's open requests (SPEC §1.1): Brain's own and those of the Sessions working for its Work. */
const requests = threadRequests({ brain: true });
/** Those the foot shows: the ones put aside ("Later") stay in the tray only. */
const requestsHere = requestsInView(requests);
/** The request the person (or a tray row) opened in the stack; none opens the oldest. */
const pickedRequest = signal("");
// What a path or URL in a request card opens: Brain's files, as in its thread.
const requestLinks = chatTextLinks(brainFiles((text) => notice.set(text)));
/** Bumped to bring the open request into view. */
const revealRequests = signal(0);

/** A tray row of a request in Brain's thread (the tray has closed): the thread scrolls to that card, open. */
export function showRequestCard(key: string): void {
  bringRequestBack(key);
  pickedRequest.set(key);
  if (!homeShown()) goHome();
  revealRequests.set(revealRequests() + 1);
}
/** "Show in chat" in a question's Needs you row: the ask's card, in the row of the live thread that asks it. */
const goToAsk = signal({ row: "", ask: "", tick: 0 });

/** What Brain asked in a reply, where it asked it: that card, in the thread, or in Find's view when it is older than the thread holds. */
export function showAsk(id: string): void {
  const place = askPlace(id);
  if (!place) return;
  if (!homeShown()) goHome();
  const row = untracked(routedBrainThread) ? undefined : untracked(items).find((item) => item.type === "message" && (item.messageId ?? item.id) === place.messageId);
  if (!row) return openFindAt(place.threadId, place.messageId, id);
  closeFind();
  goToAsk.set({ row: row.id, ask: id, tick: untracked(goToAsk).tick + 1 });
}
const activity = computed(() => brainThread().conversation?.activity);
/** The person's sends from Brain's composer: each brings the sent message to the top of the thread (as a Session's do). */
const brainSends = signal(0);
/** The comic just asked for, until its row is in the thread and the thread goes there: gone to before, it would stop above it. */
const comicComing = signal("");
/** The activity a Stop was sent for: the button says "Stopping…" until that turn ends. */
const stoppingFor = signal("");
const timeline = createChatTimeline("brain");
function readWork(workId: string): void {
  const transport = connection() === "connected" ? currentTransport() : null;
  if (transport) markWorkRead(transport, workId);
}
// A Work card's header (or its Session's line) opens the Session that ran it; without one listed, its Work detail.
const openWorkEvent = (event: BrainWorkResultEvent, canOpenSession: boolean) => {
  if (event.unread) readWork(event.work_id);
  if (canOpenSession && event.session_id) openSession(event.session_id);
  else openWorkDetail(event.work_id);
};
/** The result sheet a Work's quiet line opens (SPEC §1.2): who, when, the summary, Next step, Open session. */
const resultSheet = signal<WorkCardModel | null>(null);
/** The Workers of the Work the sheet shows: one that ended and left the list opens its conversation from here. */
const resultLines = signal<readonly WorkWorkerLine[]>([]);
/** A result's next step: where it names; using it reads the result, so the card becomes its line. */
function runResultAction(model: WorkCardModel, action: ResultAction): void {
  if (model.unread) readWork(model.workId);
  resultSheet.set(null);
  switch (action.kind) {
    case "pull_request":
      return void openUrl(action.url).catch(() => notice.set("Couldn't open the pull request."));
    case "git_review":
      return openPage({ name: "git", targetId: action.session_id, cwd: action.cwd });
    case "file":
      return openPage({ name: "git-file", targetId: action.session_id, cwd: action.cwd, path: action.path });
    case "brain_file":
      return openPage({ name: "files-workspace", file: action.path, hostSession: brainHostIdentity() ?? undefined });
    case "brain_folder":
      return openPage({ name: "files-workspace", trail: [action.path], hostSession: brainHostIdentity() ?? undefined });
  }
}
/** When each Work's read went to the computer: once, again only if it still says unread a while later (lost on the way). */
const readSent = new Map<string, number>();
const READ_RESEND_MS = 10_000;
function readSeenWork(workId: string): void {
  const at = readSent.get(workId);
  if (at !== undefined && Date.now() - at < READ_RESEND_MS) return;
  readSent.set(workId, Date.now());
  readWork(workId);
}
const workHandlers: WorkCardHandlers = {
  // Brain's thread in front of the person, nothing over it: a new result's card on screen there is read (owner 12-06).
  onSeen: readSeenWork,
  told: () => workList().told ?? {},
  onTold: sawNews,
  seeing: () => homeShown() && !trayOpen() && !catOpen() && !sheetsOpen() && pageVisible(),
  agentOf: (sessionId) => {
    const worker = sessionId ? workers().find((w) => w.id === sessionId) : undefined;
    if (!worker) return null;
    const row = sessionRowModel(worker);
    return { kind: row.kind, flavor: row.flavor, name: presentWorker(worker).typeLabel };
  },
  onTitle: (workId) => openWorkDetail(workId),
  workers: (rows) => workWorkerLines(rows, new Map(workers().map((w) => [w.id, w] as const))),
  onSession: (sessionId) => openSession(sessionId),
  onLine: (model, lines) => { resultLines.set(lines); resultSheet.set(model); },
  onAction: runResultAction,
};
// A past thread is read-only: its Work cards and messages offer no actions. Derived, not computed: an update whose
// projection a slow phone cut off (NSH's 2 s budget) must not stop the thread for the rest of the app's life.
// The rows keep the chat they were made from: the thread shown changes before its chat does (and the rows lag
// while a long thread is prepared), and a thread's list takes only its own thread's rows.
const prepared = preparedRows(() => brainThread().conversation?.events ?? [], () => {
  const state = brainThread();
  return {
    cacheKey: state.cacheKey,
    rows: timeline(state, {
      onPendingAction: routedBrainThread() ? undefined : (id, action) => untracked(brainChat)?.actOnFailed(id, action),
      onWorkEvent: routedBrainThread() ? undefined : openWorkEvent,
      openSessionIds: new Set(workers().map((w) => w.id)),
      currentWork: workForCards(brain()?.current_work as readonly BrainCurrentWork[] | undefined, brain()?.open_work as readonly BrainOpenWork[] | undefined),
      // Mewla for Mac: a turn's tool rows are one row at the end of its reply (owner 12-16); the phone keeps them in place.
      turnEnd: isMacApp(),
    }),
  };
}, { cacheKey: "", rows: [] });
const items = () => prepared().rows;
/** The current thread's rows, for what is said about a card in the Feed (ui/feed/FeedPage.tsx). */
export const brainRows = items;
type ThreadRows = ReturnType<typeof items>;
const NO_ROWS: ThreadRows = [];
/** The rows of one thread: none while the rows shown are another thread's (a list opens on its first rows). */
const threadRows = (threadId: string): ThreadRows => {
  const made = prepared();
  return isBrainThreadCacheKey(made.cacheKey, threadId) ? made.rows : NO_ROWS;
};
const durableHere = durableAnswered(items);
const newestHere = threadNewest(items);
// What's New waits while a card here needs the person.
effect(() => brainNeedsPerson.set(requestsHere().length > 0));
/** The lines updates left (What's New), in Brain's current chat only; one object per line while it is the same. */
const lineItems = new Map<string, UpdateLineItem>();
const updateLineRows = derived((): readonly UpdateLineItem[] => {
  if (routedBrainThread()) return [];
  return updateLines().map((line) => {
    const id = `update:${line.version}`;
    const kept = lineItems.get(id);
    if (kept && kept.highlights === line.highlights && kept.notes === line.notes) return kept;
    const item: UpdateLineItem = { type: "update-line", id, timestamp: new Date(line.at).toISOString(), version: line.version, highlights: line.highlights, notes: line.notes };
    lineItems.set(id, item);
    return item;
  });
});
const sealedHere = threadSealed({ brain: true }, durableHere, newestHere);

function hostId(): string {
  return brain()?.host_worker?.id ?? "";
}

async function stop(): Promise<void> {
  const transport = currentTransport();
  const running = activity();
  if (!transport || !hostId() || !running || running.status !== "running") return;
  stoppingFor.set(running.id);
  try {
    await stopTurn(transport, hostId());
  } catch {
    stoppingFor.set("");
    notice.set("Could not stop Brain. Try again.");
  }
}

function surface() {
  return brainSurface({ hasServer: Boolean(current()), connected: connection() === "connected", snapshot: brain() });
}

/** New chat (Brain's menu, the desktop palette). Rejects when the computer did not start one: the menu says so. */
export async function startNewChat(): Promise<void> {
  const transport = currentTransport();
  if (!transport) throw new Error("offline");
  if (startingChat()) return;
  startingChat.set(true);
  try {
    await newBrainChat(transport);
    // A past thread was showing: the new chat is what the person asked for.
    openBrainThread(null);
  } finally {
    startingChat.set(false);
  }
}

/** What the thread area holds while it has no rows (SPEC §1.3): loading, couldn't load, or nothing yet. */
const chatState = computed(() => brainChatState({
  itemCount: items().length,
  loading: brainThread().loading,
  error: brainThread().error,
  conversation: brainThread().conversation as { available?: boolean; reason?: string } | null | undefined,
}));

/**
 * Brain's word in its empty thread. On a phone it is centred; on wide the pane is tall and the words would float
 * far above the composer they invite to (the owner's wide list, 11-13), so they sit on the bottom, just above it.
 */
function Notice(props: { title: string; detail?: string }) {
  return (
    <View class={`flex-1 items-center gap-2 p-8 ${wide() ? "justify-end pb-6" : "justify-center"}`}>
      <Text testID="brain-notice" class="text-center text-title font-semibold tracking-title">{props.title}</Text>
      <If when={props.detail}>{(detail) => <Text class="text-center text-sub text-muted-foreground">{detail()}</Text>}</If>
    </View>
  );
}

/** A past thread a notification opened: read-only, with the way back to Brain's current chat (SPEC §1.6). */
function PastThread() {
  return (
    <View testID="brain-past-thread" class="mx-4 mb-2 flex-row items-center gap-3 rounded-(--radius-group) bg-card px-4 py-3">
      <Text class="flex-1 text-sub text-muted-foreground">Earlier thread · read-only</Text>
      <Button testID="brain-current-thread" onPress={() => openBrainThread(null)} class="min-h-[44px] justify-center active:opacity-70">
        <Text class="text-sub font-semibold">Current chat</Text>
      </Button>
    </View>
  );
}

/** A Work's result, from its quiet line: who, when, what came back, the next step and its Session. */
function ResultSheet() {
  const model = () => resultSheet();
  const agent = () => workHandlers.agentOf(model()?.sessionId);
  const when = () => (model()?.at ? clock().format.dateTime(model()!.at!, clock().zones.device) : "");
  const close = () => resultSheet.set(null);
  return (
    <Sheet testID="work-result-sheet" open={() => Boolean(resultSheet())} onClose={close} title={() => model()?.title ?? ""}>
      <If when={model()}><View class="gap-3 px-4">
          <Text class="text-sub text-muted-foreground">{[agent()?.name, model()!.state, when()].filter(Boolean).join(" · ")}</Text>
          <If when={model()!.summary}><View selectable><Text class="text-body">{model()!.summary}</Text></View></If>
          <If when={model()!.actions.length}><ResultActions actions={model()!.actions} onPress={(action) => runResultAction(untracked(resultSheet)!, action)} /></If>
          <If when={model()!.sessionId && workers().some((w) => w.id === model()!.sessionId)}><PillButton testID="work-sheet-open-session" title="Open session" onPress={() => {
              const id = untracked(resultSheet)!.sessionId!;
              close();
              openSession(id);
            }} /></If>
          {/* Its Workers that ended and left the list: their conversations, read only. */}
          <Each of={resultLines().filter((line) => line.openable && !line.listed)} key={(line) => line.sessionId}>{(line) => (
            <PillButton testID="work-sheet-open-conversation" title={resultLines().length > 1 ? `Open ${line().name || "Worker"}'s conversation` : "Open conversation"} onPress={() => {
              close();
              openWorkerLine(untracked(line), openSession);
            }} />
          )}</Each>
          {/* Its Worker ended and the card names no Workers (a closed Work leaves the computer's current list): the
              Work's page from the computer says who worked on it, and the Worker's conversation opens from that. */}
          <If when={!resultLines().some((line) => line.openable) && !(model()!.sessionId && workers().some((w) => w.id === model()!.sessionId))}><PillButton testID="work-sheet-open-conversation" title={model()!.sessionId ? "Open conversation" : "Open Work"} onPress={() => void openEndedFromWork(untracked(resultSheet)!, close)} /></If>
        </View></If>
    </Sheet>
  );
}

/** A Work's Worker that ended, from a closed Work's sheet: its conversation, else the Work's page. */
async function openEndedFromWork(model: WorkCardModel, close: () => void): Promise<void> {
  const transport = connection() === "connected" ? currentTransport() : null;
  const found = transport && model.sessionId
    ? await workDetail(transport, model.workId).then((work) => workWorkerLines(work.worker_sessions, new Map(workers().map((w) => [w.id, w] as const))).find((line) => line.sessionId === model.sessionId && line.openable), () => undefined)
    : undefined;
  close();
  if (found) openWorkerLine(found, openSession);
  else openWorkDetail(model.workId);
}

/** Brain's menu is open (the header's ⋯). */
const menuOpen = signal(false);

/** Home with the Brain host sheet open (the computer page's "Claude is not installed" › Switch). */
export function openBrainHost(): void {
  goHome();
  hostSheetOpen.set(true);
}

/** Brain's ⋯: where its menu's popover sits on wide. */
const menuAnchor = createMenuAnchor();

/**
 * Brain's home in the Mac's perch (mac/Perch.tsx): the perch's own header in place of the home header, and its own
 * tray under it (`tray`, the header's state control opens it), whatever the window's width: the window's tray is its
 * left pane from 1024, which the perch does not have. `onNewSession`: New Session's sheet is the window's.
 */
export type PerchHome = { header: () => JSX.Element; tray: Signal<boolean>; trayTop: number; onNewSession: () => void };

/**
 * Home's header (SPEC §11): the cat (the computer page), "Brain" with the computer's name under
 * it when there are several, the state control (the tray), and ⋯ (Brain's menu). 52 pt, canvas,
 * no line; the tray dims it with the page. On wide (§14.1) only "Brain" and ⋯: the left pane holds
 * the cat, the computer's name and the tray. Each part comes and goes on its own, so crossing
 * the wide gate (a resize, a turn, a fold) makes nothing else again.
 */
function HomeHeader() {
  // Mewla for Mac's window: the right pane's 46 bar, "Brain" 13.5 and a 28 ⋯ (RESULT-DESIGN-PAIRS #4).
  const mac = density() !== "phone";
  const head = headerSize();
  // The Mac's window in one column (under 1024, and the first-run window): its own header row, after the lights.
  if (mac && isMacApp()) return <If when={wide()} else={<MacColumnHeader />}><HomeHeaderRow mac={mac} head={head} /></If>;
  return <HomeHeaderRow mac={mac} head={head} />;
}

/**
 * Mewla for Mac's header in one column (m-ready, m-perm, m-noagent, w-small; win.css `.rh`): 46 high, after the
 * traffic lights (84), the 32 pet and "Brain" over this Mac's name, then the state in words (13/600, its 7 pt dot, no
 * pill) and ⋯ at the far right. The cat opens the computer page, the words the tray, ⋯ Brain's menu (owner 12-17: not
 * the title).
 */
function MacColumnHeader() {
  const head = headerSize();
  return (
    <View testID="home-header" class="bg-background" style={{ paddingLeft: macLightsRow() > 0 ? afterLights(windowZoom()) : 16, paddingRight: stripCorner(), paddingTop: homeHeaderInset() }}
      onContextMenu={() => menuOpen.set(true)}>
      <View class="flex-row items-center gap-2" style={{ height: STRIP.height }}>
        {/* While Brain wakes (m-waking) the row says only "Brain": the cat and the words are the page's. */}
        <If when={surface() !== "waking"} else={<Text role="header" class="text-mac-row font-semibold">Brain</Text>}><>
        {/* The cat opens the computer page; "Brain" and the computer's name are a plain title; Brain's menu is ⋯ at the far
            right, and the row's right-click. */}
        <If when={!feedOn()}><HoldToSwitch testID="home-cat" label={`Computer, ${current()?.name ?? ""}`} onPress={() => openPage({ name: "computer" })}
          class="shrink-0 active:opacity-70">
          <HomeCat size={32} box={32} dot={false} />
        </HoldToSwitch></If>
        <View class="min-w-0 shrink justify-center">
          <Text role="header" class="text-mac-row font-semibold line-clamp-1">Brain</Text>
          <If when={current()?.name}><ComputerName testID="home-computer" name={current()!.name} onOpen={feedOn() ? () => openPage({ name: "computer" }) : undefined} mark={<ComputerMark />} class="text-mac-sub text-muted-foreground" /></If>
        </View>
        <View class="flex-1" />
        <UpdateButton />
        <View class="shrink-0"><StateControl onPairAgain={() => openPage({ name: "computer" }, { name: "pair" })} capsule={{ short: () => false }} /></View>
        <MoreAction ref={menuAnchor.ref} testID="brain-menu" label="Brain's menu" held={menuOpen()} onPress={() => menuOpen.set(true)} />
        </></If>
      </View>
    </View>
  );
}

function HomeHeaderRow(props: { mac: boolean; head: ReturnType<typeof headerSize> }) {
  const mac = props.mac;
  const macApp = isMacApp();
  const head = props.head;
  // The pane toggles over the window's top bar (a desktop window, ui/shell/PaneToggles.tsx): the row gives way where it
  // reaches them (the Mac's header runs the stack's whole width; the browser's sits in the thread's column).
  const stack = PageStack();
  const column = mac ? null : pageColumnWidth("reading", false);
  const pad = () => {
    // Mewla for Mac's strip (client/DESIGN.md "The strip"): "Brain" stands over the thread's content edge, never under
    // the lights or a toggle; the row ends a corner from the pane's edge, or the right toggle's room before it.
    if (macApp) return stack.edge === "main" ? macBrainRow() : { paddingLeft: 16, paddingRight: stripCorner() };
    if (stack.edge !== "main") return {};
    const base = mac ? { left: 18, right: 12 } : wide() ? { left: 16, right: 16 } : { left: 8, right: 8 };
    const room = paneRowInsets("main", column, { ...base, inside: true });
    return room.left || room.right ? { paddingLeft: base.left + room.left, paddingRight: base.right + room.right } : {};
  };
  return (
    <View testID="home-header" class={`bg-background ${macApp ? "border-b-[0.5px] border-border" : mac ? "pl-[18px] pr-3" : wide() ? "px-4" : "px-2"}`} style={{ paddingTop: homeHeaderInset(), ...(macApp ? { height: STRIP.height + homeHeaderInset() } : {}), ...pad() }}
      onContextMenu={macApp ? () => menuOpen.set(true) : undefined}>
      {/* The tray hangs from this row's bottom (HOME_HEADER_HEIGHT). The Mac strip keeps its 52 whatever the hairline
          takes: a whole point on a 1x screen, half on a Retina one (NSH 0.11 lays borders out in whole pixels). */}
      <View class="flex-row items-center gap-1" style={{ height: macApp ? STRIP.height - 0.5 : mac ? 46 : HOME_HEADER_HEIGHT }}>
        <If when={wide()} else={<HoldToSwitch testID="home-cat" label={`Computer, ${current()?.name ?? ""}`}
            onPress={openCatPage} class="min-h-[48px] min-w-0 shrink flex-row items-center pr-2 active:opacity-70">
            <If when={feedOn()} else={<HomeCat />}><View class="w-2" /></If>
            <View class="min-w-0 shrink justify-center">
              <View class="flex-row items-center gap-1.5"><Text role="header" class="text-title font-bold tracking-title">Brain</Text><If when={feedOn()}><ComputerMark /></If></View>
              <If when={current()?.name}><View class="min-w-0 flex-row items-center gap-0.5">
                  <Text testID="home-computer" class="shrink text-caption text-muted-foreground line-clamp-1">{current()!.name}</Text>
                  <Icon name="chevron-down" size={14} tone="faint" />
                </View></If>
            </View>
          </HoldToSwitch>}><If when={macApp} else={<View class="min-w-0 shrink-0 justify-center pr-1">
            <Text role="header" class={mac ? head.title : "text-title font-bold tracking-title"}>Brain</Text>
          </View>}>
            {/* Mewla for Mac (owner 12-17): "Brain" is a plain title; Brain's menu is ⋯ at the far right, and the row's right-click. */}
            <View class="min-w-0 shrink-0 justify-center"><Text role="header" class={head.title}>Brain</Text></View>
          </If></If>
        {/* The left pane hidden, its name's menu stands here (client/DESIGN.md "Moving between computers"). */}
        <If when={wide() && !leftShown() && (canSwitch() || feedOn())}><View class="min-w-0 shrink justify-center pl-1"><ComputerName testID="home-computer" name={current()?.name ?? ""} onOpen={feedOn() ? openCatPage : undefined} mark={<ComputerMark />} class={mac ? "text-mac-sub text-muted-foreground" : "text-sub text-muted-foreground"} /></View></If>
        <If when={!wide()}><View class="min-w-0 shrink"><StateControl onPairAgain={() => openPage({ name: "computer" }, { name: "pair" })} /></View></If>
        <View class="flex-1" />
        {/* The left pane hidden: the Update button it holds waits here (a test copy's mark stays after the left toggle, DevMark). */}
        <If when={wide() && !leftShown()}><UpdateButton /></If>
        <If when={macApp} else={<Button ref={menuAnchor.ref} testID="brain-menu" accessibilityLabel="Brain's menu" onPress={() => menuOpen.set(true)}
          class={`${mac ? "size-7" : "size-11"} items-center justify-center rounded-full hover:bg-accent active:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2`}>
          <Icon name="more-horizontal" size={mac ? 16 : 22} tone="ink" />
        </Button>}><MoreAction ref={menuAnchor.ref} testID="brain-menu" label="Brain's menu" held={menuOpen()} onPress={() => menuOpen.set(true)} /></If>
      </View>
    </View>
  );
}

/** The Mac's thread column (`ThreadColumn`): its width and where its content starts inside it (its 8 and the chat's 16). */
const THREAD_COLUMN = { width: 700, inset: 24 } as const;

/**
 * Brain's row on Mewla for Mac's strip: "Brain" at the thread's content edge, as the inspector's title is at its
 * content's; past the lights, the left toggle and the test copy's mark when they reach into it; the right toggle's
 * room at its end while the inspector is hidden.
 */
function macBrainRow(): { paddingLeft: number; paddingRight: number } {
  const width = besideShown() && !inspectorFloats() ? previewWidths().thread : stackWidth();
  const lead = (width - Math.min(THREAD_COLUMN.width, width)) / 2 + THREAD_COLUMN.inset;
  const room = paneHeaderEdges("main");
  const rail = macRail() ? MAC_RAIL_WIDTH : 0;
  return { paddingLeft: Math.max(lead, room.left - rail), paddingRight: Math.max(stripCorner(), room.right) };
}

/**
 * Brain's capsule header on a phone (SPEC §11): the cat (the computer page), "Brain" with the computer's name
 * under it when there are two or more, the state control (the running things), and ⋯ (Brain's menu).
 * Collapsed it keeps the cat and the state control, short ("● 3" while something needs you or runs, its words
 * otherwise); both still act at once, so it has no tap that only expands, and ⋯ returns at the newest end.
 */
function BrainCapsule(props: { capsule: ReturnType<typeof createCapsule> }) {
  // With the side rail up the state control and ⋯ are the rail's, and the rail's Brain says where you are: the
  // capsule keeps the cat (the computer page) alone, a 44 circle.
  const collapsed = () => Boolean(rail()) || props.capsule.collapsed();
  // Large text: no computer name line and the state as its dot and number (core/shell/capsule `capsuleLargeText`).
  const large = () => capsuleLargeText(fontScale());
  const computerName = () => (servers().length > 1 && !large() ? current()?.name ?? "" : "");
  return (
    <Capsule testID="home-header" collapsed={collapsed} alone={() => Boolean(rail())} twoLines={() => Boolean(computerName())}>
      {/* While the cat lies on the message box (the Feed is on) the title has its place here: the computer page, the list of
          computers when held, and its dot. With the side rail up there is no title, and the computer's own mark stands. */}
      <If when={feedOn()} else={<>
        <HomeCat size={CAPSULE.cat.size} box={CAPSULE.cat.box} onPress={() => trayOpen() ? openCatPage() : openCatSideways()} laptop />
        <If when={!collapsed()}><BrainTitle name={computerName()} /></If>
      </>}>
        <HoldToSwitch testID="home-brain" label="Computer" onPress={() => trayOpen() ? openCatPage() : openCatSideways()} class="min-h-[44px] min-w-0 shrink flex-row items-center justify-center rounded-full active:opacity-70" style={{ minWidth: CAPSULE.control, paddingLeft: rail() ? 0 : 14, paddingRight: rail() ? 0 : 6 }}>
          <If when={!rail()} else={<><Icon name="desktop" size={22} tone="ink" /><View class="absolute right-1.5 top-1.5"><ComputerMark /></View></>}>
            <BrainTitle name={collapsed() ? "" : computerName()} mark />
          </If>
        </HoldToSwitch>
      </If>
      <If when={!collapsed()}><View class="flex-1" /></If>
      <If when={!rail()}><StateControl onPairAgain={() => openPage({ name: "computer" }, { name: "pair" })} capsule={{ short: () => collapsed() || large() }} /></If>
      <If when={!collapsed()}><Button ref={menuAnchor.ref} testID="brain-menu" accessibilityLabel="Brain's menu" onPress={() => menuOpen.set(true)}
          class="size-11 items-center justify-center rounded-full active:bg-accent">
          <Icon name="more-horizontal" size={22} tone="ink" />
        </Button></If>
    </Capsule>
  );
}

/** "Brain" in its capsule, over the computer's name when there are several; `mark`: the dot the cat carried after it. */
function BrainTitle(props: { name: string; mark?: boolean }) {
  const word = () => <Text role="header" maxFontSizeMultiplier={CAPSULE_TEXT_MAX} class="font-semibold text-foreground line-clamp-1" style={{ fontSize: CAPSULE.brain.size, lineHeight: CAPSULE.brain.line }}>Brain</Text>;
  return (
    <View testID="home-title" class="min-w-0 shrink justify-center" style={{ marginLeft: 2 }}>
      <If when={props.mark} else={word()}><View class="flex-row items-center gap-1.5">{word()}<ComputerMark /></View></If>
      <If when={props.name}><Text testID="home-computer" class="text-muted-foreground line-clamp-1" style={{ fontSize: CAPSULE.computer.size, lineHeight: CAPSULE.computer.line }}>{props.name}</Text></If>
    </View>
  );
}

/**
 * Brain's thread and composer in Mewla for Mac's window (win.css `.col`): at most 700 wide, centred, 24 in from its
 * edges (the rows' own 16 and 8 more), at every width, one column or two; the header above runs the window's width.
 * Elsewhere the page's own column holds them.
 */
/** The composer files dropped on Brain's thread go to (`FileDrop`). */
type DropInto = ReturnType<typeof signal<{ attach: (incoming: IncomingFiles) => void } | null>>;

function ThreadColumn(props: { on: boolean; children: JSX.Element }) {
  // Off the Mac the children are the page's own, untouched (no view, no branch around them).
  if (!props.on) return props.children;
  // The composer floats at the inner view's edges, 8 in as the rows are.
  return <View testID="mac-thread-column" class="w-full flex-1 self-center px-2" style={{ maxWidth: 700 }}><View class="flex-1">{props.children}</View></View>;
}

/** Brain's Brain host sheet (the tray's Switch executor, the computer page's Switch). */
const hostSheetOpen = signal(false);

function Body(props: { handlers: Parameters<typeof ChatTimeline>[0]["handlers"]; capsule?: { top: () => number; reading: CapsuleReading }; /** The composer's height, floating over the thread. */ under: () => number; away: Signal<boolean> }) {
  const openTerminal = (id: string) => openBrainTerminal(id);
  // What the page shows, as one word: the branch below is made again only when the word changes. Read as
  // conditions in the JSX, every Brain snapshot (each Work and Worker change) and every chat state made the
  // thread again: its rows all drawn anew (the whole page flashed) and the list back at its end (owner 11-13).
  // A thread is its own list: another thread (a past one, Current chat, New chat) is made anew and opens where
  // the person had read it back to, else at its end; the same thread under a restarted host is not made anew.
  const shows = computed(() => {
    const on = surface();
    // No agent on the computer: Brain can't start, and the thread offers the agents' own installers (m-noagent), on
    // the phone as on the Mac (owner 12-12: what is missing, with one next step, everywhere).
    if (on === "host_down" && brainAgentInstalls(brain()).length > 0) return "no_agent";
    // Open but not ready (the agent's own sign-in or first-run question): the thread stays, with what the person
    // sent ("Not sent") and the agent's question card, and "Brain can't start" with Open terminal under it.
    if (on === "host_down" && !brainHostOpenButNotReady(brain())) return on;
    if (on !== "chat" && on !== "host_down") return on;
    if (brainChatUnavailable(brain())) return "unavailable";
    return chatState() === "failed" ? "failed" : `chat:${routedBrainThread() ?? brain()?.chat_thread_id ?? ""}`;
  });
  return (
    // Under a capsule, and over the composer, the thread is padded itself; the other states stand between the two.
    <View class="flex-1" style={{ paddingTop: props.capsule && !shows().startsWith("chat:") ? props.capsule.top() : 0, paddingBottom: shows().startsWith("chat:") ? 0 : props.under() }}>
      {/* One of these at a time, by `shows`; the thread is made again for each thread it names. */}
      <If when={shows() === "unavailable"}><BrainChatUnavailable onOpenTerminal={openTerminal} onSwitchExecutor={() => hostSheetOpen.set(true)} /></If>
      <If when={shows() === "failed"}><BrainChatFailed onOpenTerminal={openTerminal} reason={brainThread().conversation?.reason} /></If>
      <Each of={shows().startsWith("chat:") ? [shows()] : []} key={(thread) => thread}>{(thread) => {
        const threadId = () => thread().slice("chat:".length);
        return (
        // Its reading place is kept by computer and thread: made again (a hot patch to this page, a past thread and
        // back) it opens where the person had read back to, or at its end. It opens on its own thread's rows: the
        // thread shown changes a moment before its chat does, and opened on the other thread's rows it stayed short
        // of its end when its own came in (FAILURES: ThreadStability's past thread, CI 11-16).
        <ChatTimeline testID="brain-chat" screens={{ thread: "brain", works: () => (routedBrainThread() ? "past" : "now") }} items={() => threadRows(threadId())} handlers={props.handlers} shown={homeShown} sent={brainSends} capsule={props.capsule} under={props.under} away={props.away} lines={updateLineRows} scope={brainThreadReadingScope(untracked(current)?.id ?? "", thread().slice("chat:".length))}
          empty={() => (
            // SPEC §16.4: nothing under 150 ms, the bottom-held placeholder, the slow line at 3 s, Try again at
            // 15 s; "What should Brain do?" only after a read that succeeded.
            <ThreadWait waiting={() => chatState() === "loading"} hasRows={() => threadRows(threadId()).length > 0} empty={() => <If when={isMacApp()} else={<Notice title="What should Brain do?" />}><MacReady /></If>}
              reload={() => brainChat()?.reload()} reconnect={() => linkHooks.reconnect()} computer={() => current()?.name}
              failedAction={{ title: "Open terminal", onPress: () => openTerminal(brain()?.host_worker?.id ?? ""), testID: "brain-chat-open-terminal" }} />
          )}
          foot={{
            shown: () => !routedBrainThread() && (requestsHere().length > 0 || sealedHere().length > 0 || chatUpdate() !== null || providerOutage() !== null || Boolean(brain()?.host_problem)),
            render: (anchor) => (
              // An update that waits says so here, above the requests: never silent (11-17).
              <View class="gap-2">
                {/* A model provider refusing requests holds work; one line says so and clears by itself. */}
                <ProviderOutageRow />
                <ChatUpdateRow />
                <RequestStack links={requestLinks} anchor={anchor} durable={durableHere} newest={newestHere} thread={{ brain: true }} cards={requests} picked={pickedRequest} notice={(text) => notice.set(text)} draft={brainDraft}
                  onSource={(card) => (card.terminal ? openBrainTerminal(card.sourceWorkerId!) : openSession(card.sourceWorkerId!))}
                  openLabel="Open" onOpenTerminal={(workerId) => (workerId === hostId() ? openBrainTerminal(workerId) : openSession(workerId))} />
                {/* Brain's agent open but not ready: why, and Open terminal, where its sign-in is answered. Last, by the
                    composer, so the keyboard does not hide it above the agent's own question. */}
                <BrainCantStartNotice onOpenTerminal={openTerminal} onSwitchExecutor={() => hostSheetOpen.set(true)} />
              </View>
            ),
          }}
          requests={() => (routedBrainThread() ? 0 : requestsHere().length)} reveal={revealRequests} goTo={goToAsk} />
        );
      }}</Each>
      {/* On the Mac, `m-waking`: the waking cat and "Waking up" in the middle. */}
      <If when={shows() === "waking"}><If when={isMacApp()} else={<Notice title="Brain is starting…" />}><MacWaking /></If></If>
      <If when={shows() === "host_down"}><BrainCantStart low={wide()} onOpenTerminal={openTerminal} onSwitchExecutor={() => hostSheetOpen.set(true)} /></If>
      <If when={shows() === "no_agent"}><MacNoAgent /></If>
      {/* A start before the computer answers: connecting is a wait (the placeholder), Offline only at `link.away`. */}
      <If when={shows() === "offline"}>
        <ThreadWait testID="brain-offline" waiting={() => true} empty={() => <View />} reload={() => {}}
          reconnect={() => linkHooks.reconnect()} computer={() => current()?.name} />
      </If>
    </View>
  );
}

function Composer(props: { text: ReturnType<typeof createComposerText>; editor: ReturnType<typeof createMessageEdit>; dropInto: DropInto; over: Signal<number>; perch?: boolean; loadImage?: PictureLoader; away: () => boolean }) {
  const editor = props.editor;
  // A toast stays `motion.toast` (SPEC §16.1), then goes; a new one starts its own time.
  let noticeTimer: ReturnType<typeof setTimeout> | undefined;
  effect(() => {
    if (!notice()) return;
    clearTimeout(noticeTimer);
    noticeTimer = setTimeout(() => notice.set(""), motion.toast);
  });
  cleanup(() => clearTimeout(noticeTimer));
  const tools = createBrainComposer({ text: props.text, onNotice: (text) => notice.set(text), onSent: () => brainSends.set(untracked(brainSends) + 1) });
  // Pasted into the field or dropped on the thread: chips, as picked ones.
  const attach = (incoming: IncomingFiles) => void attachIncoming(tools.uploads, incoming).catch((error) => notice.set(error instanceof Error ? error.message : "Could not attach the file."));
  props.dropInto.set({ attach });
  cleanup(() => props.dropInto.set(null));
  const block = () => brainComposerBlock({ surface: surface(), snapshot: brain(), chat: chatState() });
  // Quick Chat's glance (mac/glance.ts) goes with the next message only, before any files.
  const sendWithGlance = (value: string) => {
    const chip = props.perch ? untracked(glance) : null;
    const sent = tools.send(value, chip?.attachments ?? []);
    if (chip) dropGlance(true);
    return sent;
  };
  // With a comic held (its Change), the next words are for its line, not for Brain; words that did not get there stay.
  const sendComicChange = (value: string): void | false => {
    const at = untracked(changingComic);
    if (!at || !value.trim()) return false;
    changingComic.set(null);
    void askChange(at.comic, at.take, value).then((taken) => {
      if (taken || untracked(props.text.text)) return;
      props.text.set(value);
      changingComic.set(at);
    });
  };
  effect(() => {
    if (changingComic()) untracked(focusComposer);
  });
  effect(() => {
    if (props.perch || !typingWanted() || !homeShown() || trayOpen() || block()) return;
    // The field itself comes a moment after this.
    const soon = setTimeout(() => {
      typingWanted.set(false);
      focusComposer();
    }, 50);
    cleanup(() => clearTimeout(soon));
  });
  effect(() => {
    const row = comicComing() && `comic:${comicComing()}`;
    if (!row || !items().some((item) => item.id === row)) return;
    untracked(() => { comicComing.set(""); brainSends.set(brainSends() + 1); });
  });
  effect(() => {
    const said = comicNotice();
    if (said) untracked(() => { notice.set(said); comicNotice.set(""); });
  });
  effect(() => {
    const said = askNotice();
    if (said) untracked(() => { notice.set(said); askNotice.set(""); });
  });
  const pairAgain = () => tray().state.kind === "pair";
  const cat = () => feedOn() && !props.perch;
  const suggested = () => (routedBrainThread() || changingComic() || replyingTo() ? "" : offeredSuggestion(brainThread(), requestsHere().length > 0));
  // While Brain wakes on the Mac the composer says so (`m-waking`: "Connecting…").
  const placeholder = () => changingComic() && !editor.edit() ? "What should change?" : brainComposerPlaceholder({ waking: isMacApp() && surface() === "waking", connection: connection(), shown: shownConnection() });
  return (
    <>
      <ChatComposer over={props.over} text={props.text} placeholder={placeholder} canSend={tools.canSend} attached={() => tools.uploads.ready().length > 0}
        disabled={() => Boolean(block()) || pairAgain()} disabledReason={() => (pairAgain() ? `Pair ${current()?.name || "your computer"} again` : block() ?? "")}
        onSend={(value) => (untracked(editor.edit) ? (void editor.send(value), false) : untracked(changingComic) ? sendComicChange(value) : sendWithGlance(value))}
        running={() => activity()?.status === "running"} stopping={() => stoppingFor() === activity()?.id} canStop={() => connection() === "connected"} onStop={() => void stop()}
        active={() => homeShown() && !trayOpen() && !catOpen()} pickerOpen={tools.pickerOpen}
        suggestion={suggested}
        onFiles={attach}
        attach={tools.attach}
        quote={() => <If when={replyingTo() && !editor.edit() && !changingComic()}><ComposerQuote reply={() => replyingTo()!} onRemove={() => replyTo(null)} /></If>}
        onRecall={() => {
          const item = lastEditablePrompt(untracked(items), { connected: untracked(connection) === "connected", running: untracked(activity)?.status === "running" });
          if (item) editor.open(item);
        }}>
        {/* The cat lies on whatever is on top here, so it comes first (the Feed is on). */}
        <If when={cat()}><BoxCat asks={() => requestsHere().length > 0} typing={() => Boolean(props.text.text()) || keyboardFrame().height > 0} reading={props.away} /></If>
        <MentionPanel text={props.text.text} executors={tools.executors} onPick={(draft) => props.text.set(draft)} />
        <If when={props.perch}><GlanceChipRow /></If>
        <If when={editor.edit()}><EditChip editor={editor} wide={cat()} /></If>
        <If when={changingComic() && !editor.edit()}><ChangeComicChip load={props.loadImage} wide={cat()} /></If>
        <If when={brainAboutWork() && !editor.edit() && !changingComic()}><AboutWorkChip wide={cat()} work={() => brainAboutWork()!} onRemove={() => brainAboutWork.set(null)} /></If>
        {/* SPEC §11 Toast: an ink pill over the composer, never a line pushing it up, gone after `motion.toast` (craft S07). */}
        <If when={notice()}><View class="absolute -top-14 left-0 right-0 items-center" style={{ pointerEvents: "box-none" }}>
            <Toast testID="brain-toast" text={notice()} onPress={() => notice.set("")} />
          </View></If>
      </ChatComposer>
    </>
  );
}

/** Brain's menu › Browse workspace: Brain's folder, its host Session playing its media when it runs. */
export function browseWorkspace(): void {
  openPage(workspaceRoute(brainHostIdentity()));
}

/** What a held piece of Brain's live thread leads to: the quote in the composer, its field open in the same movement, and the emoji on it. */
const holdHost: HoldHost = {
  reply: (to) => {
    brainAboutWork.set(null);
    replyTo(to);
    focusComposer();
  },
  takesEmoji: () => brain()?.takes_emoji === true,
  emojiOn,
  react,
};

/** A picture on Brain's host, as the thread and the Feed draw it. */
export const brainPicture = (path: string, full?: boolean): Promise<string | null> => {
  const server = untracked(current);
  return server ? chatImage(currentTransport(), server.id, untracked(brain)?.host_worker?.cwd, path, full) : Promise.reject(new Error("No computer yet."));
};

export function Home(props: { perch?: PerchHome } = {}) {
  const text = createComposerText(brainDraft);
  // What's New waits while Brain's composer holds a draft.
  effect(() => brainComposing.set(text.text().trim().length > 0));
  // Brain's thread is never rewound: an edited message goes out as a new one.
  const editor = createMessageEdit({ text, brain: true, messageRewind: () => false, send: (value, answers) => brainChat()?.send(value, [], answers?.work, answers?.reply) });
  const handlers = {
    onUserMessage: (item: Parameters<typeof editOnTap>[0]) => {
      if (!untracked(routedBrainThread)) editOnTap(item, { editor, connected: untracked(connection) === "connected", running: untracked(activity)?.status === "running" });
    },
    // A past thread is read-only: its Work cards only read.
    get work() {
      return routedBrainThread() ? undefined : workHandlers;
    },
    workingSince: () => activity()?.started_at,
    // What Brain asks is answered where it stands, in a past thread too.
    asks: askHost,
    // A card in Brain's reply (core/genui/card.ts): a press goes to Brain as the person's message; a past thread only reads.
    get onCardSend() {
      return routedBrainThread() ? undefined : (answer: CardAnswer) => {
        brainChat()?.send(cardActionMessage(answer));
        brainSends.set(untracked(brainSends) + 1);
      };
    },
    get onCardError() {
      return routedBrainThread() ? undefined : (message: string) => void brainChat()?.send(message);
    },
    // A comic of a message or a picture (Labs › Comics): its row comes at the thread's end, so the thread goes there.
    get onComic() {
      return routedBrainThread() || !comicsOn() ? undefined : (source: ComicSource) => void startComic(source).then((id) => comicComing.set(id));
    },
    // A piece of the live thread held (chat/hold): a reply to it, an emoji on it. A past thread only reads.
    get hold() {
      return routedBrainThread() ? undefined : holdHost;
    },
    // A reply's image (a Calendar run's result too) is a file on Brain's host.
    loadImage: brainPicture,
  };
  // Mewla for Mac's window: the header runs the window's width, the thread and the composer sit in the column.
  const macColumn = density() === "window";
  // The capsule header on a phone (SPEC §11); wide (an open iPhone Duo too) keeps its own header (crossing the gate switches them).
  const phone = onPhoneLayout();
  const capsuled = () => phone && !wide();
  const capsule = createCapsule();
  const inset = () => (rail() ? capsuleRailInset(safeArea().top) : capsuleInset(safeArea().top));
  // A phone's sideways swipes on the thread (core/shell/sideSwipe.ts): right the cat's page (in from the left, where the
  // cat is), left Work (in from the right, where its control is). Only while Brain is the page shown and nothing is
  // over it; never on the web, wide or the Mac (their panes and rail are the way there).
  const pull = createSidePull({
    enabled: () => !holding() && capsuled() && !props.perch && platform.os !== "web" && homeShown() && !trayOpen() && !catOpen() && !findOpen(),
    onOpen: (to) => (to === "computer" ? openCatSideways() : openTraySideways()),
  });
  // One more thing that needs the person, or the computer going out of reach: it expands.
  let lastState = untracked(() => tray().state);
  effect(() => {
    const now = tray().state;
    const before = lastState;
    lastState = now;
    const more = now.kind === "needs" && (now.count ?? 0) > (before.kind === "needs" ? before.count ?? 0 : 0);
    const trouble = ["connecting", "offline", "pair", "cant_start"].includes(now.kind) && now.kind !== before.kind;
    if (more || trouble) untracked(capsule.expand);
  });
  // Coming back to Brain shows it expanded.
  let wasShown = untracked(homeShown);
  effect(() => {
    const shown = homeShown();
    if (shown && !wasShown && !untracked(trayOpen)) untracked(capsule.expand);
    wasShown = shown;
  });
  // The composer under the thread, while there is one (a past thread has none): where dropped files go.
  const dropInto: DropInto = signal(null);
  // The composer's height: it floats over the thread (chat/Composer `over`); 0 while there is none.
  const composerOver = signal(0);
  /** The person reads back in the thread. */
  const away = signal(false);
  // ⌘F / Ctrl F on Brain's page opens Find; its own keys while it is open. Another computer's Brain is another history.
  effect(() => {
    if (!homeShown()) return;
    keymap.bind("mod+f", openFind);
  });
  bindFindKeys();
  let findServer = untracked(current)?.id;
  effect(() => {
    const id = current()?.id;
    if (id !== findServer) untracked(closeFind);
    findServer = id;
  });
  return (
    <NavPage title="Brain" column="reading" frame={macColumn ? false : undefined} headerVisible={false} header={<View />} rail={[
      { id: "stop", transient: true, icon: "stop", label: stoppingFor() === activity()?.id ? "Stopping Brain" : "Stop Brain", onPress: () => void stop(), shown: () => activity()?.status === "running" && connection() === "connected" },
      { id: "brain-menu", icon: "more-horizontal", label: "Brain's menu", onPress: () => menuOpen.set(true), ref: menuAnchor.ref },
    ]}>
      <CapsulePage>
        <pull.Page>
        {/* With the side rail up (an open iPhone Duo on its side, beside the pane) nothing is left for the header. */}
        <If when={findOpen() && !wide()}><FindHeader top={() => (capsuled() || rail() ? safeArea().top : homeHeaderInset())} /></If>
        <If when={!capsuled() && !rail() && !(findOpen() && !wide())}><If when={props.perch} else={<HomeHeader />}>{(perch) => perch().header()}</If></If>
        <FileDrop testID="file-drop-brain" onFiles={() => dropInto()?.attach ?? null}>
          <ThreadColumn on={macColumn}>
            <If when={routedBrainThread()}><View style={{ paddingTop: capsuled() ? inset() : 0 }}><PastThread /></View></If>
            <pull.Thread>
              <Body handlers={handlers} capsule={phone ? { top: () => (capsuled() && !routedBrainThread() ? inset() : 0), reading: capsule.reading } : undefined} under={composerOver} away={away} />
              {/* Find (history/Find.tsx): a hit's thread or every hit, over the live chat, which stays where it was. */}
              <If when={findCovers()}><FindCover under={composerOver} /></If>
              <If when={findOpen() && wide()}><FindFloat /></If>
            </pull.Thread>
            <If when={findOpen() && !wide()} else={<If when={!routedBrainThread()}><Composer text={text} editor={editor} dropInto={dropInto} over={composerOver} perch={Boolean(props.perch)} loadImage={handlers.loadImage} away={away} /></If>}><FindBar /></If>
          </ThreadColumn>
        </FileDrop>
        </pull.Page>
        {/* A sideways pull moves the thread underneath the header. */}
        <If when={capsuled() && !findOpen()}><BrainCapsule capsule={capsule} /></If>
        <If when={props.perch}>{(perch) => <Tray opened={perch().tray} top={() => perch().trayTop} onPairAgain={() => openPage({ name: "computer" }, { name: "pair" })} onNewSession={perch().onNewSession} onShowCard={showRequestCard} onShowAsk={showAsk}
          onUseExecutor={(id) => {
            const executor = (brain()?.executors ?? []).find((ref) => ref.id === id);
            if (executor) void currentBrain.hostSwitch.switchTo(executor);
          }}
          onSwitchExecutor={() => hostSheetOpen.set(true)} />}</If>
        {/* A phone's browser too: the cat's tap brings the page there (the swipe is the native apps' alone, above). */}
        <If when={capsuled() && !props.perch}><CatPanel onSwitchExecutor={openBrainHost} /></If>
        <If when={!wide() && !props.perch}><Tray top={capsuled() ? inset : undefined} onPairAgain={() => openPage({ name: "computer" }, { name: "pair" })} onNewSession={() => newSessionOpen.set(true)} onShowCard={showRequestCard} onShowAsk={showAsk}
          onUseExecutor={(id) => {
            const executor = (brain()?.executors ?? []).find((ref) => ref.id === id);
            if (executor) void currentBrain.hostSwitch.switchTo(executor);
          }}
          onSwitchExecutor={() => hostSheetOpen.set(true)} /></If>
        <BrainMenu open={menuOpen} onClose={() => menuOpen.set(false)} anchor={menuAnchor.node}
          onOpenTerminal={(hostWorkerId: string) => openBrainTerminal(hostWorkerId)}
          onBrowseWorkspace={browseWorkspace}
          onNewChat={() => startNewChat()}
          onFind={openFind}
          onComputer={capsuled() && feedOn() ? openCatSideways : undefined}
          onNotice={(text) => notice.set(text)} />
        <BrainHostSheet open={hostSheetOpen} onClose={() => hostSheetOpen.set(false)} />
        <ResultSheet />
        <ComicShareSheet load={handlers.loadImage} />
      </CapsulePage>
    </NavPage>
  );
}

/**
 * The Brain composer's words: "Sends when back online" only once the computer is away (after the first 10 s,
 * `shownConnection`); a page still opening its socket is connecting, not offline (owner 11-24, a Windows user's reload).
 */
export function brainComposerPlaceholder(state: { waking: boolean; connection: string; shown: string }): string {
  if (state.waking) return "Connecting…";
  if (state.connection === "connected") return "Tell Brain";
  return state.shown === "waiting" ? "Sends when back online" : "Connecting…";
}
