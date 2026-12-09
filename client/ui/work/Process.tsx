import { Text, View, type Signal, type ViewRef } from "nsh";
import { Button } from "nsh/base";
import { deliverableName, type WorkDeliverable } from "../../core/work/thread";
import { foldProcess, type ProcessRow } from "../../core/work/process";
import type { WorkWorkerLine } from "../../core/work/workers";
import { clock } from "../calendar/clock";
import { AgentIcon } from "../icons/AgentIcon";
import { Icon, type IconName } from "../kit/Icon";
import { SELECTION } from "../chat/TimelineRows";
import { FILE_ICON, openDeliverable, type DeliverableOpen } from "./Deliverables";
import { dayKey, dayLabel, itemTime } from "./WorkThread";

/**
 * Process, in place (owner 12-09): under the outcomes, one plain row per round of a Worker with hairlines between
 * them, no cards. A round says who ran it (the Worker's mark), when (its time range), what it came back with, one
 * indented line when Brain sent it back or it asked, and the pull requests and files it made as chips. The Worker
 * running now ends the list with a solid Session button; an ended round keeps a grey Session icon. A Work judged
 * before steps shows lines counted from its thread (core/work/process.ts).
 */

/** The ink of the line under a round, by how it ended. */
const NOTE_ICON: Record<string, IconName> = { sent_back: "undo", asked: "help", accepted: "checks", waiting: "hourglass" };
const LINE_ICON: Record<string, IconName> = { you: "person", answer: "person", started: "paper-plane", delivered: "check", status: "pulse", stopped: "stop", closed: "check" };
const LINE_WORD: Record<string, string> = { started: "Started", delivered: "Delivered", stopped: "Stopped", closed: "Closed" };

export interface ProcessHandlers {
  /** A row pressed: its full text and the Worker's report open in a sheet. */
  openRow(row: ProcessRow): void;
  openSession(sessionId: string): void;
  deliverable: DeliverableOpen;
  /** The Worker's mark, from its Session id. */
  agentOf(sessionId: string | undefined): WorkWorkerLine | undefined;
  /** What the person can open: a Session the Work knows (or knew). */
  hasSession(sessionId: string | undefined): boolean;
}

function range(from: number | undefined, at: number): string {
  const c = clock();
  const end = c.format.time(at, c.zones.device);
  return from === undefined || Math.abs(at - from) < 60_000 ? end : `${c.format.time(from, c.zones.device)} – ${end}`;
}

function Mark(props: { session: string | undefined; handlers: ProcessHandlers }) {
  const line = () => props.handlers.agentOf(props.session);
  return (
    <View class="size-5 items-center justify-center overflow-hidden rounded-full border border-border bg-card"><AgentIcon kind={line()?.agent ?? "claude"} flavor={line()?.flavor} size={12} slot={18} bare /></View>
  );
}

/** A Worker's Session one tap away: solid while it runs, a grey glyph once it ended. */
function SessionButton(props: { session: string | undefined; live?: boolean; handlers: ProcessHandlers }) {
  return (
    <If when={props.session && props.handlers.hasSession(props.session)}>
      <If when={props.live} else={
        <Button testID="work-round-session" accessibilityLabel={`Open ${props.handlers.agentOf(props.session)?.name ?? "the Worker"}'s Session`} onPress={() => props.handlers.openSession(props.session!)} hitSlop={{ top: 8, bottom: 8, left: 8, right: 8 }}
          class="size-[28px] items-center justify-center rounded-lg active:opacity-60"><Icon name="terminal" size={16} tone="soft" /></Button>}>
        <Button testID="work-round-session-live" accessibilityLabel={`Open ${props.handlers.agentOf(props.session)?.name ?? "the Worker"}'s Session`} onPress={() => props.handlers.openSession(props.session!)} hitSlop={{ top: 8, bottom: 8, left: 4, right: 4 }}
          class="h-[28px] flex-row items-center gap-1 rounded-full bg-primary px-2.5 active:opacity-80"><Icon name="terminal" size={14} tone="canvas" /><Text class="text-caption font-semibold text-primary-foreground">Session</Text></Button>
      </If>
    </If>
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

function Round(props: { row: Extract<ProcessRow, { type: "round" }>; handlers: ProcessHandlers }) {
  const row = props.row;
  return (
    <View testID="work-round" class="border-t border-border py-3">
      <View class="min-h-[28px] flex-row items-center gap-2">
        <Mark session={row.session} handlers={props.handlers} />
        <Text class="min-w-0 flex-1 text-caption text-muted-foreground">{range(row.from, row.at)}</Text>
        <SessionButton session={row.session} handlers={props.handlers} />
      </View>
      <Button testID="work-round-open" accessibilityLabel={[row.text, row.note].filter(Boolean).join(", ")} onPress={() => props.handlers.openRow(row)} class="mt-0.5 active:opacity-70">
        <View selectable><Text class={`text-sub ${SELECTION}`}>{row.text}</Text></View>
        <If when={row.note}><View testID="work-round-note" class="mt-1.5 flex-row gap-2">
            <View class="mt-0.5"><Icon name={NOTE_ICON[row.kind] ?? "undo"} size={15} tone="soft" /></View>
            <View selectable class="min-w-0 flex-1"><Text class={`text-sub text-muted-foreground ${SELECTION}`}>{row.note!}</Text></View>
          </View></If>
      </Button>
      <Chips chips={row.chips} handlers={props.handlers} />
    </View>
  );
}

function Live(props: { row: Extract<ProcessRow, { type: "live" }>; handlers: ProcessHandlers }) {
  const row = props.row;
  return (
    <View testID="work-round-live" class="border-t border-border py-3">
      <View class="min-h-[28px] flex-row items-center gap-2">
        <View class="size-5 items-center justify-center"><View class="size-2 rounded-full bg-foreground" /></View>
        <Text class="min-w-0 flex-1 text-caption text-muted-foreground">{row.from === undefined ? "Now" : `Since ${itemTime(new Date(row.from).toISOString())}`}</Text>
        <SessionButton session={row.session} live handlers={props.handlers} />
      </View>
      <View selectable class="mt-0.5"><Text class={`text-sub ${SELECTION}`}>{row.text}</Text></View>
    </View>
  );
}

function Line(props: { row: Extract<ProcessRow, { type: "line" }>; handlers: ProcessHandlers }) {
  const row = props.row;
  const word = LINE_WORD[row.what];
  const pressable = row.what === "delivered";
  const text = () => (
    <View selectable class="min-w-0 flex-1"><Text class={`text-sub ${word && !row.text ? "text-muted-foreground" : ""} ${SELECTION}`}>{row.text || word || ""}</Text></View>
  );
  return (
    <View testID="work-line" class="py-1.5">
      <View class="flex-row items-start gap-2.5">
        <View class="mt-0.5 w-5 items-center"><Icon name={LINE_ICON[row.what] ?? "pulse"} size={15} tone="soft" /></View>
        <If when={pressable} else={text()}><Button testID="work-round-open" accessibilityLabel={word ?? ""} onPress={() => props.handlers.openRow(row)} class="min-w-0 flex-1 active:opacity-70">{text()}</Button></If>
        <Text class="text-caption text-faint">{row.at ? itemTime(new Date(row.at).toISOString()) : ""}</Text>
        <SessionButton session={row.what === "started" || row.what === "delivered" ? row.session : undefined} handlers={props.handlers} />
      </View>
      <View class="pl-[30px]"><Chips chips={row.chips} handlers={props.handlers} /></View>
    </View>
  );
}

function RowView(props: { row: ProcessRow; handlers: ProcessHandlers }) {
  const row = props.row;
  if (row.type === "round") return <Round row={row} handlers={props.handlers} />;
  if (row.type === "live") return <Live row={row} handlers={props.handlers} />;
  return <Line row={row} handlers={props.handlers} />;
}

function Rows(props: { rows: readonly ProcessRow[]; handlers: ProcessHandlers }) {
  const days = () => new Set(props.rows.map((row) => (row.type === "live" ? "" : dayKey(new Date(row.at).toISOString()))).filter(Boolean));
  let last = "";
  return (
    <>
      {props.rows.map((row) => {
        const key = row.type === "live" ? "" : dayKey(new Date(row.at).toISOString());
        const day = days().size > 1 && key && key !== last;
        if (key) last = key;
        return (
          <>
            <If when={day}><Text testID="work-process-day" class="mb-1 mt-4 text-caption font-semibold text-muted-foreground">{dayLabel(new Date(row.type === "live" ? 0 : row.at).toISOString())}</Text></If>
            <RowView row={row} handlers={props.handlers} />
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
        <Button testID="work-process" accessibilityLabel={`Process, ${props.rows().length}${props.open() ? ", open" : ""}`} onPress={() => props.hold(() => header, () => props.open.set(!props.open()))}
          class="mt-5 min-h-[48px] flex-row items-center justify-between border-t border-border px-1 active:opacity-60">
          <Text class="text-body">Process</Text>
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
