import { cleanup, colorScheme, computed, createMotion, effect, ErrorBoundary, lifecycle, List, platform, reduceMotion, signal, Text, untracked, View, type JSX, type ListRef, type Signal, type ViewRef } from "nsh";
import { TableMark } from "../kit/sideways";
import { SentAboutWork } from "../work/AboutWork";
import { PRESS, PRESSED } from "../kit/press";
import { animateLayout, curve } from "../kit/moves";
import { Toast } from "../kit/Toast";
import { threadType } from "../kit/density";
import { delayed } from "../kit/wait";
import { derived } from "../kit/derived";
import { motion } from "../../core/motion/tokens";
import { color, withAlpha } from "../kit/colors";
import { brain, currentTransport, workers } from "../session";
import type { CapsuleReading } from "../shell/Capsule";
import { CAPSULE } from "../../core/shell/capsule";
import { noteScroll } from "../pets/hold";
import { rail } from "../shell/layout";
import { elapsedShort } from "../../core/sessions/activity";
import { elapsedNow } from "../kit/elapsedClock";
import { Button, TextView, type TextViewDocument } from "nsh/base";
import { findTerms, markDocument, markRuns, type MarkDocument } from "../../core/history/mark";
import { createStreamParser } from "../../core/timeline/streamParse";
import type { MenuItem } from "nsh/desktop";
import { messageCopyText } from "../../core/timeline/messageCopy";
import { Shimmer } from "../kit/Shimmer";
import { isWorkingRow } from "../../core/conversation/timeline";
import type { ActivityTimelineItem } from "../../core/timeline/activityTypes";
import type { ComicSource } from "../../core/comics/api";
import type { ComicTimelineItem } from "../../core/comics/comic";
import type { GrantRequestTimelineItem } from "../../core/timeline/grantRequestModel";
import type { PluginNoticeTimelineItem } from "../../core/timeline/pluginNoticeModel";
import { ABOVE, BELOW, sameNeighbours, toolNeighbours } from "../../core/timeline/toolGroups";
import type { AgentScreenTimelineItem, AnsweredTimelineItem, BrainWorkEventTimelineItem, DateDividerItem, DisplayAttachment, MessageTimelineItem, PieceReaction, PlanTimelineItem, TimelineItem } from "../../core/timeline/types";
import { withDayDividers } from "../../core/timeline/dayDividers";
import { seenUnreadResults, workCardModel } from "../../core/timeline/workCardModel";
import { type UpdateLineItem, withUpdateLines } from "../../core/timeline/updateLines";
import { openWhatsNew } from "../whatsnew/state";
import { FOLDED_TEXT_HEIGHT, messageFolds } from "../../core/timeline/messageFold";
import { readingPlace, readingPlaceIndex, readingPlaceOf, rememberReadingPlace } from "../../core/timeline/readingPlace";
import { rowSteps } from "../../core/timeline/rowFeed";
import { keyedSplice, scrollTraceOn, traceScroll } from "../../core/timeline/scrollTrace";
import { keptEmoji } from "../../core/chat/reactions";
import { Icon } from "../icons/Icon";
import comicIcon from "../icons/menu/comic.png";
import copyIcon from "../icons/menu/copy.png";
import replyIcon from "../icons/menu/reply.png";
import { fileGlyph } from "../kit/fileGlyph";
import { ChatImage } from "./ChatImage";
import { PictureViewer } from "./PictureViewer";
import { PictureNote } from "./pictureActions";
import { pictureKey, samePictures, sentPictures, threadPictures } from "../../core/timeline/threadPictures";
import { AskCard, type AskHost, type AskViews } from "./AskCard";
import { landingStep } from "../../core/timeline/landing";
import { INLINE_CODE, SELECTION } from "./TimelineRows";
import { Caption } from "../kit/kit";
import { FileName } from "../kit/FileName";
import { ActivityRow, createExpansion, GrantRequestCard, PluginNoticeCard, PlanRow, renderCodeWhile, WorkCard, workCardAsks, WorkHeader, type Expansion, type HeaderPlaces, type WorkCardHandlers } from "./TimelineRows";
import { withWorkScreens, type WorkPlace } from "../../core/timeline/screenRows";
import { keptPictures } from "../screenfloat/agentDisplays";
import { createCardScreen, ScreenPicture, type ThreadScreens } from "./ScreenPicture";
import { workSpans } from "../../core/screen/still";
import { withoutSessionId } from "../../core/sessions/listRow";
import { createToldSeen } from "./toldSeen";
import { headedWorks, markWorkHeaders, mayNameWork, WORK_HEADER, workLinkId } from "../../core/timeline/workHeaders";
import { cardMessageWords, cardThread, sameCardThread, type CardAnswer, type CardThread } from "../../core/genui/card";
import { ComicRow, type ComicHandlers } from "./comic/ComicRow";
import { AnsweredRow } from "./RequestCard";
import { brainFiles, brainHostIdentity, openChatLink, openChatPath } from "./links";
import { createReplyLinks } from "./chatFileLinks";
import { createRevealedReply } from "./reveal";
import type { SessionFileIdentity } from "../../core/files/sessionFilePreview";
import { writeClipboard } from "../kit/clipboard";
import { askPieceOf, pieceBody, pieceOf, pieceWords, replyPieces, type ReplyPiece } from "../../core/timeline/pieces";
import type { MessageReply } from "../../core/timeline/types";
import type { Box } from "../../core/chat/holdLayout";
import { createHoldLayer, type HoldLayer, type HoldRow } from "./hold/layer";
import { Holdable, TextSelects, type HoldHost, type Picked } from "./hold/Holdable";
import { HeldBlocks, SelectBlock } from "./hold/blocks";
import { HOLD_BLOCK, holdBlocks } from "../../core/timeline/holdBlocks";
import { BubbleQuote } from "./hold/quote";


/**
 * A reply's table (soft-final SPEC §11 Table): a surface card, radius 20, inside the text's margins like a code
 * block; hair lines between rows, none between columns; cells 15/22 and at least 132 wide, so a short cell stays
 * on one line and three columns or more scroll sideways inside the card rather than squeeze, with the scroll
 * indicator; the header 13/600 soft. The SPEC's 24 pt right-edge fade is not drawn: TextView has no part over its
 * table scroll (NSH 0.5.1), and a cell's non-breaking spaces do not widen its column (the text is clipped).
 */
const TABLE = {
  table: "m-0 overflow-hidden rounded-(--radius-group) border-0 bg-card",
  tableScroll: "m-0",
  tableRow: "border-0 bg-transparent",
  tableHead: "bg-transparent",
  // No min-width of its own: NSH gives each column a floor (its cells' whole text when short, half its widest line,
  // 10–30 rem, when long) and the table scrolls past the floors. A cell wider than its column ran into the next
  // one on Android ("9,308" over "2027-03-31", owner 11-20).
  tableCell: "border-0 border-t border-border px-4 py-3 text-sub",
  tableHeaderCell: "border-t-0 text-caption font-semibold leading-4 text-muted-foreground",
  code: INLINE_CODE,
};


/**
 * The jump control floats over the thread, often over a bubble, so it must read as floating: the sheet-surface
 * fill (lighter than a bubble in dark) and the full float shadow (SPEC 11 Jump control).
 */
// The capsule's floating shape (SPEC §11): sheet-surface, a 1 pt hairline ring, and in light a 1 pt contact shadow.
// A soft 48 pt shadow was cut square on Android at the thread's edge (designer, wave 2).
const jumpFloat = () => colorScheme() === "dark"
  ? "border border-border bg-sheet-surface"
  : "border border-border bg-sheet-surface shadow-[0_1px_2px_rgb(19_20_22_/_0.06)]";

/**
 * The 12 pt canvas fade under the page header (SPEC §11, the mock's `.nav::after`): the thread passes under
 * the header cleanly instead of a half line cut hard against its second line. NSH draws no gradient, so
 * six 2 pt strips of the page's paper step its opacity down. Taps go through it.
 */
const FADE = [0.94, 0.78, 0.6, 0.42, 0.24, 0.08];
function HeaderFade() {
  return (
    <View testID="header-fade" class="absolute left-0 right-0 top-0" style={{ pointerEvents: "none" }}>
      {FADE.map((opacity) => <View class="h-[2px] bg-background" style={{ opacity }} />)}
    </View>
  );
}

/**
 * The jump control's place (SPEC §11 Jump control, 16 from the right above the dock) and its moves: it rises 8 pt from
 * .94 over `dur.base` and fades out over `dur.fast`. It floats over the thread as its own surface (`jumpFloat`) with
 * nothing painted behind it: the thread stays visible down to the composer. A canvas band under it (craft wave 1)
 * read as a black screen on the owner's phone (12-07), so none comes back.
 */
/** The ids of the person's messages already drawn once: only a new one arrives with a move. */
const arrived = new Set<string>();

function JumpLayer(props: { leaving: () => boolean; children: JSX.Element }) {
  const rise = createMotion({ enter: { keyframes: { opacity: [0, 1], translateY: [8, 0], scale: [0.94, 1] }, duration: motion.dur.base, easing: curve("enter") } });
  effect(() => {
    if (props.leaving()) void rise.play({ keyframes: { opacity: [1, 0] }, duration: motion.dur.fast, easing: curve("exit") });
  });
  return (
    <View class="absolute bottom-0 left-0 right-0" style={{ ...rise.style, pointerEvents: "box-none" }}>
      <View class="items-end px-4 pb-3" style={{ pointerEvents: props.leaving() ? "none" : "box-none" }}>{props.children}</View>
    </View>
  );
}

export type MessageHandlers = {
  /** The thread's own: on which sides a tool row has another one (core/timeline/toolGroups.ts). */
  neighbours?: () => ReadonlyMap<string, number>;
  /** A tap on one of the person's own sent messages: Edit, where it can be (the ✎ Editing chip). */
  onUserMessage?: (item: MessageTimelineItem) => void;
  /** When the running turn started (the provider's own clock): "Working · 1:05". */
  workingSince?: () => string | undefined;
  /** "∞ Sleeping until 15:40" while the running turn sleeps, instead of "Working". */
  sleeping?: () => string;
  /** A link pressed in a reply: a web page, or a file the Session wrote. None: the chat's own (`openChatLink` on Brain's files). */
  onLink?: (url: string) => void;
  /** A file a tool call names, pressed. None: the chat's own (`openChatPath` on Brain's files). */
  onFile?: (path: string) => void;
  /** The run of the Session whose replies these are, which says which paths they name are files. None: Brain's host. */
  fileIdentity?: () => SessionFileIdentity | null;
  /** An image a reply shows by its path on the computer, as a data URL. */
  /** A picture by its path on the computer: phone-sized for a row, the original when `full` (the viewer). */
  loadImage?: (path: string, full?: boolean) => Promise<string | null>;
  /** Brain's thread: where its Work cards lead. */
  work?: WorkCardHandlers;
  /** A picture pressed (its `pictureKey`): the chat's viewer opens on it. Set by the chat itself. */
  openPicture?: (key: string) => void;
  /** A sent picture changed its frame height once decoded. Set by the chat itself. */
  onPictureResize?: () => void;
  /** Find's current hit: that row is lit. */
  focusRow?: () => string | null;
  /** What Find searched for: its words are lit in every message's text, shaded in the lit row. */
  findQuery?: () => string;
  /** An agent's UI card (core/genui/card.ts): a press goes to it as the person's message, an error as Mewla's. None: read-only. */
  onCardSend?: (answer: CardAnswer) => void;
  onCardError?: (message: string) => void;
  /** Brain's thread: what it asks in its replies (AskCard.tsx). None: such a block is code. */
  asks?: AskHost;
  /** The thread's own: its ask cards on screen, and the one the person was brought to. */
  askViews?: AskViews;
  /** The live pictures of its agents' screens. Set by the thread itself, for one that is open and not read back in Find. */
  screens?: ThreadScreens;
  /** Set by the thread: where its replies' Work headers are. */
  headerPlaces?: HeaderPlaces;
  /** Makes a comic of a message (Brain's live thread, while comics are on). None: no such item. */
  onComic?: (source: ComicSource) => void;
  /** Brain's live thread: a piece of it held answers to these (chat/hold). None: a long press selects text, as everywhere else. */
  hold?: HoldHost;
  /** Where the held piece is drawn. Set by the chat itself. */
  holdLayer?: HoldLayer;
  /** To the piece a message answers. Set by the chat itself. */
  goToPiece?: (reply: MessageReply) => void;
  /** What the thread holds of its cards, and its newest reply's id. Set by the chat itself. */
  cards?: () => CardThread;
  newestReply?: () => string;
};

const NO_CARDS: CardThread = { answers: new Map(), reported: new Set() };

/** In Find's view a match is bold ink (`strong`) and, in the lit row, on a shade of ink as the row's well is (`highlight`), a step deeper than the well. */
const findShade = () => withAlpha(color("ink"), colorScheme() === "dark" ? 0.2 : 0.12);

/**
 * Find's lit row (history/Find.tsx): the row on a well of ink, as a hovered or pressed row is (kit/ChoiceRow), in
 * the app's neutrals in both schemes. A layer under the row, so its text keeps its place as ⌃ ⌄ step.
 */
function FindWell() {
  return <View class="absolute bottom-0 left-2 right-2 top-0 rounded-(--radius-menu) bg-foreground/[0.06]" style={{ pointerEvents: "none" }} />;
}

/** A sleeping turn says so, still; else "Working" with the turn's elapsed time, on the clock the tray and Work rows read, a light running through the words (kit/Shimmer). */
function WorkingRow(props: { since: () => string | undefined; sleeping: () => string }) {
  const label = () => elapsedShort(Date.parse(props.since() ?? ""), elapsedNow());
  return <View class="px-4"><If when={!props.sleeping()} else={<Text testID="sleeping" class="text-sub text-muted-foreground" style={{ fontVariant: ["tabular-nums"] }}>{props.sleeping()}</Text>}><Shimmer testID="working" class="text-sub" style={{ fontVariant: ["tabular-nums"] }} text={() => (label() ? `Working · ${label()}` : "Working…")} /></If></View>;
}

/** The fade at a folded bubble's foot: its text going out into the bubble (the bubble's surface, stepping up). */
const BUBBLE_FADE = [0.12, 0.3, 0.5, 0.7, 0.86, 0.96];
function BubbleFade() {
  return (
    <View class="absolute bottom-0 left-0 right-0" style={{ pointerEvents: "none" }}>
      {BUBBLE_FADE.map((opacity) => <View class="h-[4px] bg-card" style={{ opacity }} />)}
    </View>
  );
}

/** Mewla's own drawings for Android's menu (icons/menu, the cat of the app's icon): they stand among other apps' full-colour icons. */
const MENU_ICONS = { comic: comicIcon, copy: copyIcon, reply: replyIcon } as const;

/**
 * An item's icon in an Android phone's selection menu: OPPO and OnePlus draw one on every line behind the arrow. A
 * picture, not an SVG: NSH draws an SVG in the one colour of the menu's words. An iPhone's menu and the desktops' are
 * words alone.
 */
export function menuIcon(name: keyof typeof MENU_ICONS, os: string = platform.os): Pick<Extract<MenuItem, { label?: string }>, "icon"> {
  return os === "android" ? { icon: MENU_ICONS[name] } : {};
}

/**
 * The system's own Copy and Select all, which the app's items stand in place of (NSH 0.12). What else Android's menu
 * had, Share and other apps' actions such as Translate, the host adds after them (TextActions.kt); an iPhone's never
 * had more than these two for a text of ours.
 */
const SYSTEM_ITEMS: MenuItem[] = [{ role: "copy" }, { role: "selectAll" }];

/**
 * The app's item of a message's selection menu, after Copy and Select all: the whole message
 * on the clipboard as the Markdown it was written in (core/timeline/messageCopy), however little of it is selected or
 * shown. The system's Copy of a selection leaves a list's numbers out: they are drawn beside the text, not in it.
 */
function copyMessage(body: () => string): MenuItem[] {
  return [{ label: "Copy message", ...menuIcon("copy"), onSelect: () => void writeClipboard(messageCopyText(untracked(body))).catch(() => {}) }];
}

/** A picture that is a file on the computer, which is what a comic can be made of. */
const comicPicture = (path: string | undefined): string | undefined => (path && /^(\/|[A-Za-z]:[\\/])/.test(path) ? path : undefined);

/**
 * An iPhone shows a menu's items in one row while they fit; the rest wait behind an arrow, which also brings the
 * keyboard up, over a menu low on the screen. The short word keeps this one in the row (seen on iOS 27.2).
 */
export const comicLabel = (os: string = platform.os) => (os === "ios" ? "Comic" : "Make a comic");

/** A message's menu: a comic of the whole message (its words, and its picture) while comics are on, then Copy message. */
export function messageMenu(body: () => string, handlers: MessageHandlers, picture?: () => string | undefined): MenuItem[] {
  const make = handlers.onComic;
  return [
    ...(make ? [{ label: comicLabel(), ...menuIcon("comic"), onSelect: () => make({ text: untracked(body), picture: comicPicture(untracked(() => picture?.())) }) }] : []),
    ...copyMessage(body),
  ];
}

/**
 * The menu of a message whose text the system selects, a Session's: Copy, Select all, then `items`. On a Mac a right
 * click on selected words keeps the system's menu whole (Look Up, Share, Speech), which the app cannot add to; the
 * items are on one with nothing selected.
 */
export function selectionMenu(items: () => MenuItem[], desktop = platform.desktop) {
  const picked = signal(false);
  return {
    items: (): MenuItem[] | undefined => (picked() ? undefined : [...SYSTEM_ITEMS, ...items()]),
    selected: desktop ? ({ text }: { text: string }) => picked.set(Boolean(text.trim())) : undefined,
  };
}

/** A long press is the text's (its selection), never a tap: on the bubble's edge it does nothing. */
const holdIsNoTap = () => {};

/** A run of the person's message in Find's view: a match is bold ink, on a shade in the lit row. */
function FoundRun(props: { text: string; hit: boolean; lit: () => boolean }) {
  return (
    <If when={props.hit} else={props.text}>
      <Text class="font-semibold text-foreground" style={props.lit() ? { backgroundColor: findShade() } : undefined}>{props.text}</Text>
    </If>
  );
}

/**
 * A file the person sent (SPEC §1.7): the composer's tile (`AttachmentTile`), its kind's glyph and its name on one
 * line, on the surface the words are on. 240 wide whatever its name (a long name gives way, never widens anything: a
 * name laid out at its own width made the List size the row for fewer lines of text than it drew, owner 12-05).
 * A tap opens it in Mewla.
 */
function SentFile(props: { file: DisplayAttachment; onOpen: () => void }) {
  return (
    <Button testID="user-message-file" accessibilityLabel={`Open ${props.file.name}`} onPress={props.onOpen}
      class="h-16 w-[240px] flex-row items-center gap-2 rounded-2xl bg-card pl-2 pr-4 active:opacity-70">
      <View class="size-10 items-center justify-center"><Icon name={fileGlyph(props.file)} size={22} color="foreground" /></View>
      <View class="w-0 grow"><FileName name={props.file.name} class="text-sub font-medium text-foreground" /></View>
    </Button>
  );
}

/** Pairs, for pictures sent together: rows of two whose height never depends on the width they are laid out at. */
function pairs<T>(items: readonly T[]): T[][] {
  const out: T[][] = [];
  for (let i = 0; i < items.length; i += 2) out.push(items.slice(i, i + 2));
  return out;
}

function UserMessage(props: { item: () => MessageTimelineItem; handlers: MessageHandlers; expansion: Expansion; lit: () => boolean }) {
  const it = props.item;
  // Its words as the person sees them: a press on a card is its label, without the values it carries for the agent.
  const said = computed(() => cardMessageWords(it().body));
  const found = computed(() => findTerms(props.handlers.findQuery?.() ?? ""));
  // A long message folds (`messageFolds`): its first lines, fading out, and a chevron that opens and closes
  // it, open or not kept by id while the thread lives. The text stays whole under the fold, so Select all
  // copies the whole message.
  const textHeight = signal(0);
  const folds = () => Boolean(it().body) && messageFolds(textHeight());
  const open = () => props.expansion.isOpen(it().id);
  const folded = () => folds() && !open();
  const failed = () => it().pending && it().pendingLifecycle === "failed";
  const waiting = () => it().pending && !failed();
  // SPEC §16.4 Sending: the message at full strength at once; a clock beside it only once it is slow (3 s);
  // at the outbox's limit it dims and says "Not sent" with Try again.
  const slow = delayed(() => Boolean(waiting()), motion.wait.slow);
  // What it carries comes first, each a thing of its own (SPEC §1.7): its pictures, then its files, then the words.
  const pictures = () => sentPictures(it().attachments);
  const files = () => it().attachments.filter((file) => !pictures().includes(file));
  const items = () => messageMenu(() => it().body ?? "", props.handlers, () => pictures()[0]?.path);
  const menu = selectionMenu(items);
  const tap = () => !it().pending && props.handlers.onUserMessage?.(it());
  const openFile = (file: DisplayAttachment) => props.handlers.onFile?.(file.path);
  const openPicture = (file: DisplayAttachment) => props.handlers.openPicture?.(pictureKey(untracked(it).id, file.path));
  const picture = (file: DisplayAttachment, frame: "sent" | "sent-tile") => (
    <ChatImage frame={frame} src={file.path} alt={file.name} load={props.handlers.loadImage} onOpen={() => openPicture(file)} onResize={frame === "sent" ? props.handlers.onPictureResize : undefined}
      onComic={props.handlers.onComic && comicPicture(file.path) ? () => props.handlers.onComic?.({ text: untracked(it).body, picture: file.path }) : undefined} />
  );
  const type = threadType();
  const about = (): MessageReply => ({ messageId: it().messageId ?? it().id, from: "you", words: pieceWords(said() ?? ""), ...(it().work ? { work: it().work! } : {}) });
  const held = props.handlers.hold && props.handlers.holdLayer ? holdOf(props.handlers, () => it().id, about, () => messageCopyText(it().body ?? ""), () => it().reactions, { message: { body: () => it().body ?? "", picture: () => pictures()[0]?.path } }) : null;
  /** The bubble's inside: what it answers, its words, its fold. */
  const words = (lifted: boolean) => (
    <>
      <If when={it().reply}><BubbleQuote reply={() => it().reply!} onPress={props.handlers.goToPiece && !lifted ? () => props.handlers.goToPiece?.(untracked(it).reply!) : undefined} /></If>
      <View testID={folded() ? "user-message-folded" : "user-message-body"} class="overflow-hidden" style={{ maxHeight: folded() ? FOLDED_TEXT_HEIGHT : undefined }}>
        <If when={HeldBlocks()?.choosing()} else={<Text testID="user-message-text" onPress={held ? undefined : tap} onLongPress={held ? undefined : holdIsNoTap} onLayout={lifted ? undefined : ({ bounds }) => textHeight.set(bounds.size.height)}
          class={`shrink-0 ${type.bubbleText} ${SELECTION}`}><If when={found().length} else={said()}>{markRuns(said() ?? "", found()).map((run) => <FoundRun text={run.text} hit={run.hit} lit={props.lit} />)}</If></Text>}>
          {/* Select text on it: each line a view of its own, to take the one the finger was on, at the height the one
              text had (lines rounded one by one came out 2 pt taller and moved the thread). */}
          <View testID="user-message-text" class="shrink-0" style={{ height: textHeight() || undefined }}>{(said() ?? "").split("\n").map((line) => (
            <If when={line.trim()} else={<Text class={type.bubbleText}> </Text>}>
              <SelectBlock><Text class={`${type.bubbleText} ${SELECTION}`}>{line}</Text></SelectBlock>
            </If>
          ))}</View>
        </If>
        <If when={folded()}><BubbleFade /></If>
      </View>
      <If when={folds()}><Button testID="user-message-fold" accessibilityLabel={open() ? "Fold the message" : "Show the whole message"} onPress={() => props.expansion.toggle(untracked(it).id)}
          class="-mb-2 -mr-2 size-11 items-center justify-center self-end active:opacity-60">
          <Icon name={open() ? "chevron-up" : "chevron-down"} size={18} color="faint" />
        </Button></If>
    </>
  );
  // The person's message arriving at the foot as they send it rises 8 pt with its fade (SPEC §16.3 Arrive, craft V05):
  // once per message, only while it is on its way, so a recycled cell or a scroll back never plays it.
  const rise = createMotion();
  effect(() => {
    const id = it().id;
    if (arrived.has(id)) return;
    arrived.add(id);
    if (untracked(waiting)) void rise.play({ keyframes: { opacity: [0, 1], translateY: [8, 0] }, duration: motion.dur.base, easing: curve("enter") });
  });
  return (
    // A row holding one column that shrinks to the room (`min-w-0 shrink`), so a long unbroken word in the bubble wraps in
    // it: laid out as a column inside a column, the word's own width set the bubble's height and the row under it was drawn over
    // (owner 12-17: a long URL ran off the screen's left edge).
    <View class="max-w-[84%] flex-row justify-end self-end" style={rise.style}>
     <View class="min-w-0 shrink items-end gap-1.5">
      <If when={(it().work && !it().reply) || pictures().length || files().length}><View class={`max-w-full items-end gap-1.5 ${failed() ? "opacity-55" : ""}`}>
        {/* The Work the person attached (Brain chat's Work chip): its title, one tap to its page. */}
        <If when={it().work && !it().reply}><SentAboutWork work={() => it().work!} onOpen={props.handlers.work ? (id) => props.handlers.work?.onTitle(id) : undefined} /></If>
        <If when={pictures().length}><View testID="sent-pictures" class="items-end gap-1.5">
            <If when={pictures().length === 1} else={pairs(pictures()).map((row) => <View class="flex-row gap-1.5">{row.map((file) => picture(file, "sent-tile"))}</View>)}>
              {picture(pictures()[0]!, "sent")}
            </If>
          </View></If>
        <If when={files().length}><View testID="sent-files" class="items-end gap-1.5">
            {files().map((file) => <SentFile file={file} onOpen={() => openFile(file)} />)}
          </View></If>
      </View></If>
        <If when={it().body}><View class={`max-w-full flex-row ${failed() ? "opacity-55" : ""}`}>
          <If when={held} else={<View testID="user-message" selectable contextMenu={menu.items()} onSelectionChange={menu.selected} onPress={tap} onLongPress={holdIsNoTap}
            class={`min-w-0 shrink bg-card ${type.bubble}`}>{words(false)}</View>}>
            <Holdable layer={held!.layer} id={() => it().id} side="end" rows={held!.rows} emoji={held!.emoji} contextMenu={held!.contextMenu(items())}
              onPress={tap} class="min-w-0 shrink" render={(lifted) => <View testID={lifted ? undefined : "user-message"} class={`bg-card ${type.bubble}`}>{words(lifted)}</View>} />
          </If>
        </View></If>
      {/* Beside the message, so it takes no room in the thread when it comes. */}
      <If when={slow()}><View testID="message-slow" class="absolute -left-5 bottom-1"><Icon name="time" size={12} /></View></If>
      <If when={failed() && it().pendingFailureReason}><Text testID="not-sent-reason" class="text-right text-sub text-muted-foreground">{it().pendingFailureReason}</Text></If>
      <If when={failed()}><View class="flex-row items-center gap-3">
          <Text class="text-sub font-semibold">Not sent ·</Text>
          <Button testID="retry" onPress={() => it().onRetryPending?.()} class="min-h-[44px] justify-center"><Text class="text-sub font-semibold">Try again</Text></Button>
          <Button testID="discard" onPress={() => it().onDiscardPending?.()} class="min-h-[44px] justify-center"><Text class="text-sub text-muted-foreground">Delete</Text></Button>
        </View></If>
     </View>
    </View>
  );
}

/**
 * A delegated Worker's brief (BRAIN-LOOK item 6): the task Brain gave it, two lines at most and a tap
 * opens the rest, never Mewla's protocol and never as if the person had typed it. Open or not lives in
 * `expansion` by id, so a recycled cell does not carry it to another row.
 */
function DelegatedBrief(props: { item: () => MessageTimelineItem; expansion: Expansion }) {
  const task = () => props.item().delegatedTask ?? "";
  const open = () => props.expansion.isOpen(props.item().id);
  // A chevron where the task likely runs past two lines; a tap opens any task, since a line's width is not known here.
  const long = () => task().length > 80 || task().includes("\n");
  return (
    <Button testID="delegated-brief" accessibilityLabel={`Task from Brain: ${task()}`} onPress={() => props.expansion.toggle(props.item().id)}
      class="min-h-[44px] flex-row items-start gap-2 py-2.5 active:opacity-70">
      <Icon name="brain" size={18} />
      <Text testID={open() ? "delegated-task-open" : "delegated-task"} class={`min-w-0 flex-1 text-sub ${open() ? "" : "line-clamp-2"}`}>{task()}</Text>
      <If when={long()}><Icon name={open() ? "chevron-up" : "chevron-down"} size={18} color="faint" /></If>
    </Button>
  );
}

/**
 * One recycled cell. Every branch reads `item()` inside JSX, so a reused cell
 * shows the item it was given next; per-row state (open or not) lives in
 * `expansion`, by id.
 */
/**
 * A row whose views threw: nothing in its place, the error to the log and the computer (as a crash's summary
 * goes), and the row drawn again once its cell is handed another row or this one changes.
 */
function FailedRow(props: { error: unknown; reset: () => void; id: () => string }) {
  const failedOn = untracked(props.id);
  const error = props.error instanceof Error ? props.error : new Error(String(props.error));
  console.error(`chat row ${failedOn} failed: ${error.message}\n${error.stack ?? ""}`);
  try {
    currentTransport()?.send({ type: "client_diagnostic", name: "chat_row_error", request_id: `row-${Date.now().toString(36)}`, body: `${failedOn}: ${error.message}\n${error.stack ?? ""}`.slice(0, 4000) });
  } catch {
    // offline: the log has it
  }
  effect(() => {
    if (props.id() !== failedOn) untracked(props.reset);
  });
  return <View testID="row-failed" />;
}

/** Which view a row is drawn with (`TimelineRow`). */
function rowKind(item: TimelineItem | DateDividerItem | UpdateLineItem): string {
  if (item.type === "date-divider") return "divider";
  if (item.type === "update-line") return "update-line";
  if (item.type === "message") return item.delegatedTask ? "brief" : item.role === "user" ? "user" : "reply";
  if (isWorkingRow(item)) return "working";
  return item.type;
}

/** A link pressed in a reply: a Work's opens that Work (in Brain's thread), any other goes where the chat sends links. */
function openReplyLink(url: string, handlers: MessageHandlers): void {
  const work = workLinkId(url);
  if (work && handlers.work) return handlers.work.onTitle(work);
  handlers.onLink?.(url);
}

/** Between two pieces of a reply: what the text view leaves between two blocks, so a reply cut in pieces stands as it did whole. */
const PIECE_GAP = 12;

type ReplyTextProps = {
  item: () => MessageTimelineItem;
  body: () => string;
  streaming: () => boolean;
  paced: () => boolean;
  /** Whether the row is a reply now (a recycled cell reads one step before its branch is made again). */
  on: () => boolean;
  linked: (body: string, streaming: boolean) => string;
  lit: () => boolean;
  handlers: MessageHandlers;
  code: ReturnType<typeof renderCodeWhile>;
  width: () => number;
};

/** A reply's text, or one piece of it, drawn. */
function ReplyText(props: ReplyTextProps) {
  const type = threadType();
  const selects = TextSelects();
  const { linked } = props;
  // Find's words in this reply: its Markdown read into a document with every match marked, in a list, bold, a table or code.
  const terms = () => findTerms(props.handlers.findQuery?.() ?? "");
  // The reply as a document while it types out (open syntax drawn as if closed), while Find marks it, or when it names a
  // Work on a line of its own (that Work's header, core/timeline/workHeaders.ts); else its Markdown.
  // Typing goes through a document because the web host draws a TextView whose `markdown` a timer or frame changed
  // only with the next other update: the words came a server frame at a time there (12-04: 5.8 growths a second,
  // 51 characters each; as a document 60 a second, 4 each).
  // While it types out, its settled blocks are parsed once and only the rest each frame (craft S08: a whole parse a
  // frame cost more the longer the reply grew).
  const streamParse = createStreamParser((text) => TextView.parse(text, { streaming: true }) as unknown as MarkDocument);
  // Select text on the held piece: its blocks are drawn as views of their own, to take the one the finger was on.
  const blocks = HeldBlocks();
  const choosing = () => Boolean(blocks?.choosing());
  const marked = computed((): TextViewDocument | null => {
    if (!props.on()) return null;
    const found = terms();
    const streaming = props.streaming();
    const typing = props.paced() && streaming;
    const body = props.body();
    const works = mayNameWork(body);
    const cut = choosing();
    if (found.length === 0 && !typing && !works && !cut) return null;
    let document = typing ? streamParse(linked(body, typing)) : (TextView.parse(linked(body, typing), null) as unknown as MarkDocument);
    // While it streams, a header waits for its link's address to close: a cut id never shows as a Work.
    if (works) document = markWorkHeaders(document, streaming ? body : undefined);
    if (found.length > 0) document = markDocument(document, found, props.lit());
    if (cut) document = holdBlocks(document);
    return document as unknown as TextViewDocument;
  });
  const drawn = (markdown: () => string | null, document: () => TextViewDocument | null, selectable: () => boolean): JSX.Element => (
    <TextView markdown={markdown()} document={document()}
      options={{ streaming: props.streaming() }} selectable={selectable()} class={`${type.message} ${SELECTION}`}
      renderCodeBlock={props.code}
      renderTableActions={(table) => <TableMark table={table} />}
      classes={TABLE} styles={marked() ? { highlight: { backgroundColor: findShade() } } : undefined}
      onLinkPress={(event) => openReplyLink(event.url, props.handlers)}
      renderCustom={(node) => <If when={node.name === HOLD_BLOCK} else={<If when={node.name === WORK_HEADER}><WorkHeader id={node.attributes?.id ?? ""} label={node.attributes?.label ?? ""} screens={props.handlers.screens} onOpen={props.handlers.work?.onTitle} place={props.handlers.headerPlaces} message={() => props.item().messageId ?? props.item().id} /></If>}>
        <SelectBlock style={node.attributes?.room ? { marginTop: Number(node.attributes.room) } : undefined}>{drawn(() => null, () => ({ blocks: node.children ?? [] }), () => false)}</SelectBlock>
      </If>}
      renderImage={(image) => {
        const key = pictureKey(props.item().id, image.src);
        return <ChatImage src={image.src} alt={image.alt} load={props.handlers.loadImage} width={props.width} onOpen={() => props.handlers.openPicture?.(key)}
          onComic={props.handlers.onComic && comicPicture(image.src) ? () => props.handlers.onComic?.({ picture: image.src }) : undefined} />;
      }} />
  );
  return drawn(() => (marked() ? null : linked(props.body(), props.streaming())), marked, () => selects() && !choosing());
}

/** The rows of a held piece's menu, and its emoji. */
function holdOf(handlers: MessageHandlers, id: () => string, about: () => MessageReply, copy: () => string, reactions: () => readonly PieceReaction[] | undefined, more: { said?: () => string; message?: { body: () => string; picture?: () => string | undefined } } = {}) {
  const host = handlers.hold!;
  const layer = handlers.holdLayer!;
  const said = more.said ?? copy;
  /** The reply to a few words of it: the same piece, quoted by them. */
  const some = (picked: string): MessageReply => ({ ...untracked(about), words: pieceWords(picked), text: picked });
  /** What a right click had for the whole message: a phone's is on Select text's menu (`contextMenu`). */
  const whole = (picked: string): HoldRow[] => {
    const message = more.message;
    if (!message) return [];
    const all = messageCopyText(untracked(message.body));
    const make = handlers.onComic;
    return [
      ...(picked || all !== untracked(copy) ? [{ id: "copy-message", label: "Copy message", icon: "copy" as const, onPress: () => void writeClipboard(all).catch(() => {}) }] : []),
      ...(make ? [{ id: "comic", label: comicLabel(), icon: "paw" as const, onPress: () => make({ text: untracked(message.body), picture: comicPicture(untracked(() => message.picture?.())) }) }] : []),
    ];
  };
  const rows = (picked = "", pointer = false, beyond = false): HoldRow[] => [
    { id: "reply", label: "Reply", icon: "undo", flies: true, onPress: (from) => host.reply(picked && !beyond ? some(picked) : { ...untracked(about), text: untracked(said) }, from) },
    { id: "copy", label: "Copy", icon: "copy", onPress: () => void writeClipboard(picked || untracked(copy)).catch(() => {}) },
    ...(pointer ? whole(picked) : [{ id: "select", label: "Select text", icon: "text" as const, onPress: () => layer.select(untracked(id)) }]),
  ];
  const emoji = { on: () => host.emojiOn(about(), keptEmoji(reactions(), about())), pick: (picked: string) => host.react(untracked(about), untracked(said), picked) };
  /** On words selected with the system's handles: Reply to just those, then the system's two and what the message has. */
  const contextMenu = (rest: MenuItem[]) => (picked: () => string): MenuItem[] => [
    { label: "Reply", ...menuIcon("reply"), onSelect: () => {
      const words = picked();
      if (words) host.reply(some(words), null);
    } },
    ...SYSTEM_ITEMS,
    ...rest,
  ];
  return { layer, rows, contextMenu, get emoji() { return host.takesEmoji() ? emoji : undefined; } };
}

/** One piece of a settled reply: held, it lifts on its own (chat/hold). */
function ReplyPart(props: Omit<ReplyTextProps, "body" | "streaming" | "paced" | "on"> & { piece: () => ReplyPiece; index: () => number; plainCode: ReplyTextProps["code"]; selected: (piece: Box) => Promise<Picked | null> }) {
  const id = () => `${props.item().id}#${props.index()}`;
  const about = (): MessageReply => {
    const piece = props.piece();
    return { messageId: props.item().messageId ?? props.item().id, from: "brain", words: pieceWords(piece.source), ...(piece.work ? { work: piece.work } : {}) };
  };
  const held = holdOf(props.handlers, id, about, () => messageCopyText(props.piece().source), () => props.item().reactions,
    { said: () => pieceBody(props.piece().source), message: { body: () => props.item().body ?? "" } });
  // The copy on the layer is only looked at: it tells the thread nothing of where it stands.
  const still: MessageHandlers = Object.create(props.handlers, { headerPlaces: { value: undefined }, askViews: { value: undefined } });
  return (
      <Holdable layer={held.layer} id={id} selected={props.selected} side="start" bare headed={() => Boolean(props.piece().work)} rows={held.rows} emoji={held.emoji} contextMenu={held.contextMenu(messageMenu(() => props.item().body ?? "", props.handlers))}
        render={(lifted) => <ReplyText item={props.item} body={() => props.piece().source} streaming={() => false} paced={() => false} on={() => true} linked={props.linked} lit={props.lit} handlers={lifted ? still : props.handlers} code={lifted ? props.plainCode : props.code} width={props.width} />} />
  );
}

/** An agent's screen where it began to be used: in Brain's thread under its Work's heading, in a Session's with what it does there. */
function AgentScreen(props: { item: () => AgentScreenTimelineItem; handlers: MessageHandlers }) {
  return (
    <If when={props.item().work} else={<SessionScreen item={props.item} handlers={props.handlers} />}>
      <View class="px-4"><WorkHeader id={props.item().work!} label="An agent's screen" screens={props.handlers.screens} onOpen={props.handlers.work?.onTitle} message={() => props.item().id} /></View>
    </If>
  );
}

/** A Session's own screen, in the turn that used it: what the agent does there now, and the picture. */
function SessionScreen(props: { item: () => AgentScreenTimelineItem; handlers: MessageHandlers }) {
  const worker = () => (props.item().work ? "" : props.handlers.screens?.name ?? "");
  const name = () => withoutSessionId(workers().find((w) => w.id === worker())?.name) || "The agent's screen";
  const { screen, words } = createCardScreen(() => ({ worker: worker() }), () => ({ since: props.item().since, until: props.item().until }), name);
  return (
    <If when={props.handlers.screens && screen()}>
      <View class="px-4 py-1"><View testID="session-screen" class="gap-2 rounded-(--radius-group) bg-card p-2">
        <If when={words()}><View class="px-2 pt-1"><Text testID="session-screen-says" class="text-sub text-muted-foreground line-clamp-1">{words()}</Text></View></If>
        <ScreenPicture screen={screen} title={name} words={words} thread={props.handlers.screens!} />
      </View></View>
    </If>
  );
}

/** A Work's card or result: held, it lifts as one. One that asks has its own answers. */
function HeldCard(props: { item: () => BrainWorkEventTimelineItem; handlers: MessageHandlers }) {
  const card = () => <WorkCard item={props.item} screens={props.handlers.screens} handlers={props.handlers.work} />;
  const model = () => workCardModel(props.item());
  const about = (): MessageReply => ({ messageId: props.item().event.event_id, from: "brain", words: pieceWords(model().summary || model().state), work: { id: model().workId, title: model().title } });
  const held = props.handlers.hold && props.handlers.holdLayer
    ? holdOf(props.handlers, () => props.item().id, about, () => [model().title, model().summary].filter(Boolean).join("\n"), () => props.item().event.reactions)
    : null;
  const line = () => model().kind === "line";
  return (
    <If when={held && !workCardAsks(props.item())} else={card()}>
      <Holdable layer={held!.layer} id={() => props.item().id} side="start" bare={line()} rows={(picked, pointer) => held!.rows(picked, pointer).filter((row) => row.id !== "select" || model().kind === "result")} emoji={held!.emoji} contextMenu={held!.contextMenu([])} render={card} />
    </If>
  );
}

export function TimelineRow(props: { item: () => TimelineItem | DateDividerItem | UpdateLineItem; expansion: Expansion; handlers: MessageHandlers }) {
  const it = props.item as () => TimelineItem;
  // The reply's width, which its pictures take.
  const textWidth = signal(0);
  // What a view of one type reads: the row's item while it is of that type, else the last one that was. A
  // recycled cell handed a row of another type reaches the views already drawn one step before the branch
  // above is made again; read as it is, a Work card read a message's `event` (owner 11-13 10:22).
  const as = <T extends TimelineItem["type"]>(type: T) => {
    let last: Extract<TimelineItem, { type: T }> | undefined;
    return () => {
      const now = it();
      if (now.type === type || last === undefined) last = now as Extract<TimelineItem, { type: T }>;
      return last;
    };
  };
  // Which view the row is, as one word: the branch is made again only when the word changes. A new object
  // for the same row (a streaming reply's next words, a status) reaches the views already drawn, which read
  // `item()` themselves; chosen in the JSX, each one drew the whole row anew (owner 11-13: rows flashed).
  const kind = computed(() => rowKind(it()));
  // Made once per row, here: written in a prop (`item={as(…)}`) the call becomes the prop's getter, and every
  // read made a new accessor that held nothing (the 10:27 crash came through that).
  const reply = as("message");
  const activity = as("activity") as () => ActivityTimelineItem;
  const plan = as("plan") as () => PlanTimelineItem;
  const pluginNotice = as("plugin-notice") as () => PluginNoticeTimelineItem;
  const grantRequest = as("grant-request") as () => GrantRequestTimelineItem;
  const comic = as("comic") as () => ComicTimelineItem;
  const answered = as("answered") as () => AnsweredTimelineItem;
  const work = as("brain-work-event") as () => BrainWorkEventTimelineItem;
  const screen = as("agent-screen") as () => AgentScreenTimelineItem;
  // The files a reply names as links, which preview them (`onLink`): a home path at once, any other (`worklog/a.md`)
  // once the Session's computer said it is a file there. Made again only when the text or that answer changes.
  const linked = createReplyLinks(() => props.handlers.fileIdentity?.() ?? null);
  // Its words as they appear: a streaming reply types out steadily, and counts as streaming until all of it is out.
  const typed = createRevealedReply(reply);
  // Its code blocks; a diagram in it is drawn once it stops streaming.
  const codeOf = (views: AskViews | undefined) => renderCodeWhile(typed.streaming, {
    text: () => reply().body ?? "",
    thread: () => props.handlers.cards?.() ?? NO_CARDS,
    get send() {
      return props.handlers.onCardSend;
    },
    get report() {
      return props.handlers.onCardError;
    },
    newest: () => props.handlers.newestReply?.() === reply().id,
    slot: () => it().id,
  }, (code) => {
    const host = props.handlers.asks;
    if (!host) return null;
    return <AskCard code={code} host={host} views={views} reply={{ text: () => reply().body ?? "", messageId: () => reply().messageId ?? reply().id, fresh: () => typed.streaming() || props.handlers.newestReply?.() === reply().id }} />;
  });
  const menu = selectionMenu(() => messageMenu(() => reply().body ?? "", props.handlers));
  const replyCode = codeOf(props.handlers.askViews);
  // The lifted copy's: its ask cards are not the thread's to find.
  const plainCode = codeOf(undefined);
  const comicHandlers: ComicHandlers = {
    load: (path, full) => props.handlers.loadImage?.(path, full) ?? Promise.resolve(null),
    open: (src) => props.handlers.openPicture?.(pictureKey(it().id, src)),
    live: () => Boolean(props.handlers.onComic),
  };
  const type = threadType();
  const lit = () => Boolean(props.handlers.focusRow) && props.handlers.focusRow!() === it().id;
  // Brain's live thread, a reply that is all there: in the pieces the person can hold (core/timeline/pieces.ts). Find marks
  // the whole reply, as before.
  // With a mouse one selection runs across the pieces, as across the reply before.
  let selected: { text: string; bounds?: { origin: { y: number }; size: { height: number } } } = { text: "" };
  let whole: ViewRef | null = null;
  /** The words selected, when they run through this piece: a menu asked for on another one is about that one. */
  const selectedIn = async (piece: Box): Promise<Picked | null> => {
    const { text, bounds } = selected;
    const at = text && bounds ? await whole?.measure() : null;
    if (!at) return null;
    const top = at.pagePosition.y + bounds!.origin.y, bottom = top + bounds!.size.height;
    // A line stands a little higher than its letters: only what reaches well into the gap between two pieces is past one.
    const slack = PIECE_GAP / 2, end = piece.y + piece.height;
    if (bottom - slack <= piece.y || top + slack >= end) return null;
    return { text, beyond: top < piece.y - slack || bottom > end + slack };
  };
  const pieces = computed(() => {
    if (kind() !== "reply" || !props.handlers.hold || !props.handlers.holdLayer || typed.streaming() || findTerms(props.handlers.findQuery?.() ?? "").length > 0) return null;
    return replyPieces(reply().body ?? "");
  }, { equals: (a, b) => a === b || JSON.stringify(a) === JSON.stringify(b) });
  // Tool rows next to each other are one group: a message's room only before its first and after its last.
  const room = () => {
    if (kind() !== "activity") return "py-1";
    const side = props.handlers.neighbours?.().get(it().id) ?? 0;
    return `${side & ABOVE ? "" : "pt-2"} ${side & BELOW ? "" : "pb-2"}`;
  };
  return (
    <View testID={lit() ? "find-lit-row" : undefined} class={room()}>
      <If when={lit()}><FindWell /></If>
      <If when={kind() === "update-line"} else={<><If when={kind() === "divider"} else={<If when={kind() === "brief"} else={<If when={kind() === "user"} else={<If when={kind() === "reply"} else={<If when={kind() === "working"} else={<If when={kind() === "activity"} else={<If when={kind() === "plan"} else={<If when={kind() === "plugin-notice"} else={<If when={kind() === "grant-request"} else={<If when={kind() === "comic"} else={<If when={kind() === "answered"} else={<If when={kind() === "brain-work-event"} else={<If when={kind() === "agent-screen"}><AgentScreen item={screen} handlers={props.handlers} /></If>}><View class="px-4 py-1"><HeldCard item={work} handlers={props.handlers} /></View></If>}><AnsweredRow item={answered} /></If>}><ComicRow item={comic} handlers={comicHandlers} /></If>}><GrantRequestCard item={grantRequest} /></If>}><PluginNoticeCard item={pluginNotice} /></If>}><PlanRow item={plan} /></If>}><ActivityRow item={activity} expansion={props.expansion} onFile={props.handlers.onFile}
          pictures={{ load: props.handlers.loadImage, open: (src) => props.handlers.openPicture?.(pictureKey(it().id, src)) }} /></If>}><WorkingRow since={() => props.handlers.workingSince?.()} sleeping={() => props.handlers.sleeping?.() ?? ""} /></If>}><View class="px-4">
          {/* A reply is its text alone (soft-final SPEC §11 Message): a long press selects it, code and table cells too,
              with the system's handles and a menu (`selectionMenu`; Copy message is all of it, as its Markdown).
              One selection runs across the whole reply. */}
          <If when={pieces()} else={<View testID="reply" selectable contextMenu={menu.items()} onSelectionChange={menu.selected} onLayout={({ bounds }) => textWidth.set(bounds.size.width)}>
            <ReplyText item={reply} body={typed.body} streaming={typed.streaming} paced={typed.paced} on={() => kind() === "reply"} linked={linked} lit={lit} handlers={props.handlers} code={replyCode} width={textWidth} />
          </View>}><View ref={(view) => { whole = view; }} testID="reply" selectable={platform.desktop} onSelectionChange={platform.desktop ? ({ text, bounds }) => { selected = { text: text.trim(), bounds }; } : undefined} onLayout={({ bounds }) => textWidth.set(bounds.size.width)} style={{ gap: PIECE_GAP }}>
              <Each of={pieces()!} key="index">{(piece, index) => <ReplyPart piece={piece} index={index} item={reply} linked={linked} lit={lit} handlers={props.handlers} code={replyCode} plainCode={plainCode} width={textWidth} selected={selectedIn} />}</Each>
            </View></If>
        </View></If>}><View class="px-4"><UserMessage item={reply} handlers={props.handlers} expansion={props.expansion} lit={lit} /></View></If>}><View class="px-4"><DelegatedBrief item={reply} expansion={props.expansion} /></View></If>}><View testID="date-divider" class="py-2">
          {/* The whole row's width, centred, one line: sized to its own word, a release build's measure wrapped "Toda / y". */}
          <Caption plain center text={(it() as unknown as DateDividerItem).label} />
        </View></If></>}><UpdateLine item={props.item as () => UpdateLineItem} /></If>
    </View>
  );
}

/**
 * An update's quiet line (core/whatsnew): "Updated to 0.4.9 · What's new"; a tap opens its notes. A version with no
 * notes (one released before every release had them) says only that Mewla updated: nothing to open.
 */
function UpdateLine(props: { item: () => UpdateLineItem }) {
  return (
    <If when={props.item().notes} else={
      <View testID="update-line" class="items-center self-center px-4 py-2">
        <Text class="text-caption text-muted-foreground">{`Updated to ${props.item().version}`}</Text>
      </View>
    }>
      <Button testID="update-line" accessibilityLabel={`Updated to ${props.item().version}. What's new`} onPress={() => openWhatsNew(untracked(props.item).version)}
        class="flex-row items-center justify-center gap-1 self-center px-4 py-2 active:opacity-70">
        <Text class="text-caption text-muted-foreground">{`Updated to ${props.item().version} ·`}</Text>
        <Text class="text-caption font-semibold text-foreground">What's new</Text>
      </Button>
    </If>
  );
}

/**
 * Within this of its end the list is at its end (following): it follows new rows there, and further up (reading) the
 * jump control shows. One distance for both: between two, the list did neither. SPEC §16.2: 48 pt (craft S02; 120
 * pulled a reader a line or two above the end back down).
 */
const AT_END = 48;

const named = new WeakMap<object, readonly string[]>();
/** The replies and cards that show a Work, in order, with when each was said. */
function workPlaces(items: readonly TimelineItem[]): WorkPlace[] {
  const out: WorkPlace[] = [];
  for (const item of items) {
    let works: readonly string[] = [];
    if (item.type === "agent-screen") works = item.work ? [item.work] : [];
    else if (item.type === "brain-work-event") works = [item.event.work_id ?? ""].filter(Boolean);
    else if (item.type === "message" && item.role === "assistant" && mayNameWork(item.body ?? "")) {
      works = named.get(item) ?? headedWorks(item.body ?? "");
      named.set(item, works);
    }
    if (works.length) out.push({ id: item.type === "message" ? item.messageId ?? item.id : item.id, at: Date.parse(item.timestamp ?? "") || Date.now(), works });
  }
  return out;
}

/** The thread's foot as a row of its list. */
type FootRow = { type: "thread-foot"; id: string };
const FOOT: FootRow = { type: "thread-foot", id: "thread-foot" };

export function ChatTimeline(props: {
  testID: string;
  items: () => TimelineItem[];
  empty: () => unknown;
  handlers?: MessageHandlers;
  /** The chat's identity for its reading position (a Session's key); none keeps no position. */
  scope?: string;
  /** Counts the person's sends: each brings the chat to its newest end, the sent message there and its reply under it. */
  sent?: () => number;
  /** Whether the chat is on screen: its tab or page can stay mounted, hidden, under another. */
  shown?: () => boolean;
  /**
   * The thread's foot, after the newest row: its open requests and what was just answered (SPEC §1.2).
   * A row of the list (not its footer), so it measures again as cards open, stack and seal. `anchor`
   * takes the open card's view, which the thread centres.
   */
  foot?: { shown: () => boolean; render: (anchor: (node: ViewRef) => void) => JSX.Element };
  /** The open requests: with the foot out of view, the jump control shows a red dot and their count. */
  requests?: () => number;
  /** Bumped to bring the foot (the open request) into view: a tray row, the cold start with a request open. */
  reveal?: () => number;
  /** A card of the thread to go to (what Brain asks, "Show in chat"): each new `tick` brings the ask's card in `row` into view, marked. */
  goTo?: () => { row: string; ask: string; tick: number };
  /**
   * Under a capsule header (`shell/Capsule.tsx`): the room above the first row, so nothing hides under the
   * capsule at rest, and the person's scrolling reported to it. The capsule draws the fade then.
   */
  capsule?: { top: () => number; reading: CapsuleReading };
  /**
   * Whose agents' screens it shows: `thread` "brain", or the Session's Worker. `works`: Brain's, with its Workers' screens
   * where they were used; "now" while the thread goes on, "past" for one read back. None: no pictures (Find).
   */
  screens?: { thread: string; works?: () => "now" | "past" };
  /** Set while the person reads back, away from the newest end. */
  away?: Signal<boolean>;
  /** How much of the thread's foot lies under what floats over it (the composer's `over`): the newest row ends above it. */
  under?: () => number;
  /** Brain's: the lines updates left (core/timeline/updateLines.ts), among the rows by their time. */
  lines?: () => readonly UpdateLineItem[];
  /**
   * Find's reading view (history/Find.tsx): it opens at `row` (or its middle, when the row is not one of its rows),
   * goes to `row` again each time `tick` changes, and says when its first or last row comes into view (`onEdge`),
   * where Find reads more of the thread.
   */
  focus?: { row: () => string | null; tick: () => number; /** Opened at an ask: its card, not the row's top. */ ask?: () => string; onEdge?: (side: "older" | "newer") => void };
}) {
  // A note at the foot of the chat for a moment (SPEC §11 Toast): why a link did not open.
  const notice = signal("");
  let noticeTimer: ReturnType<typeof setTimeout> | undefined;
  const say = (text: string) => {
    notice.set(text);
    clearTimeout(noticeTimer);
    noticeTimer = setTimeout(() => notice.set(""), motion.toast);
  };
  cleanup(() => clearTimeout(noticeTimer));
  // The page's handlers, read live (Brain's are getters); links and paths it does not handle open as
  // Brain's files: a page without its own is Brain's thread.
  const given = props.handlers ?? {};
  const handlers: MessageHandlers = Object.create(given);
  const files = brainFiles(say);
  if (!given.onLink) handlers.onLink = (url) => openChatLink(url, files);
  if (!given.onFile) handlers.onFile = (path) => openChatPath(path, files);
  // Tracked: a reply drawn before Brain's host run is known asks once it is.
  if (!given.fileIdentity) handlers.fileIdentity = () => (brain(), brainHostIdentity());
  // The picture viewer: every picture of the thread, in order; the one shown by its key.
  const viewing = signal<string | null>(null);
  const pictures = derived(() => threadPictures(props.items()), { equals: samePictures });
  handlers.openPicture = (key) => viewing.set(key);
  // What the thread's cards have had (their presses, their reported errors), from the person's own messages; and its
  // newest reply, whose cards alone report an error to their agent.
  handlers.cards = derived(() => cardThread(props.items() as readonly { type: string; role?: string; body?: string }[]), { equals: sameCardThread });
  handlers.newestReply = derived(() => {
    const items = props.items() as readonly { type: string; role?: string; id?: string }[];
    for (let i = items.length - 1; i >= 0; i--) if (items[i]!.type === "message" && items[i]!.role === "assistant") return items[i]!.id ?? "";
    return "";
  });
  const holdLayer = createHoldLayer();
  handlers.holdLayer = holdLayer;
  const askNodes = new Map<string, ViewRef>();
  const markedAsk = signal("");
  handlers.askViews = { place: (id, node) => {
    // A recycled cell shows another ask with the same view.
    for (const [other, held] of askNodes) if (held === node && other !== id) askNodes.delete(other);
    askNodes.set(id, node);
  }, marked: markedAsk };
  const expansion = createExpansion();
  let list: ListRef | undefined;
  const scope = props.scope ?? props.testID;
  const trace = (kind: string, data: Record<string, unknown> = {}) => traceScroll(scope, kind, data);
  trace("make");
  // Read back from the newest row: the jump button brings it into view again.
  const away = signal(false);
  // The jump control stays a moment after the list comes back to its end, fading out over `dur.fast` (SPEC §16.3).
  const jumpShown = signal(false);
  const jumpLeaving = signal(false);
  let jumpTimer: ReturnType<typeof setTimeout> | undefined;
  effect(() => {
    const far = away();
    untracked(() => {
      clearTimeout(jumpTimer);
      if (far) {
        jumpLeaving.set(false);
        jumpShown.set(true);
      } else if (jumpShown() && !jumpLeaving()) {
        jumpLeaving.set(true);
        jumpTimer = setTimeout(() => {
          jumpShown.set(false);
          jumpLeaving.set(false);
        }, reduceMotion() ? 0 : motion.dur.fast);
      }
    });
  });
  cleanup(() => clearTimeout(jumpTimer));
  // A day's label is the same object while its day and its label are: made anew on every update, each one was a new row.
  const dividers = new Map<string, DateDividerItem>();
  type Row = TimelineItem | DateDividerItem | UpdateLineItem | FootRow;
  // Brain's: each Worker's screen where it began to use it (core/timeline/screenRows.ts).
  const shownItems = derived((): TimelineItem[] => {
    const items = props.items();
    return props.screens?.works ? withWorkScreens(items, workPlaces(items), keptPictures(), props.screens.works() === "now") as TimelineItem[] : items;
  });
  // The thread's rows as they are now (derived: a run cut off keeps the rows it had, and the next change makes them).
  const target = derived((): Row[] => {
    const all = withUpdateLines(withDayDividers(shownItems()).map((row) => {
      if (row.type !== "date-divider") return row;
      const kept = dividers.get(row.id);
      if (kept?.label === row.label) return kept;
      dividers.set(row.id, row);
      return row;
    }), props.lines?.() ?? []);
    return props.foot?.shown() ? [...all, FOOT] : all;
  });
  /*
   * The rows the list holds: the thread's, one narrow change at a time (core/timeline/rowFeed.ts). NSH's List lays
   * out again every row between the first and the last key that changed; a full thread changes at both ends with
   * each event (the newest in, the oldest out), and the reader's place went with it. A change at both ends reaches
   * the list as two, a moment apart, and NSH keeps the rows on screen where they are through each.
   */
  const rows = signal<readonly Row[]>(untracked(target));
  handlers.neighbours = derived(() => toolNeighbours(rows()), { equals: sameNeighbours });
  let feeding: ReturnType<typeof setTimeout> | undefined;
  const feed = () => {
    feeding = undefined;
    const steps = rowSteps(untracked(rows), untracked(target));
    rows.set(steps[0]);
    // The rest from what the list holds then to the rows as they are then (more may have come meanwhile).
    if (steps.length > 1) feeding = setTimeout(feed, 0);
  };
  effect(() => {
    target();
    untracked(() => feeding === undefined && feed());
  });
  cleanup(() => clearTimeout(feeding));
  /*
   * One owner of where the chat is, in two states: following (within `AT_END` of its newest end: NSH's List keeps
   * that end in view as rows come and grow) and reading (anywhere else: nothing moves it, NSH keeps the rows on
   * screen where they are as rows change around them). Only the person's acts change it: their scrolling, a send
   * and the jump control (to the end), a tray row or link to a request (to its card). Where it opens is decided
   * once, when its first rows are in: the list is made then, at the row the person last read to or at its end.
   */
  let opening: { index?: number; centre: boolean } = { centre: false };
  // Find's row, or the middle of a reading view opened around a row it does not draw.
  const focusIndex = () => {
    const all = rows();
    const at = all.findIndex((row) => row.id === props.focus?.row());
    return at >= 0 ? at : all.length > 0 ? Math.floor(all.length / 2) : undefined;
  };
  const ready = signal(false);
  let following = true;
  let touched = false;
  let dragging = false;
  // How far the list is from its newest end, as it last scrolled (for the capsule's rest).
  let fromEnd = 0;
  let viewport = 0;
  let width = 0;
  let shownFirst: string | undefined;
  const mounted = signal(false);
  const anchor = signal<ViewRef | undefined>(undefined);
  // On Android, when the newest row is taller than the keyboard-shrunk list (a sent picture + file card + bubble
  // after aa526c907) and either resizes on image load or is replaced in place (pending → echo), RecyclerView re-anchors
  // to the row's top and drops `fromEnd` by the row's height. Re-pin once layout settles while still following.
  let settleUntil = 0;
  let settleTries = 0;
  let settleTimer: ReturnType<typeof setTimeout> | undefined;
  const cancelSettle = () => {
    settleUntil = 0;
    settleTries = 0;
    clearTimeout(settleTimer);
    settleTimer = undefined;
  };
  cleanup(cancelSettle);
  const scheduleSettle = (by: string, delay: number) => {
    clearTimeout(settleTimer);
    settleTimer = setTimeout(() => {
      settleTimer = undefined;
      if (dragging || !following || !list || Date.now() > settleUntil) return;
      if (viewport > 0 && fromEnd <= 2) return;
      if (settleTries >= 4) return;
      settleTries += 1;
      trace("cmd", { by, cmd: "scrollToEnd", animated: false, rows: untracked(rows).length });
      list.scrollToEnd({ animated: false });
    }, delay);
  };
  const settleEnd = (by: string, within = 250) => {
    if (dragging || !following) return;
    settleUntil = Date.now() + within;
    settleTries = 0;
    scheduleSettle(by, 50);
  };
  const under = () => props.under?.() ?? 0;
  // The composer grew or shrank (a line, chips, what sits on it): the end the person was at moves with it.
  let wasUnder = untracked(under);
  effect(() => {
    const now = under();
    if (now === wasUnder) return;
    wasUnder = now;
    untracked(() => settleEnd("under"));
  });
  handlers.onPictureResize = () => {
    if (following && !dragging) settleEnd("picture");
  };
  // Track every change of the rows' keys: for scroll tracing, and so a tail change while following
  // (such as a pending send swapped for the daemon's echo) re-pins the end if Android RecyclerView snaps up.
  let tracedKeys: string[] = [];
  let firstShown = -1;
  let lastShown = -1;
  effect(() => {
    const keys = rows().map((row) => row.id);
    const old = tracedKeys;
    const splice = keyedSplice(old, keys);
    tracedKeys = keys;
    if (!splice) return;
    if (scrollTraceOn()) {
      const covers = firstShown >= 0 && splice.removed > 0 && firstShown >= splice.at && firstShown < splice.at + splice.removed;
      trace("splice", { index: splice.at, removed: splice.removed, inserted: splice.inserted, rows: keys.length, firstShown, lastShown, covers, removedKeys: old.slice(splice.at, splice.at + Math.min(splice.removed, 6)), insertedKeys: keys.slice(splice.at, splice.at + Math.min(splice.inserted, 6)) });
    }
    if (old.length > 0 && splice.inserted > 0 && splice.at + splice.inserted >= keys.length && untracked(mounted)) {
      untracked(() => settleEnd("tail"));
    }
  });
  const openOnce = () => {
    if (untracked(ready) || untracked(rows).length === 0) return;
    // Read when the rows are in, not when the list is made: places kept from before a restart load meanwhile.
    const saved = props.scope ? readingPlaceOf(props.scope) : undefined;
    opening = { index: untracked(() => (props.focus ? focusIndex() : readingPlaceIndex(rows(), saved))), centre: untracked(openRequests) };
    following = opening.index === undefined && !opening.centre;
    trace("open", { saved, index: opening.index, rows: untracked(rows).length, centre: opening.centre });
    ready.set(true);
  };
  /**
   * Brings the foot's open card to the middle of the list, as far as the content lets it (it is near the
   * end): a card taller than the list shows from its top. Measured where it is laid out; from far up the
   * foot is not, so the list goes to it first. Without an open card, the end.
   */
  const centreRequest = async (animated: boolean) => {
    following = false;
    cancelSettle();
    const all = untracked(rows);
    const index = all.length - 1;
    const view = untracked(anchor);
    trace("cmd", { by: "centreRequest", cmd: "scrollToEnd?", foot: all[index] === FOOT, view: Boolean(view), rows: all.length });
    if (!list || all[index] !== FOOT || !view) return void list?.scrollToEnd({ animated });
    let card = await view.measure();
    if (!card) {
      list.scrollToIndex({ index, viewPosition: 1, animated: false });
      card = (await untracked(anchor)?.measure()) ?? null;
    }
    const box = await list?.measure();
    if (!list || !card || !box) return void list?.scrollToEnd({ animated });
    // In the band between a capsule header and the composer: the list runs under both.
    const head = untracked(() => props.capsule?.top() ?? 0);
    const top = head + Math.max(0, (box.bounds.size.height - untracked(under) - head - card.bounds.size.height) / 2);
    trace("cmd", { by: "centreRequest", cmd: "scrollToIndex", index, rows: untracked(rows).length });
    list.scrollToIndex({ index, viewPosition: 0, viewOffset: top - card.bounds.origin.y, animated });
  };
  const openRequests = () => Boolean(props.foot?.shown()) && (props.requests?.() ?? 0) > 0;
  openOnce();
  effect(() => {
    rows();
    openOnce();
  });
  // Opened with a request open and no place to go back to, the chat shows it centred (SPEC §3.1 cold
  // start), when its card is first laid out. A request that comes later only shows in the jump control.
  let centred = false;
  effect(() => {
    if (!mounted() || !anchor() || centred) return;
    centred = true;
    if (opening.centre && opening.index === undefined) untracked(() => void centreRequest(false));
  });
  /*
   * Brings an ask's card into view and marks it. Its row's top is not it: the ask ends the reply, and a long reply put
   * it screens below the fold (owner 12-24: "a tap and I am lost"). And a row far from the screen is placed by its
   * estimated height until it lays out, so one scroll misses: the card is measured where it came to be and the list
   * corrected, until it stands still in view. The person's own drag ends it.
   */
  let landing = 0;
  const landOnAsk = async (row: string, ask: string) => {
    const run = ++landing;
    const head = untracked(() => props.capsule?.top() ?? 0) + 12;
    let aim = head;
    let still = 0;
    let was: number | undefined;
    following = false;
    cancelSettle();
    markedAsk.set("");
    for (let step = 0; step < 40 && still < 3; step += 1) {
      const index = untracked(rows).findIndex((item) => item.id === row);
      if (index < 0 || !list) return;
      if (still === 0) list.scrollToIndex({ index, viewPosition: 0, viewOffset: aim, animated: false });
      await new Promise((done) => setTimeout(done, 50));
      if (run !== landing) return;
      const [card, box] = await Promise.all([askNodes.get(ask)?.measure() ?? null, list?.measure() ?? null]);
      if (run !== landing) return;
      // Its row is not laid out yet: the list goes to the row again.
      if (!card || !box) continue;
      const top = card.pagePosition.y - box.pagePosition.y;
      const next = landingStep({ top, was, height: card.bounds.size.height, under: head, viewport: box.bounds.size.height - untracked(under), aim });
      trace("cmd", { by: "landOnAsk", step, index, top: Math.round(top), aim: Math.round(aim), next: Math.round(next.aim) });
      was = top;
      still = next.there ? still + 1 : 0;
      aim = next.aim;
      if (next.there) markedAsk.set(ask);
    }
  };
  /**
   * A quote in the person's bubble leads to the piece it answers (a question they answered, to where it was asked): there
   * at once when it is in view, else the list goes to its row and then to the piece itself, a long reply's at its own place. It is tinted for a moment.
   */
  const goToPiece = async (reply: MessageReply) => {
    const all = untracked(rows) as readonly TimelineItem[];
    const index = all.findIndex((item) => (item.type === "message" ? (item.messageId ?? item.id) === reply.messageId : item.type === "brain-work-event" && item.events.some((event) => event.event_id === reply.messageId)));
    const row = all[index];
    // Not in this chat: a message about how a Work goes stands on that Work's page (daemon/brain/aside.go), or it is further up than the chat keeps.
    if (!row || !list) return reply.work && untracked(() => handlers.work) ? handlers.work!.onTitle(reply.work.id) : say("Not shown in this chat any more.");
    // An answer's quote is a question: the piece that asks it, whose words are the block's and not the piece's.
    const piece = row.type === "message" && row.role === "assistant"
      ? Math.max(0, reply.askId ? askPieceOf(replyPieces(row.body ?? ""), reply.words) : pieceOf(replyPieces(row.body ?? ""), { words: reply.words, work: reply.work?.id }))
      : null;
    const id = piece === null ? row.id : `${row.id}#${piece}`;
    const run = ++landing;
    const head = untracked(() => props.capsule?.top() ?? 0) + 12;
    let aim = head;
    for (let step = 0; step < 6; step += 1) {
      const [at, box] = await Promise.all([holdLayer.standsAt(id), list.measure()]);
      if (run !== landing) return;
      if (at && box) {
        const top = at.y - box.pagePosition.y;
        const bottom = box.bounds.size.height - untracked(under);
        if (top >= head - 4 && (top + at.height <= bottom || top <= head + 4)) break;
        // Its last way there is less than what it is off by at the list's end.
        if (step > 2 && fromEnd <= 1) break;
        if (step > 0) aim -= top - head;
      }
      following = false;
      cancelSettle();
      trace("cmd", { by: "goToPiece", cmd: "scrollToIndex", index, aim: Math.round(aim) });
      list.scrollToIndex({ index, viewPosition: 0, viewOffset: aim, animated: step === 0 && Math.abs(index - firstShown) < 12 });
      await new Promise((done) => setTimeout(done, step === 0 ? 380 : 80));
      if (run !== landing) return;
    }
    holdLayer.visit(id);
  };
  handlers.goToPiece = (reply) => void goToPiece(reply);
  // Find stepped to another hit in this view: the list goes there, the row's top at the list's.
  let seenTick = props.focus ? untracked(props.focus.tick) : 0;
  let focusPlaced = false;
  effect(() => {
    if (!props.focus || !mounted()) return;
    const tick = props.focus.tick();
    const first = !focusPlaced;
    if (!first && tick === seenTick) return;
    focusPlaced = true;
    seenTick = tick;
    const go = () => untracked(() => {
      following = false;
      cancelSettle();
      const index = focusIndex();
      trace("cmd", { by: "find", cmd: "scrollToIndex", index, first });
      // The row's top just under what floats over the list: a long reply shows from its start, where a third of the
      // way down put the matched words above the screen (a real 11-20 reply, 12-03).
      const head = (props.capsule?.top() ?? 0) + 12;
      if (index !== undefined) list?.scrollToIndex({ index, viewPosition: 0, viewOffset: head, animated: !first });
    });
    const ask = untracked(() => props.focus?.ask?.() ?? "");
    const row = untracked(props.focus.row);
    if (ask && row) return void landOnAsk(row, ask);
    // Opened: once its rows have laid out (they open at the row, at the top under the header).
    if (!first) return go();
    const timer = setTimeout(go, 60);
    cleanup(() => clearTimeout(timer));
  });
  // "Show in chat" in a Needs you row leads to its card.
  const seenGoTo = props.goTo ? untracked(props.goTo).tick : 0;
  effect(() => {
    if (!props.goTo || !mounted()) return;
    const { row, ask, tick } = props.goTo();
    if (tick === seenGoTo) return;
    untracked(() => void landOnAsk(row, ask));
  });
  // The person's acts, counted by the page: each new one moves the list (a count already there when the
  // list is made is not: back in the chat from the terminal, it does not jump to the last message sent).
  const seenReveal = props.reveal ? untracked(props.reveal) : 0;
  effect(() => {
    if (!props.reveal || props.reveal() === seenReveal || !mounted()) return;
    untracked(() => void centreRequest(true));
  });
  /*
   * A send and the jump control: to the newest end, following from then on. From further than a screen away the
   * list goes there at once: an animated scroll is dropped by NSH at the first change of the rows (the send's echo
   * comes within a moment), short of the end.
   */
  const toEnd = (by: string) => {
    following = true;
    landing += 1;
    markedAsk.set("");
    const animated = fromEnd <= viewport;
    trace("cmd", { by, cmd: "scrollToEnd", animated, rows: untracked(rows).length });
    list?.scrollToEnd({ animated });
    settleEnd(by);
  };
  const seenSent = props.sent ? untracked(props.sent) : 0;
  effect(() => {
    if (!props.sent || props.sent() === seenSent) return;
    // The rows make room for the sent message over `dur.move` instead of in one frame (craft V05; Telegram, iMessage);
    // the message itself is there at full strength from the first frame (SPEC §16.4 Sending, wave-4 designer veto).
    animateLayout({ arrive: "at once" });
    untracked(() => toEnd("send"));
  });
  // Where the list was while on screen. A browser drops a hidden list's scroll (its tab is
  // `display: none`), so on the web a return brings back that place, or the newest row
  // (FAILURES R4 #14: Brain came back some twenty screens up after every tab switch).
  const shown = () => (props.shown ? props.shown() : true);
  let last: { offset: number; atEnd: boolean } | null = null;
  if (platform.os === "web" && props.shown) {
    let wasShown = untracked(shown);
    effect(() => {
      const on = shown();
      const target = on && !wasShown ? last : null;
      wasShown = on;
      if (!target) return;
      const back = () => (target.atEnd ? list?.scrollToEnd({ animated: false }) : list?.scrollToOffset({ offset: target.offset, animated: false }));
      // Once the list is laid out again, and once more after its rows have measured.
      const first = setTimeout(back, 0);
      const settled = setTimeout(back, 120);
      cleanup(() => {
        clearTimeout(first);
        clearTimeout(settled);
      });
    });
  }
  // The rows on screen: a new result's card among them, in front of the person, is read (owner 12-06).
  const onScreen = signal<ReadonlySet<string>>(new Set());
  effect(() => {
    const work = props.handlers?.work;
    if (!work?.onSeen || !shown() || lifecycle() !== "active" || (work.seeing && !work.seeing())) return;
    const seen = seenUnreadResults(rows() as readonly { id: string; type?: string }[], onScreen());
    if (seen.length) untracked(() => seen.forEach((id) => work.onSeen!(id)));
  });
  const toldSeen = createToldSeen({
    told: () => props.handlers?.work?.told?.() ?? {},
    looking: () => { const work = props.handlers?.work; return Boolean(work?.onTold) && shown() && lifecycle() === "active" && (!work?.seeing || work.seeing()); },
    rows: () => rows() as readonly { id: string; type?: string; messageId?: string }[],
    onScreen,
    list: () => list,
    under,
    seen: (news) => props.handlers?.work?.onTold?.(news),
  });
  handlers.headerPlaces = toldSeen;
  if (props.screens) {
    const spans = derived(() => workSpans(workPlaces(shownItems())), { equals: (a, b) => a === b || JSON.stringify([...a]) === JSON.stringify([...b]) });
    handlers.screens = { name: props.screens.thread, shown: () => shown(), spanOf: (reply, work) => spans().get(`${reply}\n${work}`) };
  }
  let lastTraced = Number.NaN;
  // With the side rail up (iPhone Duo) the window has no status bar at its top, yet UIKit keeps a tap region there
  // (`_addWindowTopTapRegion` → `UIStatusBarManager handleTapAction:` → scroll to top): a press on the capsule's cat
  // scrolled Brain to its top as it pushed the computer page, so Back showed older messages (0/10 kept, round 4 on
  // the Duo simulator, 11-19). The bar's status items open Control Center there anyway: scroll-to-top is off.
  return (
    <View class="flex-1">
      <PictureViewer pictures={pictures} open={viewing} load={handlers.loadImage} />
      <If when={handlers.hold}><holdLayer.Layer /></If>
      <If when={ready()} else={<View testID={props.testID} class="flex-1" style={{ paddingBottom: under() }}>{props.empty() as never}</View>}><List keyboardShouldPersistTaps="handled" testID={props.testID} class="flex-1" scrollsToTop={!rail()} each={rows()} keyExtractor={(item) => item.id} ref={(node) => {
          list = node;
          trace("ref", { set: Boolean(node) });
          mounted.set(true);
        }}
        onScrollDragStart={() => {
          dragging = true;
          landing += 1;
          markedAsk.set("");
          cancelSettle();
          trace("drag", { phase: "start" });
          touched = true;
          props.capsule?.reading.dragStart();
        }}
        onScrollDragEnd={() => {
          dragging = false;
          trace("drag", { phase: "end" });
        }}
        onScrollEnd={({ offset }) => {
          props.capsule?.reading.rest(offset.y, fromEnd);
          props.away?.set(fromEnd > CAPSULE.atEnd);
        }}
        // Opens at its newest row (NSH 0.5, before the first frame), or at the row it was read back to.
        initialScrollAtEnd={opening.index === undefined}
        initialScrollIndex={opening.index}
        onViewableItemsChange={({ viewableItems }) => {
          // A hidden list's rows (a browser resets its scroll) are not where the person was.
          if (untracked(shown)) shownFirst = readingPlace(viewableItems);
          const shownIndices = viewableItems.filter((token) => token.isViewable).map((token) => token.index);
          onScreen.set(new Set(viewableItems.filter((token) => token.isViewable).map((token) => token.key)));
          firstShown = shownIndices.length ? Math.min(...shownIndices) : -1;
          lastShown = shownIndices.length ? Math.max(...shownIndices) : -1;
          trace("viewable", { first: firstShown, last: lastShown, firstKey: shownFirst });
          if (props.focus?.onEdge && firstShown === 0) props.focus.onEdge("older");
          if (props.focus?.onEdge && lastShown >= 0 && lastShown >= untracked(rows).length - 1) props.focus.onEdge("newer");
        }}
        // Following: the newest end stays in view as rows come and grow (and the keyboard takes room).
        maintainVisibleContentPosition={{ autoscrollToBottomThreshold: AT_END }} keyboardDismissMode="interactive"
        contentStyle={{ paddingTop: (props.capsule?.top() ?? 0) + 12, paddingBottom: under() + 12 }}
        onScroll={({ offset, contentSize, size }) => {
          // A hidden list's scroll (a browser resets it) is not where the person was.
          if (!untracked(shown)) return;
          fromEnd = contentSize.height - (offset.y + size.height);
          toldSeen.moved();
          viewport = size.height;
          // A new width (the phone turned, a window resized) wraps every row again: the list passes places short of its
          // end while it and the keyboard settle, and on NSH 0.11 Android it stays at one. Nobody scrolled there.
          if (width && size.width !== width) settleEnd("width", 1000);
          width = size.width;
          if (scrollTraceOn() && (Number.isNaN(lastTraced) || Math.abs(offset.y - lastTraced) > 1)) {
            trace("scroll", { offset: Math.round(offset.y), content: Math.round(contentSize.height), viewport: Math.round(size.height), fromEnd: Math.round(fromEnd), dragging, jump: Number.isNaN(lastTraced) ? 0 : Math.round(offset.y - lastTraced) });
            lastTraced = offset.y;
          }
          props.capsule?.reading.scroll(offset.y, fromEnd);
          props.away?.set(fromEnd > CAPSULE.atEnd);
          // The person's own scrolling holds the header cat still.
          if (touched) noteScroll();
          const settling = !dragging && following && Date.now() <= settleUntil;
          if (settling) {
            if (fromEnd > 2) scheduleSettle("scroll", 50);
            else {
              clearTimeout(settleTimer);
              settleTimer = undefined;
            }
          } else {
            following = fromEnd <= AT_END;
          }
          const far = !settling && fromEnd > AT_END;
          away.set(far);
          last = { offset: offset.y, atEnd: !far };
          if (!props.scope || !touched) return;
          rememberReadingPlace(props.scope, far ? shownFirst : undefined);
        }}
        empty={props.empty() as never}>
        {(item) => {
          // A recycled cell takes whatever row comes next: the foot's cell can become a row and back,
          // so which of the two it draws follows its item, not the item it was made for.
          const foot = computed(() => (item() as FootRow).type === "thread-foot");
          return (
            <View>
              <If when={foot()} else={<ErrorBoundary fallback={(error: unknown, reset: () => void) => <FailedRow error={error} reset={reset} id={() => (item() as TimelineItem).id} />}>
                  <TimelineRow item={item as () => TimelineItem | DateDividerItem | UpdateLineItem} expansion={expansion} handlers={handlers} />
                </ErrorBoundary>}>{props.foot!.render((node) => anchor.set(node)) as never}</If>
            </View>
          );
        }}
      </List></If>
      <If when={!props.capsule}><HeaderFade /></If>
      {/* What stands at the thread's foot stands above what floats there. */}
      <View class="absolute left-0 right-0 top-0" style={{ bottom: under(), pointerEvents: "box-none" }}>
      <If when={jumpShown()}><JumpLayer leaving={jumpLeaving}>
        <If when={(props.requests?.() ?? 0) > 0} else={<Button testID="jump-latest" accessibilityLabel="Jump to latest" onPress={() => toEnd("jump")} style={PRESS} activeStyle={PRESSED}
            class={`size-11 items-center justify-center rounded-full active:opacity-70 ${jumpFloat()}`}>
            <Icon name="arrow-down" size={18} color="foreground" />
          </Button>}><Button testID="jump-requests" accessibilityLabel={`${props.requests!()} open, jump to ${props.requests!() === 1 ? "it" : "them"}`} onPress={() => void centreRequest(true)}
            hitSlop={{ top: 2, bottom: 2 }} style={PRESS} activeStyle={PRESSED} class={`h-[40px] flex-row items-center gap-1.5 rounded-full px-3.5 active:opacity-70 ${jumpFloat()}`}>
            <View class="size-2 rounded-full bg-seal" />
            <Text class="text-sub font-semibold">{String(props.requests!())}</Text>
            <Icon name="arrow-down" size={16} color="foreground" />
          </Button></If>
      </JumpLayer></If>
      <PictureNote class="absolute bottom-16 left-4 right-4" />
      <If when={notice()}><View class="absolute bottom-16 left-4 right-4 items-center" style={{ pointerEvents: "box-none" }}>
          <Toast testID="chat-notice" text={notice()} onPress={() => notice.set("")} />
        </View></If>
      </View>
    </View>
  );
}
