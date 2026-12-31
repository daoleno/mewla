import { Tap, TextSelects } from "./hold/Holdable";
import { selectBlock } from "./hold/blocks";
import { cleanup, computed, reduceMotion, signal, Text, untracked, View, type JSX, type ViewRef } from "nsh";
import { sidewaysScroller } from "../kit/sideways";
import { bezier, motion } from "../../core/motion/tokens";
import { animateLayout } from "../kit/moves";
import { oneLine } from "../../core/timeline/oneLine";
import { Button, TextView, type TextViewInline } from "nsh/base";
import type { ActivityTimelineItem } from "../../core/timeline/activityTypes";
import { activityFileRows, type ActivityFileRow } from "../../core/timeline/activityFiles";
import { splitActivityStatusDetail } from "../../core/timeline/activityModel";
import { toolPictures } from "../../core/timeline/threadPictures";
import { distinctivePath } from "../../core/timeline/toolCallSemantics";
import { compactPathLabel } from "../../core/timeline/pathDisplay";
import { ChatImage, type PictureLoader } from "./ChatImage";
import { CardBlock, type CardHost } from "./genui/CardBlock";
import { isAskLanguage } from "../../core/timeline/asks";
import { isCardLanguage } from "../../core/genui/card";
import type { BrainWorkEventTimelineItem, PlanTimelineItem } from "../../core/timeline/types";
import { workCardModel, type WorkCardModel } from "../../core/timeline/workCardModel";
import { sameWorkWorkerLines, WORK_CARD_WORKERS, workDetailWorkerRow, workerName, type WorkWorkerLine } from "../../core/work/workers";
import { derived } from "../kit/derived";
import type { TrayRow } from "../../core/tray/model";
import { RowEnd, RowText, RowTile } from "../tray/rowParts";
import { tray } from "../tray/state";
import { elapsedNow } from "../kit/elapsedClock";
import { answerPrompt, decideApproval } from "../../core/conversation/turn";
import type { BrainCurrentWork, ResultAction, WorkWorkerSession } from "../../core/work/types";
import type { News } from "../../core/work/list";
import { resultActionLabel } from "../../core/work/resultActions";
import type { AgentKind, TerminalFlavor } from "../../core/sessions/workerPresentation";
import { AgentIcon } from "../icons/AgentIcon";
import { Icon as KitIcon } from "../kit/Icon";
import { clock } from "../calendar/clock";
import { wide } from "../shell/layout";
import { grantPermissionName, grantRequestView, grantTitle, type GrantRequestTimelineItem, type GrantRequestView } from "../../core/timeline/grantRequestModel";
import type { PluginNoticeTimelineItem } from "../../core/timeline/pluginNoticeModel";
import { grantRequestAction } from "../../core/screen/grantRequest";
import { openPermissions } from "../permissions/jump";
import { StateLine } from "../kit/RowTile";
import { signInFromChat } from "../more/extensions/plugins";
import { foldedCommand, shellWords, type ShellWord } from "../../core/timeline/shellWords";
import { Icon, type IconName } from "../icons/Icon";
import { ICON_ASSETS } from "../icons/assets";
import { connection, current, currentTransport, servers, switchTo } from "../session";
import { workAction } from "../../core/work/brainWork";
import { brainWorkTitle } from "../../core/work/surface";
import { BusyLabel, delayed, Spinner } from "../kit/wait";
import { PRESS, PRESSED } from "../kit/press";
import { choiceList, ChoiceMark, ChoiceRow, type ChoiceList } from "../kit/ChoiceRow";
import { haptic } from "../shell/haptics";
import { nav } from "../shell/nav";
import type { CardScreen } from "../../core/screen/still";
import { createCardScreen, ScreenMark, ScreenPicture, type ThreadScreens } from "./ScreenPicture";
import { agentDisplays, displayOfWorker } from "../screenfloat/agentDisplays";
import { isMermaidLanguage } from "../../core/mermaid/mermaid";
import { MermaidBlock } from "../mermaid/MermaidBlock";
import { density, requestCardSize, threadType } from "../kit/density";
import { writeClipboard } from "../kit/clipboard";
import { openWorkerLine } from "../work/links";
import { workHeaderRow } from "../../core/timeline/workHeaders";

/**
 * Which rows are open. A list recycles its cells, so a row's own signal would
 * follow the cell to another item: the open set lives with the chat, by id.
 */
export function createExpansion() {
  const open = signal<ReadonlySet<string>>(new Set());
  return {
    isOpen: (id: string) => open().has(id),
    // The row opens and folds over `dur.move` (craft S01), not in one frame.
    toggle: (id: string) => {
      animateLayout();
      const next = new Set(open());
      if (next.has(id)) next.delete(id);
      else next.add(id);
      open.set(next);
    },
  };
}
export type Expansion = ReturnType<typeof createExpansion>;

/** A fold's chevron: it turns with the row's height (half a turn over `dur.move`, SPEC §16.3), one icon, not a swap. */
function Fold(props: { open: () => boolean; size: number }) {
  return (
    <View style={{ transform: [{ rotate: props.open() ? "180deg" : "0deg" }], transitionProperty: "transform", transitionDuration: reduceMotion() ? 0 : motion.dur.move, transitionTimingFunction: bezier("move") }}>
      <Icon name="chevron-down" size={props.size} color="faint" />
    </View>
  );
}

const iconOf = (name: string | undefined, fallback: IconName): IconName => (name && name in ICON_ASSETS ? (name as IconName) : fallback);
const toneColor = (tone: string | undefined) => (tone === "failed" || tone === "danger" ? "destructive" : tone === "running" || tone === "accent" ? "foreground" : "muted-foreground");

/**
 * A chat's code block (soft-final SPEC §11 Message, the mock's `.codeblock`): a surface card, radius 20,
 * with a 48 pt header (the language or "code" in soft mono, then Copy, which shows a check for a moment),
 * the code in mono 13/20 under it, scrolling sideways. NSH draws and colours the code.
 */
/**
 * Selected text in the app's ink, as in the terminal (SPEC §11): the handles take it and the highlight is it at
 * the platform's wash (NSH 0.5.1 draws it at 33 % on Android; SPEC's 20 % is not settable).
 */
export const SELECTION = "selection:bg-foreground";

/**
 * Code in a reply's text (SPEC §11 Inline code): the mono face a step under the 17 pt body (15), so the
 * x-heights meet, on the surface chip (radius 5) that shows on the canvas in both appearances. NSH 0.5.1
 * sizes it in points for the whole reply (no `em`: a heading's or a table cell's code is 15 too) and gives
 * spans no padding (longbridge/nsh#1901, #1902).
 */
export const INLINE_CODE = "font-mono text-sub text-foreground bg-card rounded-md";

export function CodeBlock(props: { code: string; language?: string; content?: TextViewInline[] }) {
  const copied = signal(false);
  let timer: ReturnType<typeof setTimeout> | undefined;
  const copy = () => {
    void writeClipboard(props.code).then(() => {
      copied.set(true);
      clearTimeout(timer);
      timer = setTimeout(() => copied.set(false), 1500);
    }).catch(() => {});
  };
  // Its code scrolls sideways: Brain's swipe leaves a drag begun on it (kit/sideways.tsx).
  const scroller = sidewaysScroller();
  const selects = TextSelects();
  return (
    <View testID="code-block" ref={scroller} class="my-1 overflow-hidden rounded-(--radius-group) bg-card">
      <View class="h-12 flex-row items-center gap-2 pl-4 pr-1">
        <Text class="min-w-0 flex-1 select-none font-mono text-code text-muted-foreground line-clamp-1">{props.language || "code"}</Text>
        <Button testID="code-copy" accessibilityLabel={copied() ? "Copied" : "Copy"} onPress={copy} class="size-11 items-center justify-center rounded-full active:bg-accent">
          <Icon name={copied() ? "check" : "copy"} size={18} color="muted-foreground" />
        </Button>
      </View>
      <TextView document={{ blocks: [{ type: "codeBlock", code: props.code, language: props.language ?? "", ...(props.content ? { content: props.content } : {}) }] }} selectable={selects()} class={SELECTION}
        classes={{ codeBlock: "m-0 rounded-none border-0 bg-transparent p-0", codeBlockScroll: "m-0 p-0", codeBlockCode: "m-0 px-4 pb-4 pt-0" }} />
    </View>
  );
}

/** How a chat's Markdown draws its code blocks: as `CodeBlock`, a `mermaid` one as its diagram. */
export const renderCode = (block: { code: string; language?: string; content?: TextViewInline[] }) => {
  if (isMermaidLanguage(block.language)) return <MermaidBlock code={block.code} asCode={asChatCode} />;
  return <CodeBlock code={block.code} language={block.language} content={block.content} />;
};

const asChatCode = (code: string) => <CodeBlock code={code} language="mermaid" />;

/** `renderCode` for a reply that may still stream: its diagrams are drawn once it stops; an agent's card (`cards`) once its block closes; what
 * Brain asks as `ask` draws it. */
export const renderCodeWhile = (streaming: () => boolean, cards?: CardHost, ask?: (code: string) => JSX.Element | null) => (block: { code: string; language?: string; content?: TextViewInline[] }) => {
  if (isMermaidLanguage(block.language)) return <MermaidBlock code={block.code} streaming={streaming} asCode={asChatCode} />;
  const asked = ask && isAskLanguage(block.language) ? ask(block.code) : null;
  if (asked) return asked;
  if (cards && isCardLanguage(block.language)) return <CardBlock code={block.code} streaming={streaming} host={cards} asCode={(code) => <CodeBlock code={code} language={block.language} />} />;
  return <CodeBlock code={block.code} language={block.language} content={block.content} />;
};

const Mono = (props: { text: string }) => <CodeBlock code={props.text} />;

/** A file as the row titles show it: from its project down (`daemon/watcher/watcher.go`), not the whole absolute path, whose end a line cuts off. */
const shownPath = (path: string) => distinctivePath(path) ?? compactPathLabel(path);

/** An edited file (SPEC §1.7, §11 Diff card): its path in mono, then +/− in add and del; a rename shows and opens its new path. */
function FileRow(props: { file: ActivityFileRow; onFile?: (path: string) => void }) {
  const file = props.file;
  return (
    <Button testID="activity-file" accessibilityLabel={[`Open ${file.path}`, file.added !== undefined ? `${file.added} added` : "", file.removed !== undefined ? `${file.removed} removed` : ""].filter(Boolean).join(", ")}
      disabled={!props.onFile} onPress={() => props.onFile?.(file.path)} hitSlop={7} class="min-h-[30px] flex-row items-center gap-2 active:opacity-60">
      <Icon name="document-text" size={16} color="muted-foreground" />
      <Text class={`min-w-0 shrink font-mono text-caption line-clamp-1 ${props.onFile ? "text-foreground" : "text-muted-foreground"}`}>{shownPath(file.path)}</Text>
      <If when={file.added !== undefined}><Text testID="activity-file-added" class="font-mono text-caption text-add">{`+${file.added}`}</Text></If>
      <If when={file.removed !== undefined}><Text testID="activity-file-removed" class="font-mono text-caption text-del">{`−${file.removed}`}</Text></If>
    </Button>
  );
}

/** A tool row's words: what it did, then the detail, on one line that truncates. */
function ToolLine(props: { title: string; detail?: string; running?: boolean }) {
  const type = threadType();
  return (
    <Text class={`min-w-0 flex-1 ${type.tool} line-clamp-1 ${props.running ? "text-foreground" : "text-muted-foreground"}`}>
      <Text class="font-medium">{props.title}</Text>
      {props.detail ? `  ${props.detail}` : ""}
    </Text>
  );
}

/** A row's detail without the "Done" a finished call needs no word for; a failed one says Failed (one word set). */
function shownDetail(item: ActivityTimelineItem): string | undefined {
  const { mark, rest } = splitActivityStatusDetail(item.detail, item.tone);
  if (mark === "failed") return rest ? `Failed · ${rest}` : "Failed";
  return rest && rest !== item.title ? rest : undefined;
}

/** How long a step took, in the Ledger's right column: "46 ms", "1.8s", "15s", "4m 12s", "1h 3m". */
export function formatStepDuration(ms: number | undefined): string {
  if (ms === undefined) return "";
  if (ms < 1000) return `${Math.round(ms)} ms`;
  if (ms < 10_000) return `${(ms / 1000).toFixed(1)}s`;
  if (ms < 60_000) return `${Math.round(ms / 1000)}s`;
  if (ms < 3_600_000) return `${Math.floor(ms / 60_000)}m ${Math.round((ms % 60_000) / 1000)}s`;
  return `${Math.floor(ms / 3_600_000)}h ${Math.round((ms % 3_600_000) / 60_000)}m`;
}

const TABULAR: { fontVariant: ["tabular-nums"] } = { fontVariant: ["tabular-nums"] };

/** Whether a Ledger row is open: every step starts closed, a failed one too (owner 11-28); a tap turns it. */
const ledgerOpen = (expansion: Expansion, item: ActivityTimelineItem) => expansion.isOpen(stepKey(item));
/** A step's own key in the open set: a folded run carries its first step's id. */
const stepKey = (item: ActivityTimelineItem) => `step:${item.id}`;

/** The Ledger's right column: what came back (failure in del, +/− in add and del) and how long it took. */
function LedgerEnd(props: { item: () => ActivityTimelineItem }) {
  const type = threadType();
  const facts = () => props.item().ledger ?? {};
  const failed = () => props.item().tone === "failed";
  const result = () => facts().result ?? (failed() ? "failed" : "");
  const time = () => (props.item().tone === "running" ? "" : formatStepDuration(facts().durationMs));
  return (
    <Text class={`shrink-0 ${type.tool} text-muted-foreground`} style={TABULAR}>
      <If when={facts().added !== undefined || facts().removed !== undefined}>
        <Text class="text-add">{`+${facts().added ?? 0}`}</Text><Text>{" "}</Text><Text class="text-del">{`−${facts().removed ?? 0}`}</Text><Text>{time() ? " · " : ""}</Text>
      </If>
      <If when={result()}><Text class={failed() ? "font-semibold text-del" : ""}>{result()}</Text><Text>{time() ? " · " : ""}</Text></If>
      {time()}
    </Text>
  );
}

/** A long command's own fold in an opened step. */
const commandKey = (item: ActivityTimelineItem) => `command:${item.id}`;

const WORD_INK: Record<ShellWord["kind"], string> = { plain: "text-foreground", program: "font-semibold text-foreground", string: "text-add", variable: "text-warning", comment: "text-muted-foreground" };

/** The command a step ran, whole: its programs, strings, variables and comments told apart, folded when it is long. */
function Command(props: { text: string; all: () => boolean; onAll: () => void }) {
  const type = threadType();
  const folded = () => foldedCommand(props.text);
  return (
    <View testID="ledger-command">
      <Text class={`font-mono ${type.mono} text-foreground ${SELECTION}`}>
        {shellWords(props.all() ? props.text : folded() ?? props.text).map((word) => <Text class={WORD_INK[word.kind]}>{word.text}</Text>)}
      </Text>
      <If when={folded() !== null}>
        <Button testID="ledger-command-all" onPress={props.onAll} hitSlop={8} class="min-h-[28px] justify-center self-start active:opacity-60">
          <Text class={`${type.tool} font-semibold text-muted-foreground`}>{props.all() ? "Show less" : "Show the whole command"}</Text>
        </Button>
      </If>
    </View>
  );
}

/**
 * One Ledger step (owner 11-27, variant A): its icon, the agent's words or what it did to what, the target in soft
 * mono, and on the right the result and the time. Open, it shows the command and the output (a failed step's end).
 */
function LedgerStep(props: { item: () => ActivityTimelineItem; expansion: Expansion; onFile?: (path: string) => void; inRun?: boolean }) {
  const item = props.item;
  const type = threadType();
  const open = () => ledgerOpen(props.expansion, item());
  const failed = () => item().tone === "failed";
  const running = () => item().tone === "running";
  const files = () => activityFileRows(item());
  const repeats = () => item().repeats ?? [];
  const expandable = () => Boolean(item().commandText || item().body || files().length || repeats().length);
  // A phone has room for the words and not for the command beside them ("sc…"): opened, the row shows it whole.
  const target = () => (item().semanticKind === "run_command" && !wide() ? undefined : item().ledger?.target);
  const more = () => item().ledger?.more;
  return (
    <View testID="ledger-step">
      <Button testID={failed() ? "ledger-step-failed" : "ledger-step-row"} accessibilityLabel={item().accessibilityLabel ?? item().title}
        onPress={() => expandable() && props.expansion.toggle(stepKey(item()))} hitSlop={props.inRun ? 0 : 7} style={PRESS} activeStyle={PRESSED} class={`min-h-[30px] flex-row items-center gap-2 ${expandable() ? "active:opacity-60" : ""}`}>
        <Icon name={iconOf(item().icon, "construct")} color={failed() ? "del" : "faint"} size={16} />
        <Text class={`min-w-0 flex-1 ${type.tool} line-clamp-1 text-muted-foreground`}>
          {item().title}
          <If when={target()}><Text class={`font-mono ${type.mono} opacity-70`}>{`  ${target()}`}</Text></If>
          <If when={more()}><Text class="text-muted-foreground">{`  +${more()}`}</Text></If>
          <If when={repeats().length}><Text class="text-muted-foreground" style={TABULAR}>{`  ×${repeats().length}`}</Text></If>
        </Text>
        <If when={running()} else={<LedgerEnd item={item} />}><Spinner size={14} /></If>
      </Button>
      <If when={open()}>
        <View class="gap-1.5 pb-2 pl-6">
          <If when={item().commandText || item().body}>
            <View testID="ledger-output" selectable class="gap-1 rounded-xl bg-card px-3 py-2">
              <If when={item().commandText}><Command text={item().commandText ?? ""} all={() => props.expansion.isOpen(commandKey(item()))} onAll={() => props.expansion.toggle(commandKey(item()))} /></If>
              <If when={item().body}><Text class={`font-mono ${type.mono} text-muted-foreground ${SELECTION}`}>{item().body ?? ""}</Text></If>
            </View>
          </If>
          {files().map((file) => <FileRow file={file} onFile={props.onFile} />)}
          <If when={repeats().length}>
            <View testID="ledger-step-repeat-list">
              <Each of={repeats()} key={(step) => step.id}>{(step) => <LedgerStep item={step} expansion={props.expansion} onFile={props.onFile} inRun />}</Each>
            </View>
          </If>
        </View>
      </If>
    </View>
  );
}

/** The agent's reasoning inside a run: its first line, soft; open, all of it. */
function LedgerThought(props: { item: () => ActivityTimelineItem; expansion: Expansion }) {
  const type = threadType();
  const open = () => props.expansion.isOpen(stepKey(props.item()));
  const firstLine = () => (props.item().body ?? "").trim().split("\n")[0];
  return (
    <Button testID="ledger-thought" onPress={() => props.expansion.toggle(stepKey(props.item()))} style={PRESS} activeStyle={PRESSED} class="min-h-[30px] justify-center active:opacity-60">
      <If when={open()} else={<Text class={`${type.tool} italic text-muted-foreground line-clamp-1`}>{firstLine()}</Text>}>
        <TextView markdown={props.item().body ?? ""} selectable class={`text-sub text-muted-foreground ${SELECTION}`} />
      </If>
    </Button>
  );
}

/**
 * A run of calls between two messages (variant A, the Ledger): one quiet line. At work, its newest call with a spinner
 * and how many run beside it; done, "Ran 4 commands, read 1 file" with its time on the right; a failure shows as "· 1 failed" in its header (the only accent), the run closed like any
 * other (owner 11-28). Open, every step is a line under a hairline rail.
 */
function LedgerRun(props: { item: () => ActivityTimelineItem; expansion: Expansion; onFile?: (path: string) => void }) {
  const item = props.item;
  const type = threadType();
  const open = () => props.expansion.isOpen(item().id);
  const failed = () => item().ledger?.failed ?? 0;
  const running = () => item().tone === "running";
  const shown = () => (open() ? item().steps ?? [] : []);
  return (
    <View testID="ledger-run">
      <Button testID="activity" accessibilityLabel={`${item().title}${failed() ? `, ${failed()} failed` : ""}`} onPress={() => props.expansion.toggle(item().id)}
        hitSlop={7} style={PRESS} activeStyle={PRESSED} class="min-h-[30px] flex-row items-center gap-2 active:opacity-60">
        <Icon name={iconOf(item().icon, "construct")} color="muted-foreground" size={16} />
        <Text class={`min-w-0 flex-1 ${type.tool} line-clamp-1 text-muted-foreground`}>{item().title}</Text>
        <If when={item().ledger?.running}><Text testID="ledger-run-running" class={`shrink-0 ${type.tool} text-muted-foreground`} style={TABULAR}>{`${item().ledger?.running} running`}</Text></If>
        {/* Outside the line that truncates: a narrow screen cuts the summary, never the failures. */}
        <If when={failed()}><Text testID="ledger-run-failed" class={`shrink-0 ${type.tool} text-del`} style={TABULAR}>{`${failed()} failed`}</Text></If>
        <If when={running()} else={<Text class={`shrink-0 ${type.tool} text-muted-foreground`} style={TABULAR}>{formatStepDuration(item().ledger?.durationMs)}</Text>}><Spinner size={14} /></If>
        <Fold open={open} size={16} />
      </Button>
      <If when={shown().length}>
        <View class="ml-2 border-l border-border pl-3.5">
          <Each of={shown()} key={(step) => step.id}>{(step) => (
            <If when={step().activityKind === "reasoning"} else={<LedgerStep item={step} expansion={props.expansion} onFile={props.onFile} inRun />}>
              <LedgerThought item={step} expansion={props.expansion} />
            </If>
          )}</Each>
        </View>
      </If>
    </View>
  );
}

/** A tool call, a reasoning or update line, or a folded run of finished calls. */
export function ActivityRow(props: { item: () => ActivityTimelineItem; expansion: Expansion; onFile?: (path: string) => void; pictures?: { load?: PictureLoader; open: (src: string) => void } }) {
  const item = props.item;
  // The agent's finished reasoning reads as its first line, soft, like the thoughts inside a run.
  const thought = () => item().activityKind === "reasoning" && item().tone !== "running" && !item().streaming;
  return (
    <If when={!thought()} else={<View class="px-4"><LedgerThought item={item} expansion={props.expansion} /></View>}>
    <If when={item().ledger} else={<ClassicActivityRow item={item} expansion={props.expansion} onFile={props.onFile} pictures={props.pictures} />}>
      <View class="px-4">
        <If when={item().steps?.length} else={<LedgerStep item={item} expansion={props.expansion} onFile={props.onFile} />}>
          <LedgerRun item={item} expansion={props.expansion} onFile={props.onFile} />
        </If>
        <If when={toolPictures(item()).length}><View testID="tool-pictures" class="flex-row flex-wrap items-start gap-2 pb-1.5">
            {toolPictures(item()).map((src) => (
              <ChatImage frame="tool" src={src} alt={item().title} load={props.pictures?.load} onOpen={() => props.pictures?.open(src)} />
            ))}
          </View></If>
      </View>
    </If>
    </If>
  );
}

/** A row that is no tool call (the provider's Working row, a status or error line) or a call the daemon could not read (no `tool`). */
function ClassicActivityRow(props: { item: () => ActivityTimelineItem; expansion: Expansion; onFile?: (path: string) => void; pictures?: { load?: PictureLoader; open: (src: string) => void } }) {
  const item = props.item;
  const open = () => props.expansion.isOpen(item().id);
  const files = () => activityFileRows(item());
  const expandable = () => Boolean(item().commandText || item().queryText || item().body || files().length || item().steps?.length || item().statusLine);
  return (
    <View class="px-4">
      {/* A tool row: 30 tall with 44 to the finger, a 16 pt icon, what it did then where, one line, a chevron. */}
      <Button testID="activity" onPress={() => expandable() && props.expansion.toggle(item().id)} hitSlop={7} style={PRESS} activeStyle={PRESSED} class={`min-h-[30px] flex-row items-center gap-2 ${expandable() ? "active:opacity-60" : ""}`}>
        <Icon name={iconOf(item().icon, "construct")} color={toneColor(item().tone)} size={16} />
        <ToolLine title={item().title} detail={shownDetail(item())} running={item().tone === "running"} />
        <If when={expandable()}><Fold open={open} size={16} /></If>
      </Button>
      {/* The pictures the call produced, under its row whether or not it is open (SPEC §1.7). */}
      <If when={toolPictures(item()).length}><View testID="tool-pictures" class="flex-row flex-wrap items-start gap-2 pb-1.5">
          {toolPictures(item()).map((src) => (
            <ChatImage frame="tool" src={src} alt={item().title} load={props.pictures?.load} onOpen={() => props.pictures?.open(src)} />
          ))}
        </View></If>
      <If when={open()}><View class="gap-1.5 pb-2 pl-6">
          <If when={item().steps?.length}>{item().steps!.map((step) => (
            <View testID="activity-step" class="min-h-[30px] flex-row items-center gap-2">
              <Icon name={iconOf(step.icon, "construct")} color={toneColor(step.tone)} size={16} />
              <ToolLine title={step.title} detail={shownDetail(step)} />
            </View>
          ))}</If>
          <If when={item().commandText}><Mono text={item().commandText ?? ""} /></If>
          <If when={item().queryText}><TextView document={{ blocks: [{ type: "paragraph", content: [{ type: "text", text: item().queryText ?? "" }] }] }} selectable class={`text-sub ${SELECTION}`} /></If>
          <If when={item().statusLine}><Text class="text-caption text-muted-foreground">{item().statusLine}</Text></If>
          <If when={item().body}><If when={item().bodyKind === "terminal"} else={<TextView markdown={item().body ?? ""} selectable renderCodeBlock={renderCode} class={`text-sub ${SELECTION}`} />}><Mono text={item().body ?? ""} /></If></If>
          {files().map((file) => <FileRow file={file} onFile={props.onFile} />)}
        </View></If>
    </View>
  );
}

const STEP_ICON: Record<string, IconName> = { completed: "check-circle", in_progress: "time", pending: "circle" };

export function PlanRow(props: { item: () => PlanTimelineItem }) {
  return (
    <View class="mx-4 my-1 gap-1.5 rounded-xl border border-border px-3 py-2.5">
      <View class="flex-row items-center gap-2">
        <Icon name="list" size={16} />
        <Text class="text-sub font-semibold">Plan</Text>
      </View>
      <If when={props.item().explanation}><Text class="text-sub text-muted-foreground">{props.item().explanation}</Text></If>
      {props.item().steps.map((step) => (
        <View class="flex-row items-start gap-2">
          <Icon name={STEP_ICON[step.status] ?? "circle"} color={step.status === "in_progress" ? "foreground" : "muted-foreground"} size={16} />
          <Text class={step.status === "completed" ? "flex-1 text-sub text-muted-foreground line-through" : "flex-1 text-sub"}>{step.step}</Text>
        </View>
      ))}
    </View>
  );
}

/**
 * An Extensions account whose sign-in ended or is about to (an AWS profile, Slack), in Chat: what happened, and
 * Sign in, which opens Extensions on that account's own sign-in (for AWS Identity Center, a code to approve).
 */
export function PluginNoticeCard(props: { item: () => PluginNoticeTimelineItem }) {
  const it = props.item;
  const missing = signal(false);
  const signIn = async () => {
    missing.set(!(await signInFromChat(it().accountId)));
  };
  return (
    <View testID="plugin-notice" class="mx-4 my-1 gap-1.5 rounded-xl border border-border bg-card px-3 py-2.5">
      <View class="flex-row items-center gap-2">
        <Icon name="warning" color={toneColor("failed")} size={16} />
        <Text class="flex-1 text-body font-semibold" role="header">{it().title}</Text>
      </View>
      <If when={it().body}>{(body) => <View selectable><Text class={`text-sub text-muted-foreground ${SELECTION}`}>{body()}</Text></View>}</If>
      <View class="flex-row items-center gap-3">
        <Button testID="plugin-notice-sign-in" accessibilityLabel={`Sign in: ${it().title}`} onPress={() => void signIn()}
          class="self-start rounded-full border border-border px-3 py-1.5 active:bg-accent">
          <Text class="text-sub font-semibold text-primary">Sign in</Text>
        </Button>
        <If when={missing()}><Text testID="plugin-notice-missing" class="text-sub text-muted-foreground">This computer no longer has that account</Text></If>
      </View>
    </View>
  );
}

/**
 * What a Worker needs on this Mac that only the person can give (DESIGN-MAC.md §2.4, `m-perm`): the reason in one line,
 * and Not now / Open Permissions; sealed once the grant counts or the person says Not now. Open Permissions is Settings ›
 * Permissions at that grant, on the computer in use (the card is in its Brain's thread); it goes back here once the grant
 * counts. Not now's answer is the card's next state, which the thread pushes; a failed one is said under the buttons.
 */
export function GrantRequestCard(props: { item: () => GrantRequestTimelineItem }) {
  const it = props.item;
  const view = () => grantRequestView(it());
  const failed = signal("");
  const busy = signal(false);
  const press = async (button: GrantButton) => {
    const server = current();
    if (!server || untracked(busy)) return;
    if (button === "permissions") return openPermissions({ item: it().permission });
    busy.set(true);
    failed.set("");
    try {
      await grantRequestAction(server, it().id, "not_now");
    } catch (error) {
      failed.set(error instanceof Error ? error.message : String(error));
    } finally {
      busy.set(false);
    }
  };
  // The Mac's card is `m-perm`'s: the seal dot and "Allow screen recording", the reason, then Not now and Open System
  // Settings side by side, full width, at the request card's sizes. Phones keep their card.
  if (density() !== "phone") return <MacGrantCard item={it} view={view} busy={busy} failed={failed} press={press} />;
  return (
    <View testID="grant-request" accessibilityLabel={`${grantPermissionName(it().permission)}: ${it().reason}`} class="mx-4 my-1 gap-2.5 rounded-xl border border-border bg-card px-3 py-2.5">
      <View selectable><Text class={`text-body ${SELECTION}`}>{it().reason}</Text></View>
      <If when={view().sealed}>
        <StateLine testID="grant-request-sealed" tone={it().state === "granted" ? "ok" : "off"} label={view().word ?? ""} />
      </If>
      <If when={view().buttons.length > 0}>
        <View class="flex-row items-center gap-2">
          <Each of={view().buttons} key={(button) => button.id}>{(button) => (
            <Button testID={`grant-request-${button().id}`} accessibilityLabel={button().label} onPress={() => void press(button().id)}
              class={`self-start rounded-full px-3.5 py-1.5 active:opacity-70 ${button().id === "not_now" ? "border border-border" : "bg-primary"}`}>
              <Text class={`text-sub font-semibold ${button().id === "not_now" ? "text-primary" : "text-primary-foreground"}`}>{button().label}</Text>
            </Button>
          )}</Each>
        </View>
      </If>
      <If when={failed()}><Text testID="grant-request-failed" class="text-sub text-muted-foreground">{failed()}</Text></If>
    </View>
  );
}

type GrantButton = GrantRequestView["buttons"][number]["id"];

function MacGrantCard(props: { item: () => GrantRequestTimelineItem; view: () => GrantRequestView; busy: () => boolean; failed: () => string; press: (button: GrantButton) => Promise<void> | void }) {
  const it = props.item;
  const S = requestCardSize();
  const type = threadType();
  return (
    <View testID="grant-request" accessibilityLabel={`${grantPermissionName(it().permission)}: ${it().reason}`} class={`mx-4 my-1 ${S.card}`}>
      <View testID="grant-request-title" class="flex-row items-center gap-2">
        <If when={!props.view().sealed}><View class="size-1.5 rounded-full bg-seal" /></If>
        <Text class={`${type.line} font-semibold text-foreground`}>{grantTitle(it().permission)}</Text>
      </View>
      <View selectable><Text class={`${type.question} ${SELECTION}`}>{it().reason}</Text></View>
      <If when={props.view().sealed}>
        <StateLine testID="grant-request-sealed" tone={it().state === "granted" ? "ok" : "off"} label={props.view().word ?? ""} />
      </If>
      <If when={props.view().buttons.length > 0}>
        <View class="flex-row items-center gap-2">
          <Each of={props.view().buttons} key={(button) => button.id}>{(button) => (
            <Button testID={`grant-request-${button().id}`} accessibilityLabel={button().label} disabled={props.busy()} onPress={() => void props.press(button().id)}
              class={`${S.button} flex-1 items-center justify-center active:opacity-70 ${button().id === "not_now" ? "bg-accent" : "bg-seal"}`}>
              <Text class={`${S.label} font-semibold ${button().id === "not_now" ? "text-foreground" : "text-seal-foreground"}`}>{button().label}</Text>
            </Button>
          )}</Each>
        </View>
      </If>
      <If when={props.failed()}><Text testID="grant-request-failed" class={`${type.line} text-muted-foreground`}>{props.failed()}</Text></If>
    </View>
  );
}

/**
 * The head of a reply's part about one Work (Brain's line `[title](mewla://brain/work/<id>)`, core/timeline/workHeaders.ts;
 * owner 12-04: two Works' answers read as one): that Work as its tray row shows it, its tile, title, what it is doing
 * and its state, in a card that opens Work detail. A past thread's (no `onOpen`) is only read.
 */
export function WorkHeader(props: { id: string; label: string; screens?: ThreadScreens; onOpen?: (workId: string) => void; /** Where it stands, for the thread to know what is on screen. */ place?: HeaderPlaces; message?: () => string }) {
  let node: ViewRef | null = null;
  cleanup(() => node && props.place?.gone(node));
  const row = computed(() => {
    const t = tray();
    return workHeaderRow([...t.fresh, ...t.progress, ...t.stuck, ...t.waiting, ...t.parts, ...t.today, ...t.done], t.needs, props.id, props.label);
  });
  const { screen, words } = createCardScreen(() => (props.screens?.placeOf(props.message?.() ?? "", props.id) ? { work: props.id } : null), () => row().title);
  // While its agent uses a screen, the line says what it does there; asking for the person comes first.
  const said = computed((): TrayRow => (words() && !row().needs ? { ...row(), line: words() } : row()));
  return (
    <View class="mb-1 mt-3 overflow-hidden rounded-(--radius-group) bg-card">
      <Tap ref={(view) => { node = view; if (view) props.place?.header(view, untracked(() => props.message?.() ?? ""), props.id); }} testID="work-header" label={[said().title, said().line, said().end].filter(Boolean).join(", ")} disabled={!props.onOpen} onPress={() => props.onOpen?.(props.id)}
        class="min-h-[60px] flex-row items-center gap-3 px-3.5 py-2.5 active:opacity-70">
        <RowTile tile={() => row().tile} mark={() => row().mark} />
        <RowText row={said} unselectable />
        <RowEnd row={said} unselectable />
        <ScreenMark screen={screen} title={() => row().title} />
        <If when={props.onOpen}><KitIcon name="chevron-right" size={16} tone="faint" /></If>
      </Tap>
      <If when={props.screens}><ScreenPicture screen={screen} title={() => row().title} words={words} thread={props.screens!} /></If>
    </View>
  );
}

/** Where a reply's Work headers are (toldSeen.ts). */
export type HeaderPlaces = { header: (node: ViewRef, message: string, work: string) => void; gone: (node: ViewRef) => void };

/** Where a Work card leads outside the thread; none (a past thread) leaves it to read. */
export type WorkCardHandlers = {
  /** The agent that ran a Session, for the card's logo and "Agent · Done 11:20". */
  agentOf: (sessionId: string | undefined) => { kind: AgentKind; flavor: TerminalFlavor; name: string } | null;
  /** The title of a Work: its detail page. */
  onTitle: (workId: string) => void;
  /** The Workers that joined a Work, as the Session list has them now. */
  workers: (rows: readonly WorkWorkerSession[] | undefined) => WorkWorkerLine[];
  /** A Worker line: its Session. */
  onSession: (sessionId: string) => void;
  /** The quiet line: the result sheet, with the Work's Workers (one that ended opens its conversation from it). */
  onLine: (model: WorkCardModel, lines: readonly WorkWorkerLine[]) => void;
  /** A result's next step: it goes where the step names, and the card becomes its line. */
  onAction: (model: WorkCardModel, action: ResultAction) => void;
  /**
   * A new result's card is on screen while `seeing` (the thread open in front of the person): that is reading it,
   * on every app (owner 12-06). None: a thread that reads nothing by being looked at (a past one).
   */
  onSeen?: (workId: string) => void;
  /** The Works Brain told of that nobody has seen, each with the replies that did; one on screen is seen. */
  told?: () => News;
  onTold?: (seen: News) => void;
  seeing?: () => boolean;
};

/** "Agent · Done 11:20". */
function resultMeta(model: WorkCardModel, agent: string | undefined): string {
  const at = model.at ? clock().format.time(model.at, clock().zones.device) : "";
  return [workerName(agent) || undefined, [model.state, at].filter(Boolean).join(" ")].filter(Boolean).join(" · ");
}

function WorkLogo(props: { agent: { kind: AgentKind; flavor: TerminalFlavor } | null; size: number }) {
  return <If when={props.agent} else={<View class="items-center justify-center rounded-lg bg-foreground" style={{ width: props.size, height: props.size }}><KitIcon name="brain" size={props.size - 10} tone="canvas" /></View>}>{(agent) => <AgentIcon kind={agent()?.kind ?? "terminal"} flavor={agent()?.flavor} size={props.size - 8} />}</If>;
}

/** A result's next steps (SPEC §11): small ghost buttons, canvas fill, an 18 pt glyph, ink words, wrapping. */
export function ResultActions(props: { actions: readonly ResultAction[]; disabled?: boolean; onPress: (action: ResultAction) => void }) {
  return (
    <View testID="work-actions" class="flex-row flex-wrap gap-2">
      {props.actions.map((action) => {
        const { label, icon } = resultActionLabel(action);
        return (
          <Button hitSlop={{ top: 4, bottom: 4 }} testID={`work-action-${action.kind}`} accessibilityLabel={label} disabled={props.disabled} onPress={() => props.onPress(action)}
            class="h-[36px] max-w-full flex-row items-center gap-1.5 rounded-full bg-background px-3 active:opacity-70 disabled:opacity-40">
            <KitIcon name={icon} size={18} tone="ink" />
            <Text class="shrink text-sub font-semibold line-clamp-1">{label}</Text>
          </Button>
        );
      })}
    </View>
  );
}

/**
 * A page or app a Worker has open on its display (a sign-in it left for the person, after its turn too): the one tap
 * to it in Screen.
 */
export function WorkerScreenButton(props: { worker: () => string | undefined }) {
  const open = computed(() => !!displayOfWorker(agentDisplays(), props.worker()));
  return (
    <If when={open()}><Button hitSlop={{ top: 7, bottom: 7 }} testID="work-card-screen" accessibilityLabel="Open its screen" onPress={() => { const worker = props.worker(); if (worker) nav.push({ name: "screen", worker }); }}
        class="h-[30px] flex-row items-center gap-1 rounded-full bg-background px-3 active:opacity-70">
        <KitIcon name="desktop" size={16} tone="ink" />
        <Text class="text-caption font-semibold">Screen</Text>
      </Button></If>
  );
}

/**
 * A Worker of a Work on its card (SPEC §11 Work card): 44 pt, its logo, its task name, what it does, then its state as
 * a tray row ends ("● 10m", a red dot and "Needs you"), never a clock time while it works. Pushes its Session.
 */
function WorkerLine(props: { line: WorkWorkerLine; onPress: () => void }) {
  const line = props.line;
  const row = () => workDetailWorkerRow(line, elapsedNow());
  return (
    <Tap testID="work-card-worker" label={[row().title, row().line, row().end].filter(Boolean).join(", ")} disabled={!line.openable} onPress={props.onPress}
      class="min-h-[44px] flex-row items-center gap-2.5 border-t border-border px-4 py-2 active:opacity-70">
      <AgentIcon kind={line.agent} flavor={line.flavor} size={20} />
      <View class="min-w-0 flex-1">
        <Text class="text-sub line-clamp-1"><Text class="font-semibold">{row().title}</Text><Text class="text-muted-foreground">{row().line ? `  ${row().line}` : ""}</Text></Text>
      </View>
      <WorkerScreenButton worker={() => line.sessionId} />
      <RowEnd row={row} />
    </Tap>
  );
}

/**
 * The Work's state, its most urgent Worker's (SPEC §11 Work card): a red dot and "Needs you" if any Worker waits on
 * you; else "● N running"; else Queued or Waiting; never Running while something inside it needs you.
 */
function workCardState(model: WorkCardModel, lines: readonly WorkWorkerLine[]): { words: string; dot: "seal" | "ink" | null } {
  if (model.kind === "needs" || lines.some((line) => line.state === "blocked")) return { words: "Needs you", dot: "seal" };
  const running = lines.filter((line) => line.state === "running").length;
  if (running > 0) return { words: `${running} running`, dot: "ink" };
  if (model.state === "Waiting" || lines.some((line) => line.state === "waiting")) return { words: "Waiting", dot: null };
  if (lines.some((line) => line.notSent)) return { words: "Not sent", dot: null };
  if (model.state === "Running") return lines.length ? { words: "Queued", dot: null } : { words: "1 running", dot: "ink" };
  return { words: model.state, dot: null };
}

/**
 * A Work with one Session (SPEC §11 Work card): that Session's tray row inside a card, so its title is written once.
 * Needing you, its line is the ask and it ends in the red tag: Approve answers at once, Answer opens the Session.
 */
function OneSessionWork(props: { model: () => WorkCardModel; line: () => WorkWorkerLine | undefined; agent: () => ReturnType<WorkCardHandlers["agentOf"]>; handlers?: WorkCardHandlers; /** What its agent does on its screen now. */ says?: () => string; /** Its screen in this card, and the press to it from the line. */ screen: () => CardScreen | null; mark: () => JSX.Element; open: () => void }) {
  const sessionId = () => props.line()?.sessionId ?? props.model().sessionId;
  const request = () => (sessionId() ? tray().needs.find((r) => r.workerId === sessionId()) : undefined);
  const sending = signal(false);
  const missed = signal(false);
  const row = (): TrayRow => {
    const line = props.line();
    // The Work's judged progress, as its tray row draws it (§11 Progress); never a Worker's own. Named as the
    // judge wrote it in the person's language; the Session's code name and its Worker's words only before
    // (owner 2026-11-19: "看不懂这个"). A parked Work says it asks nothing until the judge says what it waits on.
    if (line) {
      const worker = workDetailWorkerRow(line, elapsedNow());
      return { ...worker, title: props.model().shownTitle || worker.title, line: props.model().shownLine || worker.line, mark: props.model().mark };
    }
    const agent = props.agent();
    return {
      key: `work:${props.model().workId}`, title: props.model().shownTitle || workerName(agent?.name) || props.model().sessionName || props.model().title, line: props.model().summary,
      end: "", tile: agent ? { kind: "agent", agent: agent.kind, flavor: agent.flavor } : { kind: "brain" }, target: { open: "work", workId: props.model().workId },
      mark: props.model().mark,
    };
  };
  const approve = async () => {
    const tap = request()?.oneTap;
    const transport = currentTransport();
    if (!tap || !transport || sending()) return;
    sending.set(true);
    missed.set(false);
    try {
      if (tap.kind === "approval") await decideApproval(transport, tap.workerId, tap.approvalId, tap.optionId);
      else await answerPrompt(transport, tap.workerId, tap.promptId, { number: tap.number });
      // A request answered and acknowledged: the one light tick (SPEC §16.3 Haptics).
      haptic.impact("light");
    } catch {
      // Its line says so in ink, in the ask's place (SPEC §16.4 Answering a request); the next press tries again.
      missed.set(true);
    } finally {
      sending.set(false);
    }
  };
  // A Worker that ended and left the list opens its conversation (openWorkerLine), as from Work detail.
  const press = () => {
    const line = props.line();
    if (line) openWorkerLine(line, (id) => props.handlers?.onSession(id));
    else if (sessionId()) props.handlers?.onSession(sessionId()!);
    else props.open();
  };
  return (
    <Tap testID="work-card-one" label={[row().title, request()?.ask ?? row().line].filter(Boolean).join(", ")} disabled={!props.handlers} onPress={press}
      class="min-h-[68px] flex-row items-center gap-3.5 overflow-hidden rounded-(--radius-group) bg-card px-4 py-3 active:opacity-70">
      <RowTile tile={() => row().tile} mark={() => row().mark} />
      <RowText row={() => { const r = request(); return r ? { ...row(), line: missed() ? `Didn't reach ${current()?.name || "your computer"}` : r.ask ?? r.title, mark: undefined } : props.says?.() ? { ...row(), line: props.says() } : row(); }} />
      <If when={props.screen()} else={<WorkerScreenButton worker={sessionId} />}>{props.mark()}</If>
      <If when={request()} else={<RowEnd row={row} />}><Button testID={request()?.oneTap ? "work-card-approve" : "work-card-answer"} disabled={sending()} hitSlop={7} style={PRESS} activeStyle={PRESSED} onPress={() => (request()?.oneTap ? void approve() : press())}
          class={`h-[30px] items-center justify-center rounded-full bg-seal px-3 active:opacity-70 ${sending() ? "" : "disabled:opacity-40"}`}>
          {/* SPEC §16.2 pattern 5 in a 30 pt pill, as the tray's: the 16 pt ring from `wait.quiet`, the pill keeps its size. */}
          <BusyLabel busy={sending()} small label={request()?.oneTap ? "Approve" : "Answer"} tone="onSeal" testID="work-card-ring">
            <Text class="text-caption font-semibold text-seal-foreground">{request()?.oneTap ? "Approve" : "Answer"}</Text>
          </BusyLabel>
        </Button></If>
    </Tap>
  );
}

/**
 * A Work that waits on Brain's question (SPEC §11 Work card, "A Work that asks"; owner 2026-11-13, shot 11): the
 * question whole, then its choices as rows that answer at once (Brain's pick tagged), then "Something else…",
 * which opens Work detail with its reply box. It stays where the Work is in the thread, never pinned at its foot;
 * the source at the top line opens Work detail, where Snooze puts it aside (the tray keeps it).
 */
function WorkQuestion(props: { work: () => BrainCurrentWork; handlers?: WorkCardHandlers }) {
  const busy = signal("");
  // What was sent and taken: its circle is checked until the Work moves on and the card goes.
  const sent = signal("");
  const failed = signal(false);
  const offline = () => connection() !== "connected";
  const workId = () => props.work().work_id;
  const list = choiceList();
  const answer = async (choice: string) => {
    const transport = currentTransport();
    if (!transport || transport.state !== "connected" || busy()) return;
    busy.set(choice);
    failed.set(false);
    try {
      await workAction(transport, workId(), "reply", { text: choice });
      sent.set(choice);
      // A request answered and acknowledged: the one light tick (SPEC §16.3 Haptics).
      haptic.impact("light");
    } catch {
      failed.set(true);
    } finally {
      busy.set("");
    }
  };
  const choices = () => props.work().choices ?? [];
  return (
    <View testID="work-asks" class="overflow-hidden rounded-(--radius-group) bg-card">
      <View class="gap-2 px-4 pb-4 pt-1">
        <View class="min-h-[44px] flex-row items-center gap-2">
          <View class="size-2 rounded-full bg-seal" />
          <Text class="text-caption font-semibold">Brain asks</Text>
          <Button testID="work-asks-source" accessibilityLabel={`Open ${brainWorkTitle(props.work().title)}`} disabled={!props.handlers} onPress={() => props.handlers?.onTitle(workId())}
            class="min-h-[44px] min-w-0 flex-1 flex-row items-center justify-end gap-1 active:opacity-70">
            <Text class="min-w-0 shrink text-caption text-muted-foreground line-clamp-1">{brainWorkTitle(props.work().title)}</Text>
            <KitIcon name="chevron-right" size={14} tone="faint" />
          </Button>
        </View>
        <View selectable><Text testID="work-asks-question" class="text-body font-semibold">{props.work().question ?? ""}</Text></View>
        <If when={failed()} else={<If when={offline()}><Text testID="work-asks-offline" class="text-sub text-muted-foreground">{`${current()?.name || "Your computer"} is offline`}</Text></If>}><Text testID="work-asks-failed" class="text-sub">{`Didn't reach ${current()?.name || "your computer"}`}</Text></If>
      </View>
      <Each of={choices()} key={(choice) => choice}>{(choice) => <WorkChoiceRow label={untracked(choice)} pick={untracked(choice) === props.work().recommended} busy={() => busy() === choice()} disabled={() => offline() || Boolean(busy()) || Boolean(sent())} sent={() => sent() === choice()} list={list} onPress={() => void answer(untracked(choice))} />}</Each>
      <ChoiceRow list={list} testID="work-asks-other" disabled={!props.handlers} onPress={() => props.handlers?.onTitle(workId())} class="min-h-[54px]">
        <Text class="min-w-0 flex-1 text-body">{choices().length ? "Something else…" : "Reply"}</Text>
        <KitIcon name="chevron-right" size={16} tone="faint" />
      </ChoiceRow>
    </View>
  );
}

/** A choice of a Work's question: a 54 pt row with a circle; Brain's pick wears the request card's tag. */
function WorkChoiceRow(props: { label: string; pick: boolean; busy: () => boolean; sent: () => boolean; disabled: () => boolean; list: ChoiceList; onPress: () => void }) {
  // Not optimistic (SPEC §16.2 pattern 8): the press, then the ring in the row's circle after `wait.quiet`; taken, a check.
  const ring = delayed(props.busy);
  return (
    <ChoiceRow list={props.list} testID={`work-asks-choice-${props.label}`} disabled={props.disabled()} busy={props.busy() || props.sent()} onPress={props.onPress} class="min-h-[54px]">
      <Text class="min-w-0 flex-1 text-body">{props.label}</Text>
      <If when={props.pick}><Text testID="work-asks-pick" class="text-caption text-muted-foreground">Brain's pick</Text></If>
      <ChoiceMark busy={ring()} selected={props.sent()} pick={props.pick} label={props.label} />
    </ChoiceRow>
  );
}

/**
 * A Work in Brain's thread (SPEC §1.2, §11 Work card and Work result card): live while it runs (its
 * title opens Work detail, its Session's line the Session); waiting on a decision, the card says so
 * and opens Work detail; back and new, the result card (the header opens the Session, a next step
 * goes to Brain); read, its quiet line, which opens the result sheet.
 */
/** A Work's card in the thread. One that asks keeps its own answers and is not held; `workCardAsks` says which. */
export const workCardAsks = (item: BrainWorkEventTimelineItem) => workCardModel(item).kind === "needs" && Boolean(item.currentWork?.question);

export function WorkCard(props: { item: () => BrainWorkEventTimelineItem; screens?: ThreadScreens; handlers?: WorkCardHandlers }) {
  const selects = TextSelects();
  // A result held: what Select text takes is its title or its line.
  const heading = selectBlock();
  const said = selectBlock();
  const model = () => workCardModel(props.item());
  const agent = () => props.handlers?.agentOf(model().sessionId) ?? null;
  // Its Sessions' lines, made once per change of the computer's Sessions or this Work and news only when they say
  // something else. Read as a function, a card made them some eight times a draw, each making every Session's row
  // model again, and every card of Brain's thread did so on every Session update: on the owner's phone (11-14,
  // v0.4.2) such a draw passed NSH's 2 s call budget (sessionRowModel under a Work card, "Error: interrupted").
  const lines = derived(() => props.handlers?.workers(props.item().currentWork?.worker_sessions) ?? [], { equals: sameWorkWorkerLines });
  const state = () => workCardState(model(), lines());
  const open = () => props.item().onPress?.();
  // Which card, as one word: made again only when it changes. `lines()` is new on every change of the
  // computer's Sessions, which drew every Work card of the thread anew when read in the branch.
  const shape = computed(() => (model().kind === "line" ? "line" : model().kind === "result" ? "result" : lines().length <= 1 && (lines().length === 1 || model().sessionId) ? "one" : "many"));
  // Brain's question on this Work: the card is the question (an open Work only; the model says when it asks).
  const asks = computed(() => (workCardAsks(props.item()) ? props.item().currentWork : undefined));
  const title = () => model().shownTitle || model().title;
  const { screen, words } = createCardScreen(() => (props.screens?.placeOf(props.item().id, model().workId) ? { work: model().workId } : null), title);
  const mark = () => <ScreenMark screen={screen} title={title} />;
  return (
    <View class={screen()?.shown && !asks() ? "overflow-hidden rounded-(--radius-group) bg-card" : ""}>
      <If when={asks()} else={<If when={shape() === "line"} else={<If when={shape() === "result"} else={<If when={shape() === "one"} else={<View testID={state().dot === "seal" ? "work-needs" : "work-card"} class="overflow-hidden rounded-(--radius-group) bg-card">
          <Tap testID="work-card-title" disabled={!props.handlers} onPress={() => props.handlers?.onTitle(model().workId)} class="min-h-[52px] flex-row items-center gap-2 px-4 active:opacity-70">
            <Text class="min-w-0 flex-1 text-body font-semibold line-clamp-1">{model().title}</Text>
            <If when={state().dot}><View class={`size-2 rounded-full ${state().dot === "seal" ? "bg-seal" : "bg-foreground"}`} /></If>
            <Text testID="work-card-state" class="text-sub text-muted-foreground">{state().words}</Text>
            {mark()}
            <KitIcon name="chevron-right" size={16} tone="faint" />
          </Tap>
          {/* Several Workers: the judge's line for the Work, then how many Workers, which Work detail lists (owner's
              phone 11-19 22:45: each Session's code name and last words read as nothing). Before the judge, the Workers. */}
          <If when={lines().length && !model().shownLine} else={<>
              <If when={model().summary}><View class="border-t border-border px-4 py-3"><Text testID="work-card-line" class="text-sub text-muted-foreground line-clamp-2">{model().summary}</Text></View></If>
              <If when={lines().length}><Tap testID="work-card-workers" onPress={() => props.handlers?.onTitle(model().workId)} class="min-h-[44px] flex-row items-center border-t border-border px-4 active:opacity-70">
                  <Text class="min-w-0 flex-1 text-sub text-muted-foreground">{`${lines().length} Workers`}</Text>
                  <KitIcon name="chevron-right" size={16} tone="faint" />
                </Tap></If>
            </>}><>
              {lines().slice(0, WORK_CARD_WORKERS).map((line) => <WorkerLine line={line} onPress={() => openWorkerLine(line, (id) => props.handlers?.onSession(id))} />)}
              <If when={lines().length > WORK_CARD_WORKERS}><Tap testID="work-card-more" onPress={() => props.handlers?.onTitle(model().workId)} class="min-h-[44px] flex-row items-center border-t border-border px-4 active:opacity-70">
                  <Text class="min-w-0 flex-1 text-sub text-muted-foreground">{`${lines().length - WORK_CARD_WORKERS} more`}</Text>
                  <KitIcon name="chevron-right" size={16} tone="faint" />
                </Tap></If>
            </></If>
        </View>}><OneSessionWork model={model} line={() => lines()[0]} agent={agent} handlers={props.handlers} says={words} mark={mark} screen={screen} open={() => props.handlers?.onTitle(model().workId)} /></If>}><View testID="work-result" class="gap-3 rounded-(--radius-group) bg-card p-4">
          <Tap testID="work-result-open" label={`Open ${model().title}`} disabled={!props.item().onPress} onPress={open} class="-my-1 min-h-[52px] flex-row items-center gap-3 active:opacity-70">
            <WorkLogo agent={agent()} size={28} />
            <View ref={heading.ref} testID={heading.testID()} class={`min-w-0 flex-1 ${heading.class()}`}>
              <Text class="text-body font-semibold line-clamp-1">{model().title}</Text>
              <Text class="text-caption text-muted-foreground line-clamp-1">{resultMeta(model(), agent()?.name)}</Text>
            </View>
            {mark()}
            <View testID="work-unread" class="size-2 rounded-full bg-foreground" />
            <KitIcon name="chevron-right" size={18} tone="faint" />
          </Tap>
          <If when={model().summary}><View ref={said.ref} testID={said.testID()} class={said.class()} selectable={selects()}><Text class={`text-sub ${SELECTION}`}>{model().summary}</Text></View></If>
          <If when={model().actions.length}><ResultActions actions={model().actions} disabled={!props.handlers} onPress={(action) => props.handlers?.onAction(model(), action)} /></If>
        </View></If>}><Tap testID="work-line" label={`${model().title}, ${model().state}`} disabled={!props.handlers} onPress={() => props.handlers?.onLine(model(), lines())}
          class="min-h-[44px] flex-row items-center gap-2.5 active:opacity-70">
          <WorkLogo agent={agent()} size={20} />
          <Text class="min-w-0 flex-1 text-sub text-muted-foreground line-clamp-1"><Text class="font-semibold text-foreground">{model().title}</Text>{model().summary ? ` · ${oneLine(model().summary)}` : ""}</Text>
          {mark()}
          <KitIcon name="check" size={18} tone="soft" />
        </Tap></If>}>{(work) => <WorkQuestion work={work} handlers={props.handlers} />}</If>
      <If when={props.screens && !asks()}><ScreenPicture screen={screen} title={title} words={words} thread={props.screens!} /></If>
    </View>
  );
}
