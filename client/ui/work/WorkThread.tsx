import { signal, Text, untracked, View, type Signal } from "nsh";
import { Button, TextView } from "nsh/base";
import { briefLine, workThreadRows, type WorkThreadItem, type WorkThreadRow } from "../../core/work/thread";
import type { AgentKind } from "../../core/sessions/workerPresentation";
import type { TerminalFlavor } from "../../core/sessions/terminalFlavor";
import { clock } from "../calendar/clock";
import { AgentIcon } from "../icons/AgentIcon";
import { Icon, type IconName } from "../kit/Icon";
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
}

/** A Worker running now, at the thread's foot. */
export type LiveWorker = { sessionId: string; name: string; line: string; end: string; kind: AgentKind; flavor?: TerminalFlavor };

const LINE = 21;

/** "14:05", the time of an item on its day. */
function itemTime(at: string): string {
  const ms = Date.parse(at);
  if (!Number.isFinite(ms)) return "";
  const c = clock();
  return c.format.time(ms, c.zones.device);
}

function dayKey(at: string): string {
  const ms = Date.parse(at);
  if (!Number.isFinite(ms)) return "";
  const c = clock();
  return c.zones.dateKey(ms, c.zones.device);
}

/** Today, Yesterday, else "Dec 6". */
function dayLabel(at: string): string {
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

function MoreButton(props: { id: string; opened: Opened; testID?: string }) {
  return (
    <Button testID={props.testID ?? "work-thread-more"} accessibilityLabel={props.opened.isOpen(props.id) ? "Less" : "More"} onPress={() => props.opened.toggle(props.id)} class="min-h-[32px] justify-center self-start active:opacity-60">
      <Text class="text-caption font-semibold text-muted-foreground">{props.opened.isOpen(props.id) ? "Less" : "More"}</Text>
    </Button>
  );
}

/** Plain words folded to `lines`, More under them when there is more. */
function FoldedText(props: { id: string; text: string; lines: number; opened: Opened; class?: string; more?: boolean }) {
  const fold = createFold(props.lines);
  const folded = () => fold.folds() && !props.opened.isOpen(props.id);
  return (
    <View>
      <View selectable class="overflow-hidden" style={{ maxHeight: folded() ? fold.max : undefined }}>
        <Text onLayout={({ bounds }) => fold.measure(bounds.size.height)} class={`shrink-0 text-sub leading-[21px] ${props.class ?? ""} ${SELECTION}`}>{props.text}</Text>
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

function PersonItem(props: { item: WorkThreadItem; opened: Opened }) {
  return (
    <View testID="work-thread-person" class="my-2 max-w-[84%] items-end gap-1 self-end">
      <View class="rounded-(--radius-bubble) bg-card px-3.5 py-2">
        <FoldedText id={props.item.id} text={props.item.text ?? ""} lines={8} opened={props.opened} />
      </View>
      <Text class="text-[12px] leading-[16px] text-muted-foreground">{itemTime(props.item.at)}</Text>
    </View>
  );
}

function BrainItem(props: { item: WorkThreadItem; opened: Opened; handlers: WorkThreadHandlers }) {
  const fold = createFold(4);
  const folded = () => fold.folds() && !props.opened.isOpen(props.item.id);
  return (
    <View testID="work-thread-brain" class="my-2.5 flex-row gap-2.5">
      <BrainMark />
      <View class="min-w-0 flex-1">
        <Who name="Brain" at={props.item.at} />
        <View selectable class="overflow-hidden" style={{ maxHeight: folded() ? fold.max : undefined }}>
          <View class="shrink-0" onLayout={({ bounds }) => fold.measure(bounds.size.height)}>
            <TextView markdown={props.handlers.linkify(props.item.text ?? "")} selectable class={`text-sub leading-[21px] ${SELECTION}`}
              onLinkPress={(event) => props.handlers.openLink(event.url)} />
          </View>
        </View>
        <If when={fold.folds()}><MoreButton id={props.item.id} opened={props.opened} /></If>
      </View>
    </View>
  );
}

function DispatchItem(props: { item: WorkThreadItem; opened: Opened }) {
  const whole = () => props.opened.isOpen(props.item.id);
  const line = () => briefLine(props.item.text);
  return (
    <View testID="work-thread-dispatch" class="my-2.5 flex-row gap-2.5">
      <BrainMark />
      <View class="min-w-0 flex-1">
        <Who name={props.item.name ? `Sent ${props.item.name}` : "Brief"} at={props.item.at} />
        <If when={line()}><Button testID="work-brief-toggle" accessibilityLabel={whole() ? "Fold the brief" : "Show the whole brief"} onPress={() => props.opened.toggle(props.item.id)} class="active:opacity-70">
            <If when={whole()} else={<Text testID="work-brief" class="text-sub leading-[21px] text-muted-foreground line-clamp-1">{line()}</Text>}>
              <View selectable><Text testID="work-brief" class={`text-sub leading-[21px] text-muted-foreground ${SELECTION}`}>{props.item.text ?? ""}</Text></View>
            </If>
          </Button></If>
      </View>
    </View>
  );
}

function WorkerItem(props: { item: WorkThreadItem; opened: Opened; handlers: WorkThreadHandlers }) {
  const agent = () => props.handlers.agentOf(props.item.session_id);
  const fold = createFold(3);
  const folded = () => fold.folds() && !props.opened.isOpen(props.item.id);
  const state = () => [RESULT_WORD[props.item.state ?? ""] ?? "", itemTime(props.item.at)].filter(Boolean).join(" ");
  return (
    <View testID="work-thread-worker" class="my-2.5 rounded-[18px] bg-card px-3.5 py-2.5">
      <View class="flex-row items-center gap-2">
        <If when={props.item.name === "Calendar" && !props.item.session_id} else={<AgentIcon kind={agent()?.kind ?? "claude"} flavor={agent()?.flavor} size={18} slot={20} />}><Icon name="calendar" size={18} tone="ink" /></If>
        <Text class="min-w-0 flex-1 text-[14px] font-semibold leading-[18px] line-clamp-1">{props.item.name || "Worker"}</Text>
        <View class="flex-row items-center gap-1">
          <If when={props.item.state === "needs_input"}><View class="size-2 rounded-full bg-seal" /></If>
          <Text class="text-caption text-muted-foreground">{state()}</Text>
        </View>
      </View>
      <View selectable class="mt-1 overflow-hidden" style={{ maxHeight: folded() ? fold.max : undefined }}>
        <Text onLayout={({ bounds }) => fold.measure(bounds.size.height)} class={`shrink-0 text-sub leading-[21px] ${SELECTION}`}>{props.item.text ?? ""}</Text>
      </View>
      <View class="mt-1 flex-row items-center justify-between">
        <If when={fold.folds()} else={<View />}><MoreButton id={props.item.id} opened={props.opened} /></If>
        <If when={props.item.session_id}><Button testID="work-thread-session" accessibilityLabel={`Open ${props.item.name || "the Worker"}'s Session`} onPress={() => props.handlers.openSession(props.item.session_id!)}
            class="min-h-[32px] flex-row items-center gap-0.5 active:opacity-60">
            <Text class="text-caption font-semibold text-muted-foreground">Session</Text>
            <Icon name="chevron-right" size={16} tone="soft" />
          </Button></If>
      </View>
    </View>
  );
}

function QuestionItem(props: { item: WorkThreadItem; opened: Opened }) {
  return (
    <View testID="work-thread-question">
      <View class="my-2.5 flex-row gap-2.5">
        <BrainMark />
        <View class="min-w-0 flex-1">
          <Who name="Brain" at={props.item.at} prefix="asked" />
          <FoldedText id={props.item.id} text={props.item.text ?? ""} lines={3} opened={props.opened} class="font-semibold" />
        </View>
      </View>
      <If when={props.item.answer}><View class="my-2 max-w-[84%] items-end gap-1 self-end">
          <View testID="work-thread-answer" class="flex-row items-center gap-1.5 rounded-(--radius-bubble) bg-card px-3.5 py-2">
            <Icon name="check" size={15} tone="ink" />
            <Text class="text-sub leading-[21px]">{props.item.answer!}</Text>
          </View>
          <Text class="text-[12px] leading-[16px] text-muted-foreground">{itemTime(props.item.at)}</Text>
        </View></If>
    </View>
  );
}

function SystemItem(props: { item: WorkThreadItem }) {
  const line = () => systemLine(props.item);
  return (
    <View testID="work-thread-system" class="mx-2 my-3 flex-row items-center justify-center gap-1.5">
      <If when={line().icon}><Icon name={line().icon!} size={15} tone="soft" /></If>
      <Text class="shrink text-caption text-muted-foreground line-clamp-2">{line().text}</Text>
    </View>
  );
}

function Pill(props: { testID: string; label: string; open: boolean; onPress: () => void }) {
  return (
    <View class="my-2.5 items-center">
      <Button testID={props.testID} accessibilityLabel={props.label} onPress={props.onPress} class="h-[30px] flex-row items-center gap-1 rounded-full border border-border px-3 active:opacity-60">
        <Text class="text-caption font-semibold text-muted-foreground">{props.label}</Text>
        <Icon name={props.open ? "chevron-up" : "chevron-down"} size={14} tone="soft" />
      </Button>
    </View>
  );
}

function UpdatesItem(props: { item: WorkThreadItem; opened: Opened }) {
  const lines = () => props.item.lines ?? [];
  const label = () => (lines().length === 1 ? "1 update" : `${lines().length} updates`);
  return (
    <View>
      <Pill testID="work-thread-updates" label={label()} open={props.opened.isOpen(props.item.id)} onPress={() => props.opened.toggle(props.item.id)} />
      <If when={props.opened.isOpen(props.item.id)}><View testID="work-so-far" selectable class="mb-2.5 rounded-[14px] bg-card px-3 py-2">
          {lines().map((line) => (
            <View testID="work-so-far-item" class="flex-row gap-2.5 py-0.5">
              <Text class="w-[40px] text-caption text-muted-foreground">{itemTime(line.at)}</Text>
              <Text class={`min-w-0 flex-1 text-caption ${SELECTION}`}>{line.text}</Text>
            </View>
          ))}
        </View></If>
    </View>
  );
}

function LiveItem(props: { worker: LiveWorker; onOpen: (sessionId: string) => void }) {
  return (
    <Button testID="work-thread-live" accessibilityLabel={`${props.worker.name}, ${props.worker.line}`} onPress={() => props.onOpen(props.worker.sessionId)} class="my-2.5 flex-row items-center gap-2.5 active:opacity-70">
      <AgentIcon kind={props.worker.kind} flavor={props.worker.flavor} size={20} slot={26} />
      <View class="min-w-0 flex-1">
        <Text class="text-caption font-semibold line-clamp-1">{props.worker.name}</Text>
        <View class="flex-row items-center gap-1.5">
          <Text class="shrink text-sub leading-[21px] text-muted-foreground line-clamp-1">{[props.worker.line, props.worker.end].filter(Boolean).join(" · ")}</Text>
          <View class="flex-row gap-[3px]">{[0, 1, 2].map(() => <View class="size-[5px] rounded-full bg-faint" />)}</View>
        </View>
      </View>
    </Button>
  );
}

function Row(props: { row: WorkThreadRow; opened: Opened; handlers: WorkThreadHandlers }) {
  const row = props.row;
  if (row.type === "day") return <View testID="work-thread-day" class="mb-2 mt-4 items-center"><Text class="text-[12px] font-semibold leading-[16px] text-muted-foreground">{dayLabel(row.at)}</Text></View>;
  const item = row.item;
  switch (item.kind) {
    case "person":
      return <PersonItem item={item} opened={props.opened} />;
    case "brain":
      return <BrainItem item={item} opened={props.opened} handlers={props.handlers} />;
    case "dispatch":
      return <DispatchItem item={item} opened={props.opened} />;
    case "worker":
      return <WorkerItem item={item} opened={props.opened} handlers={props.handlers} />;
    case "question":
      return <QuestionItem item={item} opened={props.opened} />;
    case "system":
      return <SystemItem item={item} />;
    case "updates":
      return <UpdatesItem item={item} opened={props.opened} />;
  }
}

/** How many of the newest items a page opens with; the rest wait behind "N earlier". */
export const THREAD_SHOWN = 12;

/**
 * The Work as one thread (owner 12-08, design A): what you asked, what Brain sent and to whom, what each Worker
 * reported, what Brain asked and you answered, Brain's replies about it, and its state changes as quiet lines;
 * routine progress folds into "N updates". The newest items show; older ones wait behind "N earlier".
 */
export function WorkThread(props: { items: () => WorkThreadItem[]; live: () => LiveWorker[]; opened: Opened; handlers: WorkThreadHandlers; allShown: Signal<boolean> }) {
  const laid = () => workThreadRows(props.items(), dayKey, props.allShown() ? undefined : THREAD_SHOWN);
  return (
    <View testID="work-thread" class="mt-4">
      <If when={laid().earlier}><Pill testID="work-thread-earlier" label={`${laid().earlier} earlier`} open={false} onPress={() => props.allShown.set(true)} /></If>
      {laid().rows.map((row) => <Row row={row} opened={props.opened} handlers={props.handlers} />)}
      {props.live().map((worker) => <LiveItem worker={worker} onOpen={props.handlers.openSession} />)}
    </View>
  );
}
