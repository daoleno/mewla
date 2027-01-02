import { Text, View, type JSX, type Signal, type ViewRef } from "nsh";
import { Button } from "nsh/base";
import { deliverableName, type WorkDeliverable } from "../../core/work/thread";
import { foldProcess, type ProcessRow } from "../../core/work/process";
import type { WorkWorkerLine } from "../../core/work/workers";
import { AgentIcon } from "../icons/AgentIcon";
import { Icon, type IconName } from "../kit/Icon";
import { FILE_ICON, openDeliverable, type DeliverableOpen } from "./Deliverables";
import { LinkedText, type TextLinks } from "../chat/LinkedText";
import { dayKey, dayLabel, itemTime } from "./WorkThread";

/**
 * Process, in place (owner 12-09, laid out again 12-17): under the outcomes, one plain list. Every row is the same three
 * parts: a 20 pt mark (the Worker's for a round, a glyph for a line, a dot for the Worker running now), one text column
 * with what happened (a note and the chips under it, in that column), and the right edge with its time. The rows are
 * one type size and ink; only a note is soft. Hairlines between rows start at the text column. The Worker running now
 * is the last row: its Session button stands where a time would, the one Session button in the list; any other row
 * of a Worker (a round, Started, Delivered, Stopped) opens its sheet, with that Worker's Session one tap away. A Work judged before steps shows lines counted from its
 * thread (core/work/process.ts).
 */

/** The ink of the line under a round, by how it ended. */
const NOTE_ICON: Record<string, IconName> = { sent_back: "undo", asked: "help", accepted: "checks", waiting: "waiting" };
const LINE_ICON: Record<string, IconName> = { you: "person", answer: "person", started: "paper-plane", delivered: "check", status: "pulse", stopped: "stop", closed: "check", brain: "brain" };
const LINE_WORD: Record<string, string> = { started: "Started", delivered: "Delivered", stopped: "Stopped", closed: "Closed" };

/** What a row says: its own text, or the word for what happened. */
export function rowTitle(row: ProcessRow): string {
  return row.type === "line" ? row.text || LINE_WORD[row.what] || "" : row.text;
}

export interface ProcessHandlers extends TextLinks {
  /** A row pressed: its full text and the Worker's report open in a sheet. */
  openRow(row: ProcessRow): void;
  openSession(sessionId: string): void;
  deliverable: DeliverableOpen;
  /** The Worker's mark, from its Session id. */
  agentOf(sessionId: string | undefined): WorkWorkerLine | undefined;
  /** What the person can open: a Session the Work knows (or knew). */
  hasSession(sessionId: string | undefined): boolean;
}

function time(at: number): string {
  return itemTime(new Date(at).toISOString());
}

/**
 * One row: the mark, the text column and the right edge, each on the first line of text (20 pt). `first` draws no
 * hairline above it.
 */
function Row(props: { testID: string; first: boolean; mark: JSX.Element; end: JSX.Element; children: JSX.Element }) {
  return (
    <View testID={props.testID} class="flex-row px-1">
      <View class="w-5 items-center py-2.5"><View class="h-5 items-center justify-center">{props.mark}</View></View>
      <View class={`ml-2.5 min-w-0 flex-1 flex-row items-start gap-3 py-2.5 ${props.first ? "" : "border-t border-border"}`}>
        <View class="min-w-0 flex-1">{props.children}</View>
        {props.end}
      </View>
    </View>
  );
}

/** The right edge's time, on the row's first line. */
function When(props: { at: number }) {
  return <Text class="mt-px shrink-0 text-caption text-faint">{time(props.at)}</Text>;
}

function Mark(props: { session: string | undefined; handlers: ProcessHandlers }) {
  const line = () => props.handlers.agentOf(props.session);
  return (
    <View class="size-5 items-center justify-center overflow-hidden rounded-full border border-border bg-card"><AgentIcon kind={line()?.agent ?? "claude"} flavor={line()?.flavor} size={12} slot={18} bare /></View>
  );
}

function Chips(props: { chips: readonly WorkDeliverable[]; handlers: ProcessHandlers }) {
  return (
    <If when={props.chips.length}><View testID="work-round-chips" class="mt-2 flex-row flex-wrap gap-1.5">
        {props.chips.map((d) => (
          <Button testID={`work-round-chip-${d.kind}`} accessibilityLabel={d.kind === "pull_request" ? `Pull request #${d.number ?? ""}` : deliverableName(d)} onPress={() => openDeliverable(d, props.handlers.deliverable)} hitSlop={{ top: 8, bottom: 8 }}
            class="min-h-[28px] max-w-full flex-row items-center gap-1 rounded-lg bg-card px-2 active:opacity-70">
            <If when={d.kind === "pull_request"} else={<><Icon name={FILE_ICON[d.kind] ?? "document"} size={14} tone="soft" /><Text class="min-w-0 shrink text-caption line-clamp-1">{deliverableName(d)}</Text></>}>
              <Text class="text-caption">{`#${d.number ?? ""}`}</Text>
            </If>
          </Button>
        ))}
      </View></If>
  );
}

function Round(props: { row: Extract<ProcessRow, { type: "round" }>; first: boolean; handlers: ProcessHandlers }) {
  const row = props.row;
  return (
    <Row testID="work-round" first={props.first} mark={<Mark session={row.session} handlers={props.handlers} />} end={<When at={row.at} />}>
      <Button testID="work-round-open" accessibilityLabel={[row.text, row.note].filter(Boolean).join(", ")} onPress={() => props.handlers.openRow(row)} class="active:opacity-70">
        <View selectable><LinkedText text={row.text} links={props.handlers} class="text-sub" /></View>
        <If when={row.note}><View testID="work-round-note" class="mt-1 flex-row gap-1.5">
            <View class="h-5 justify-center"><Icon name={NOTE_ICON[row.kind] ?? "undo"} size={14} tone="soft" /></View>
            <View selectable class="min-w-0 flex-1"><LinkedText text={row.note!} links={props.handlers} class="text-sub text-muted-foreground" /></View>
          </View></If>
      </Button>
      <Chips chips={row.chips} handlers={props.handlers} />
    </Row>
  );
}

/** The Worker running now: what it is doing, and its Session, the list's one Session button. */
function Live(props: { row: Extract<ProcessRow, { type: "live" }>; first: boolean; handlers: ProcessHandlers }) {
  const row = props.row;
  const name = () => props.handlers.agentOf(row.session)?.name ?? "the Worker";
  return (
    <Row testID="work-round-live" first={props.first} mark={<View class="size-2 rounded-full bg-foreground" />} end={
      <If when={props.handlers.hasSession(row.session)}>
        <Button testID="work-round-session-live" accessibilityLabel={`Open ${name()}'s Session`} onPress={() => props.handlers.openSession(row.session)} hitSlop={{ top: 8, bottom: 8, left: 8, right: 8 }}
          class="-my-1 h-7 shrink-0 flex-row items-center gap-1 rounded-full border border-border bg-card px-2.5 active:opacity-70">
          <Icon name="terminal" size={14} tone="soft" /><Text class="text-caption font-medium">Session</Text>
        </Button>
      </If>}>
      <View selectable><LinkedText text={row.text} links={props.handlers} class="text-sub" /></View>
    </Row>
  );
}

function Line(props: { row: Extract<ProcessRow, { type: "line" }>; first: boolean; handlers: ProcessHandlers }) {
  const row = props.row;
  const word = LINE_WORD[row.what];
  const text = () => <View selectable><LinkedText text={row.text || word || ""} links={props.handlers} class="text-sub" /></View>;
  return (
    <Row testID="work-line" first={props.first} mark={<Icon name={LINE_ICON[row.what] ?? "pulse"} size={15} tone="soft" />} end={<If when={row.at}><When at={row.at} /></If>}>
      <If when={row.what === "delivered" || props.handlers.hasSession(row.session)} else={text()}>
        <Button testID="work-round-open" accessibilityLabel={row.text || word || ""} onPress={() => props.handlers.openRow(row)} class="active:opacity-70">{text()}</Button>
      </If>
      <Chips chips={row.chips} handlers={props.handlers} />
    </Row>
  );
}

function RowView(props: { row: ProcessRow; first: boolean; handlers: ProcessHandlers }) {
  const row = props.row;
  if (row.type === "round") return <Round row={row} first={props.first} handlers={props.handlers} />;
  if (row.type === "live") return <Live row={row} first={props.first} handlers={props.handlers} />;
  return <Line row={row} first={props.first} handlers={props.handlers} />;
}

function Rows(props: { rows: readonly ProcessRow[]; handlers: ProcessHandlers }) {
  const days = () => new Set(props.rows.map((row) => (row.type === "live" ? "" : dayKey(new Date(row.at).toISOString()))).filter(Boolean));
  let last = "";
  return (
    <>
      {props.rows.map((row, index) => {
        const key = row.type === "live" ? "" : dayKey(new Date(row.at).toISOString());
        const day = Boolean(days().size > 1 && key && key !== last);
        if (key) last = key;
        return (
          <>
            <If when={day}><View class="mb-1 mt-4 px-1"><Text testID="work-process-day" class="text-caption font-semibold text-muted-foreground">{dayLabel(new Date(row.type === "live" ? 0 : row.at).toISOString())}</Text></View></If>
            <RowView row={row} first={index === 0 || day} handlers={props.handlers} />
          </>
        );
      })}
    </>
  );
}

/**
 * The header row (Process and how many rounds, a chevron) and, open, the rows: the newest two rounds, "Earlier (N)"
 * above them opening the rest in place. `hold` keeps the pressed header where it was on screen while the page grows or
 * shrinks under it.
 */
export function ProcessSection(props: {
  rows: () => ProcessRow[]; mode: () => "steps" | "lines"; open: Signal<boolean>; earlier: Signal<boolean>; handlers: ProcessHandlers;
  hold: (node: () => ViewRef | null, change: () => void) => void;
}) {
  let header: ViewRef | null = null;
  let earlierRow: ViewRef | null = null;
  const folded = () => foldProcess(props.rows(), props.mode());
  return (
    <View testID="work-process-section">
      <View ref={(node) => { header = node; }}>
        <Button testID="work-process" accessibilityState={{ expanded: props.open() }} accessibilityLabel={`Activity, ${props.rows().length}${props.open() ? ", open" : ""}`} onPress={() => props.hold(() => header, () => props.open.set(!props.open()))}
          class="min-h-[50px] flex-row items-center gap-3 border-b border-border px-1 active:opacity-60">
          <Icon name="list" size={20} /><Text class="flex-1 text-body">Activity</Text>
          <View class="flex-row items-center gap-1">
            <Text class="text-body text-muted-foreground">{`${props.rows().length}`}</Text>
            <Icon name={props.open() ? "chevron-up" : "chevron-down"} size={14} tone="soft" />
          </View>
        </Button>
      </View>
      <If when={props.open()}><View testID="work-process-body">
          <If when={folded().earlier.length}><View ref={(node) => { earlierRow = node; }}>
              <Button testID="work-process-earlier" accessibilityLabel={`Earlier, ${folded().earlier.length}`} onPress={() => props.hold(() => earlierRow, () => props.earlier.set(!props.earlier()))} hitSlop={{ top: 2, bottom: 2 }}
                class="min-h-[40px] flex-row items-center justify-between border-t border-border px-1 active:opacity-60">
                <Text class="text-sub text-muted-foreground">{`Earlier (${folded().earlier.length})`}</Text>
                <Icon name={props.earlier() ? "chevron-up" : "chevron-down"} size={14} tone="soft" />
              </Button>
            </View></If>
          <Rows rows={props.earlier() ? props.rows() : folded().recent} handlers={props.handlers} />
        </View></If>
    </View>
  );
}
