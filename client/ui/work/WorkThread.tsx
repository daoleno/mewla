import { signal, Text, untracked, View, type Signal } from "nsh";
import { Button, TextView } from "nsh/base";
import { briefLine, workThreadRows, type WorkThreadItem, type WorkThreadRow } from "../../core/work/thread";
import type { AgentKind } from "../../core/sessions/workerPresentation";
import type { TerminalFlavor } from "../../core/sessions/terminalFlavor";
import { clock } from "../calendar/clock";
import { AgentIcon } from "../icons/AgentIcon";
import { Icon, type IconName } from "../kit/Icon";
import { LinkedText, type TextLinks } from "../chat/LinkedText";
import { SELECTION } from "../chat/TimelineRows";

/** What the thread needs from its page. */
export interface WorkThreadHandlers {
  /** A Worker's Session (an ended one opens its conversation, read only). */
  openSession(sessionId: string): void;
  /** A link pressed in Brain's words. */
  openLink(url: string): void;
  /** Brain's Markdown with the files it names as links (chat/chatFileLinks.ts). */
  linkify(body: string): string;
  /** The agent a Worker ran, for its mark. */
  agentOf(sessionId: string | undefined): { kind: AgentKind; flavor?: TerminalFlavor } | undefined;
  /** Whether a Worker's Session has something to show (absent: every one does); one that has not gets no Session link. */
  canOpen?(sessionId: string): boolean;
}

const LINE = 21;

/** "14:05", the time of an item on its day. */
export function itemTime(at: string): string {
  const ms = Date.parse(at);
  if (!Number.isFinite(ms)) return "";
  const c = clock();
  return c.format.time(ms, c.zones.device);
}

export function dayKey(at: string): string {
  const ms = Date.parse(at);
  if (!Number.isFinite(ms)) return "";
  const c = clock();
  return c.zones.dateKey(ms, c.zones.device);
}

/** Today, Yesterday, else "Dec 6". */
export function dayLabel(at: string): string {
  const ms = Date.parse(at);
  const c = clock();
  const zone = c.zones.device;
  const key = c.zones.dateKey(ms, zone);
  if (key === c.zones.dateKey(c.now, zone)) return "Today";
  if (key === c.zones.dateKey(c.now - 86_400_000, zone)) return "Yesterday";
  return c.format.shortDate(ms, zone);
}

const RESULT_WORD: Record<string, string> = { done: "Done", failed: "Failed", needs_input: "Needs input", uncertain: "Unclear" };

/** A system line's icon and words. */
function systemLine(item: WorkThreadItem): { icon: IconName | null; text: string } {
  switch (item.state) {
    case "stopped":
      return { icon: "stop", text: [`${item.name || "Worker"} stopped`, item.text].filter(Boolean).join(" · ") };
    case "snoozed":
      return { icon: "time", text: `Snoozed · ${itemTime(item.at)}` };
    case "done":
      return { icon: "check", text: `Done · ${itemTime(item.at)}` };
    case "cancelled":
      return { icon: "close", text: `Cancelled · ${itemTime(item.at)}` };
    default:
      return { icon: "check", text: `Closed · ${itemTime(item.at)}` };
  }
}

/**
 * A text cut to `lines` until opened: it measures itself whole under a box that clips it, so More shows only when
 * there is more.
 */
function createFold(lines: number) {
  const height = signal(0);
  const max = lines * LINE;
  return {
    max,
    measure: (h: number) => height.set(h),
    folds: () => height() > max + 2,
  };
}

/** The ids opened on this page (a fold, a brief, the updates): kept while the page lives, across refreshes. */
export function createOpened() {
  const opened = signal<ReadonlySet<string>>(new Set());
  return {
    isOpen: (id: string) => opened().has(id),
    toggle: (id: string) => {
      const next = new Set(untracked(opened));
      if (!next.delete(id)) next.add(id);
      opened.set(next);
    },
  };
}
export type Opened = ReturnType<typeof createOpened>;

function MoreButton(props: { id: string; opened: Opened; testID?: string; words?: [string, string] }) {
  const word = () => (props.opened.isOpen(props.id) ? props.words?.[1] ?? "Less" : props.words?.[0] ?? "More");
  return (
    <Button testID={props.testID ?? "work-thread-more"} accessibilityLabel={word()} onPress={() => props.opened.toggle(props.id)} hitSlop={{ top: 6, bottom: 6 }} class="min-h-[32px] justify-center self-start active:opacity-60">
      <Text class="text-caption font-semibold text-muted-foreground">{word()}</Text>
    </Button>
  );
}

/** Plain words folded to `lines`, More under them when there is more. */
export function FoldedText(props: { id: string; text: string; lines: number; opened: Opened; class?: string; more?: boolean; links?: TextLinks }) {
  const fold = createFold(props.lines);
  const folded = () => fold.folds() && !props.opened.isOpen(props.id);
  return (
    <View>
      <View selectable class="overflow-hidden" style={{ maxHeight: folded() ? fold.max : undefined }}>
        <If when={props.links} else={<Text onLayout={({ bounds }) => fold.measure(bounds.size.height)} class={`shrink-0 text-sub ${props.class ?? ""} ${SELECTION}`}>{props.text}</Text>}>
          {(links) => <View class="shrink-0" onLayout={({ bounds }) => fold.measure(bounds.size.height)}><LinkedText text={props.text} links={links()} class={`text-sub ${props.class ?? ""}`} /></View>}
        </If>
      </View>
      <If when={props.more !== false && fold.folds()}><MoreButton id={props.id} opened={props.opened} /></If>
    </View>
  );
}

function BrainMark(props: { size?: number }) {
  return <View class="items-center justify-center rounded-full bg-card" style={{ width: props.size ?? 26, height: props.size ?? 26 }}><Icon name="brain" size={16} tone="ink" /></View>;
}

function Who(props: { name: string; at: string; prefix?: string }) {
  return (
    <View class="mb-0.5 flex-row items-baseline gap-1.5">
      <Text class="text-caption font-semibold">{props.name}</Text>
      <Text class="text-caption text-muted-foreground">{props.prefix ? `${props.prefix} · ${itemTime(props.at)}` : itemTime(props.at)}</Text>
    </View>
  );
}

function PersonItem(props: { item: WorkThreadItem; opened: Opened; handlers: WorkThreadHandlers }) {
  return (
    <View testID="work-thread-person" class="my-2 max-w-[84%] items-end gap-1 self-end">
      <View class="rounded-(--radius-bubble) bg-card px-3.5 py-2">
        <FoldedText id={props.item.id} text={props.item.text ?? ""} lines={8} opened={props.opened} links={props.handlers} />
      </View>
      <Text class="text-caption text-muted-foreground">{itemTime(props.item.at)}</Text>
    </View>
  );
}

function BrainItem(props: { item: WorkThreadItem; follows?: boolean; opened: Opened; handlers: WorkThreadHandlers }) {
  const fold = createFold(4);
  const folded = () => fold.folds() && !props.opened.isOpen(props.item.id);
  return (
    <View testID="work-thread-brain" class={`flex-row gap-2.5 ${props.follows ? "mb-2.5 mt-1" : "my-2.5"}`}>
      <If when={!props.follows} else={<View style={{ width: 26 }} />}><BrainMark /></If>
      <View class="min-w-0 flex-1">
        <If when={!props.follows}><Who name="Brain" at={props.item.at} /></If>
        <View selectable class="overflow-hidden" style={{ maxHeight: folded() ? fold.max : undefined }}>
          <View class="shrink-0" onLayout={({ bounds }) => fold.measure(bounds.size.height)}>
            <TextView markdown={props.handlers.linkify(props.item.text ?? "")} selectable class={`text-sub ${SELECTION}`}
              onLinkPress={(event) => props.handlers.openLink(event.url)} />
          </View>
        </View>
        <If when={fold.folds()}><MoreButton id={props.item.id} opened={props.opened} /></If>
      </View>
    </View>
  );
}

/** A quiet line's frame: a small glyph, grey words on one line, the time at the end. */
function QuietLine(props: { testID: string; icon: IconName; text: string; at?: string; label?: string; open?: boolean; onPress?: () => void; textTestID?: string }) {
  const body = () => (
    <>
      <Icon name={props.icon} size={15} tone="soft" />
      <Text testID={props.textTestID} class="min-w-0 flex-1 text-caption text-muted-foreground line-clamp-1">{props.text}</Text>
      <If when={props.open !== undefined}><Icon name={props.open ? "chevron-up" : "chevron-down"} size={14} tone="soft" /></If>
      <If when={props.at}><Text class="text-caption text-faint">{itemTime(props.at!)}</Text></If>
    </>
  );
  return (
    <If when={props.onPress} else={<View testID={props.testID} class="min-h-[32px] flex-row items-center gap-2">{body()}</View>}>
      <Button testID={props.testID} accessibilityLabel={props.label ?? props.text} onPress={props.onPress!} hitSlop={{ top: 6, bottom: 6 }} class="min-h-[32px] flex-row items-center gap-2 active:opacity-60">{body()}</Button>
    </If>
  );
}

/** What a quiet item says on its line. */
function quietText(item: WorkThreadItem): string {
  if (item.kind === "dispatch") return [item.name ? `Sent ${item.name}` : "Brief", briefLine(item.text)].filter(Boolean).join(": ");
  if (item.kind === "updates") return item.lines?.[item.lines.length - 1]?.text ?? "";
  return systemLine(item).text;
}

/** Brain's brief to a Worker: one quiet line; a tap opens the whole brief under it. */
function DispatchItem(props: { item: WorkThreadItem; opened: Opened; handlers: WorkThreadHandlers }) {
  const whole = () => props.opened.isOpen(props.item.id);
  return (
    <View testID="work-thread-dispatch" class="my-1">
      <QuietLine testID="work-brief-toggle" textTestID={whole() ? undefined : "work-brief"} icon="paper-plane" text={quietText(props.item)} at={props.item.at} open={whole()}
        label={whole() ? "Fold the brief" : "Show the whole brief"} onPress={() => props.opened.toggle(props.item.id)} />
      <If when={whole()}><View selectable class="mb-1.5 ml-6 rounded-(--radius-control) bg-card px-3 py-2">
          <LinkedText testID="work-brief" text={props.item.text ?? ""} links={props.handlers} class="text-caption" />
        </View></If>
    </View>
  );
}

/** A Worker's result or what it needs: a card with its mark, four lines until opened, its Session one tap away. */
export function WorkerItem(props: { item: WorkThreadItem; opened: Opened; handlers: WorkThreadHandlers; more?: [string, string]; words?: Record<string, string>; testID?: string }) {
  const agent = () => props.handlers.agentOf(props.item.session_id);
  const fold = createFold(4);
  const folded = () => fold.folds() && !props.opened.isOpen(props.item.id);
  const state = () => [(props.words ?? RESULT_WORD)[props.item.state ?? ""] ?? "", itemTime(props.item.at)].filter(Boolean).join(" ");
  const session = () => props.item.session_id && (props.handlers.canOpen?.(props.item.session_id) ?? true) ? props.item.session_id : undefined;
  return (
    <View testID={props.testID ?? "work-thread-worker"} class="my-2.5 rounded-(--radius-menu) bg-card px-3.5 py-2.5">
      <View class="flex-row items-center gap-2">
        <If when={props.item.name === "Calendar" && !props.item.session_id} else={<AgentIcon kind={agent()?.kind ?? "claude"} flavor={agent()?.flavor} size={18} slot={20} />}><Icon name="calendar" size={18} tone="ink" /></If>
        <Text class="min-w-0 flex-1 text-sub font-semibold line-clamp-1">{props.item.name || "Worker"}</Text>
        <View class="flex-row items-center gap-1">
          <If when={props.item.state === "needs_input"}><View class="size-2 rounded-full bg-seal" /></If>
          <Text class="text-caption text-muted-foreground">{state()}</Text>
        </View>
      </View>
      <View selectable class="mt-1 overflow-hidden" style={{ maxHeight: folded() ? fold.max : undefined }}>
        <View class="shrink-0" onLayout={({ bounds }) => fold.measure(bounds.size.height)}><LinkedText text={props.item.text ?? ""} links={props.handlers} class="text-sub" /></View>
      </View>
      <View class="mt-1 flex-row items-center justify-between">
        <If when={fold.folds()} else={<View />}><MoreButton id={props.item.id} opened={props.opened} words={props.more} /></If>
        <If when={session()}><Button testID="work-thread-session" accessibilityLabel={`Open ${props.item.name || "the Worker"}'s Session`} onPress={() => props.handlers.openSession(session()!)} hitSlop={{ top: 6, bottom: 6 }}
            class="min-h-[32px] flex-row items-center gap-0.5 active:opacity-60">
            <Text class="text-caption font-semibold text-muted-foreground">Session</Text>
            <Icon name="chevron-right" size={16} tone="soft" />
          </Button></If>
      </View>
    </View>
  );
}

function QuestionItem(props: { item: WorkThreadItem; opened: Opened; handlers: WorkThreadHandlers }) {
  return (
    <View testID="work-thread-question">
      <View class="my-2.5 flex-row gap-2.5">
        <BrainMark />
        <View class="min-w-0 flex-1">
          <Who name="Brain" at={props.item.at} prefix="asked" />
          <FoldedText id={props.item.id} text={props.item.text ?? ""} lines={3} opened={props.opened} class="font-semibold" links={props.handlers} />
        </View>
      </View>
      <If when={props.item.answer}><View class="my-2 max-w-[84%] items-end gap-1 self-end">
          <View testID="work-thread-answer" class="flex-row items-center gap-1.5 rounded-(--radius-bubble) bg-card px-3.5 py-2">
            <Icon name="check" size={15} tone="ink" />
            <Text class="text-sub">{props.item.answer!}</Text>
          </View>
          <Text class="text-caption text-muted-foreground">{itemTime(props.item.at)}</Text>
        </View></If>
    </View>
  );
}

const SYSTEM_ICON: Record<string, IconName> = { stopped: "stop", snoozed: "time", cancelled: "close" };

function SystemItem(props: { item: WorkThreadItem }) {
  return <View class="my-1"><QuietLine testID="work-thread-system" icon={SYSTEM_ICON[props.item.state ?? ""] ?? "check"} text={systemLine(props.item).text} /></View>;
}

/** The lines a folded run holds, oldest first: each with its time. */
function SoFar(props: { lines: { at: string; text: string }[]; handlers: WorkThreadHandlers }) {
  return (
    <View testID="work-so-far" selectable class="mb-1.5 ml-6 gap-0.5 rounded-(--radius-control) bg-card px-3 py-2">
      {props.lines.map((line) => (
        <View testID="work-so-far-item" class="flex-row gap-2.5 py-0.5">
          <Text class="w-[40px] text-caption text-muted-foreground">{itemTime(line.at)}</Text>
          <View class="min-w-0 flex-1"><LinkedText text={line.text} links={props.handlers} class="text-caption" /></View>
        </View>
      ))}
    </View>
  );
}

const updatesWord = (n: number) => (n === 1 ? "1 update" : `${n} updates`);

/** Progress pings on their own: one is its own line; several are "N updates", open to read. */
function UpdatesItem(props: { item: WorkThreadItem; opened: Opened; handlers: WorkThreadHandlers }) {
  const lines = () => props.item.lines ?? [];
  return (
    <View class="my-1">
      <If when={lines().length > 1} else={<QuietLine testID="work-thread-update" icon="pulse" text={lines()[0]?.text ?? ""} at={lines()[0]?.at} />}>
        <QuietLine testID="work-thread-updates" icon="pulse" text={updatesWord(lines().length)} at={lines()[lines().length - 1]?.at} open={props.opened.isOpen(props.item.id)} onPress={() => props.opened.toggle(props.item.id)} />
        <If when={props.opened.isOpen(props.item.id)}><SoFar lines={lines()} handlers={props.handlers} /></If>
      </If>
    </View>
  );
}

/** Quiet items in a row (briefs sent, pings, state changes): one "N updates" line, open to read each. */
function QuietRun(props: { id: string; items: WorkThreadItem[]; count: number; opened: Opened; handlers: WorkThreadHandlers }) {
  const lines = () => props.items.flatMap((item) => (item.kind === "updates" ? item.lines ?? [] : [{ at: item.at, text: quietText(item) }]));
  const last = () => props.items[props.items.length - 1]!;
  return (
    <View class="my-1">
      <QuietLine testID="work-thread-updates" icon="pulse" text={updatesWord(props.count)} at={last().kind === "updates" ? last().lines?.[last().lines!.length - 1]?.at : last().at}
        open={props.opened.isOpen(props.id)} onPress={() => props.opened.toggle(props.id)} />
      <If when={props.opened.isOpen(props.id)}><SoFar lines={lines()} handlers={props.handlers} /></If>
    </View>
  );
}

function Row(props: { row: WorkThreadRow; opened: Opened; handlers: WorkThreadHandlers }) {
  const row = props.row;
  if (row.type === "day") return <View testID="work-thread-day" class="mb-2 mt-4 items-center"><Text class="text-caption font-semibold text-muted-foreground">{dayLabel(row.at)}</Text></View>;
  if (row.type === "quiet") return <QuietRun id={row.id} items={row.items} count={row.count} opened={props.opened} handlers={props.handlers} />;
  const item = row.item;
  switch (item.kind) {
    case "person":
      return <PersonItem item={item} opened={props.opened} handlers={props.handlers} />;
    case "brain":
      return <BrainItem item={item} follows={row.follows} opened={props.opened} handlers={props.handlers} />;
    case "dispatch":
      return <DispatchItem item={item} opened={props.opened} handlers={props.handlers} />;
    case "worker":
      return <WorkerItem item={item} opened={props.opened} handlers={props.handlers} />;
    case "question":
      return <QuestionItem item={item} opened={props.opened} handlers={props.handlers} />;
    case "system":
      return <SystemItem item={item} />;
    case "updates":
      return <UpdatesItem item={item} opened={props.opened} handlers={props.handlers} />;
  }
}

/** How many of the newest lines a page opens with; the rest wait behind "N earlier". */
export const THREAD_SHOWN = 8;

/**
 * The Work as one thread, oldest first, as a chat reads (owner 12-08 redo): what you asked and Brain's words as
 * chat; each Worker's result a card with its mark; briefs, progress pings and state changes quiet grey lines, a run
 * of them one "N updates". `hide` is the result the page's top already shows.
 */
export function WorkThread(props: { items: () => WorkThreadItem[]; hide?: () => string | undefined; opened: Opened; handlers: WorkThreadHandlers; allShown: Signal<boolean> }) {
  const laid = () => workThreadRows(props.items(), dayKey, { shown: props.allShown() ? undefined : THREAD_SHOWN, hide: props.hide?.() });
  return (
    <View testID="work-thread" class="mt-5">
      <If when={laid().earlier}><View class="my-1"><QuietLine testID="work-thread-earlier" icon="chevron-up" text={`${laid().earlier} earlier`} onPress={() => props.allShown.set(true)} /></View></If>
      {laid().rows.map((row) => <Row row={row} opened={props.opened} handlers={props.handlers} />)}
    </View>
  );
}
