import { elapsedNow } from "../kit/elapsedClock";
import { computed, effect, Scroll, signal, Text, untracked, View, type ScrollRef, type ViewRef } from "nsh";
import type { Signal } from "nsh";
import { Button } from "nsh/base";
import { capsuleScrollTop, NavPage, PageStack } from "../shell/NavPage";
import type { NavStackState } from "nsh/base";
import { markWorkRead, setWorkShown, WORK_KINDS, WORK_MISSING, workAction, workDetail, type WorkShownField } from "../../core/work/brainWork";
import { kindLabel } from "../../core/stats/insight";
import type { BrainWorkDetail, BrainWorkStatus } from "../../core/work/types";
import { sameWorkWorkerLines, workDetailWorkerRow, workProject, workWorkerLines, type WorkWorkerLine } from "../../core/work/workers";
import { serverKey } from "../../core/computer/reach";
import { threadIsHere } from "../../core/sessions/workers";
import { deliverablePictures } from "../../core/work/thread";
import { closedWord, unclaimedDeliverables } from "../../core/work/outcomes";
import { outcomeCount, progressOutcomes } from "../../core/work/judgedProgress";
import { elapsedShort } from "../../core/sessions/activity";
import { RowEnd, RowHair, RowText, RowTile } from "../tray/rowParts";
import { BRAIN_WORK_SNOOZE_SECONDS, brainWorkActions, brainWorkUserAction, type BrainWorkAction } from "../../core/work/actions";
import type { BrainWorkSlip } from "../../core/work/surface";
import { AgentIcon } from "../icons/AgentIcon";
import { SELECTION, WorkerScreenButton } from "../chat/TimelineRows";
import { clock } from "../calendar/clock";
import { brain, brainThread, connection, current, currentTransport, onTransport, servers, workers } from "../session";
import type { AboutWork } from "../../core/timeline/types";
import { workFileOfWork, workList, workSurface } from "./state";
import { hasThings, moveTargets, rowOfWork, sectionOf, waitDay } from "../../core/work/list";
import { readsNews } from "../tray/news";
import { Icon } from "../kit/Icon";
import { ProgressHalo } from "../kit/ProgressHalo";
import { headerSize } from "../kit/density";
import { MoreAction, runShellMenuItem, shellMenuItems } from "../shell/HeaderAction";
import { isMacApp } from "../mac/app";
import { delayed } from "../kit/wait";
import { haptic } from "../shell/haptics";
import { Caption, DISPLAY_TITLE_AWAY, EmptyState } from "../kit/kit";
import { showAlert } from "../shell/alert";
import { bottomBarInset } from "../shell/below";
import { createMenuAnchor, showMenu, type MenuItem } from "../kit/Menu";
import { AppSheet } from "../shell/AppSheet";
import { EditSheet, type EditCopy } from "./EditSheet";
import { openWorkerLine } from "./links";
import { chatImage } from "../chat/assets";
import { PictureViewer } from "../chat/PictureViewer";
import { brainFiles, brainHostIdentity, openChatLink, openChatPath, openOnComputer } from "../chat/links";
import { createReplyLinks } from "../chat/chatFileLinks";
import { workLinkId } from "../../core/timeline/workHeaders";
import { push } from "../shell/nav";
import { DeliverableRow, openDeliverableUrl, returnFocus, type DeliverableOpen, type WorkFileCard } from "./Deliverables";
import { LinkedText, type TextLinks } from "../chat/LinkedText";
import { createOpened, WorkThread, type WorkThreadHandlers } from "./WorkThread";
import { OutcomeList } from "./Outcomes";
import { ProcessSection, rowTitle, type ProcessHandlers } from "./Process";
import { computersView, proxiesRemote } from "../computer/computers";
import { serverForComputer } from "../../core/settings/computerTeam";
import { WorkReport, WorkResult } from "./Result";
import { processRows, reportOf, type ProcessRow } from "../../core/work/process";

/**
 * The same rows as before: each snapshot of the computer's makes them anew, and a list given new ones is built again
 * under the person's finger, so a tap across it opens nothing.
 */
const sameContent = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

/** Where the Work pages lead outside themselves: a Session, the Calendar, Brain's composer. */
export interface WorkLinks {
  openSession(sessionId: string): void;
  /** The item, and its run when the Work came from one (v0.3.1's Calendar origin link). */
  openCalendarItem(itemId: string, runId?: string): void;
  /** Ask Brain: Brain's chat with this Work attached to the draft; the person types there, nothing is sent. */
  askBrain(work: AboutWork): void;
}

/**
 * Whether a Work's Process (and its Earlier) is open, kept for the session only: leaving the page and coming back to
 * the Work finds it as it was left (owner 12-09). One signal per Work, made on first use.
 */
const processOpen = new Map<string, Signal<boolean>>();
const earlierOpen = new Map<string, Signal<boolean>>();
/** A switch of computer clears what was open: it was that computer's Works. (Tests start from none, too.) */
export function forgetProcessMemory(): void {
  processOpen.clear();
  earlierOpen.clear();
}
onTransport(() => forgetProcessMemory);
function remembered(memory: Map<string, Signal<boolean>>, workId: string): Signal<boolean> {
  let flag = memory.get(workId);
  if (!flag) memory.set(workId, (flag = signal(false)));
  return flag;
}

/** The action in flight ("<workId>:<kind>:<text>"): its button waits, the Work's others are off. */
const busy = signal("");
/** What the last action did, under the head ("Snoozed for 1 hour"), or why it failed. */
const notice = signal<{ text: string; detail?: string; failed?: boolean } | null>(null);
let noticeTimer: ReturnType<typeof setTimeout> | null = null;

function say(text: string, options: { detail?: string; failed?: boolean } = {}): void {
  notice.set({ text, ...options });
  if (noticeTimer) clearTimeout(noticeTimer);
  noticeTimer = setTimeout(() => notice.set(null), 5_000);
}

const SAID: Partial<Record<BrainWorkAction["kind"], string>> = { close: "Closed", dismiss: "Dismissed", snooze: "Snoozed for 1 hour" };

interface ActionContext {
  links: WorkLinks;
  /** After an action went through: the page stays and reads the Work again. */
  done(): void;
}

/** One action of a Work, from its page: asks first when it cannot be undone, then tells Brain. */
async function runWorkAction(action: BrainWorkAction, slip: BrainWorkSlip, context: ActionContext): Promise<boolean> {
  const transport = currentTransport();
  if (action.kind === "open") return slip.sessionId ? context.links.openSession(slip.sessionId) : undefined, false;
  if (action.kind === "read") {
    if (transport) markWorkRead(transport, slip.workId);
    context.done();
    return true;
  }
  if (action.confirm) {
    const answer = await showAlert({
      title: action.kind === "stop" ? `Stop “${slip.title}”?` : `${action.label}?`,
      description: action.confirm,
      actions: [{ id: "keep", label: "Cancel", role: "cancel" }, { id: "go", label: action.label }],
    });
    if (answer.action !== "go") return false;
  }
  const kind = brainWorkUserAction(action.kind);
  if (!kind) return false;
  if (!transport || transport.state !== "connected") return say("That didn't go through", { detail: "Daemon is not connected.", failed: true }), false;
  busy.set(`${slip.workId}:${action.kind}:${action.text ?? ""}`);
  try {
    const result = await workAction(transport, slip.workId, kind, {
      text: action.kind === "answer" ? action.text : undefined,
      snoozeSeconds: kind === "snooze" ? BRAIN_WORK_SNOOZE_SECONDS : undefined,
    });
    if (action.kind === "answer") {
      if (result.admission === "uncertain") say("Sent, but Brain may not have it", { detail: "Check Brain's chat before sending again." });
    } else say(action.kind === "stop" ? `Stopped “${slip.title}”` : SAID[action.kind] ?? "Done");
    // A request answered and acknowledged: the one light tick (SPEC §16.3 Haptics).
    if (action.kind === "answer") haptic.impact("light");
    context.done();
    return true;
  } catch (error) {
    say("That didn't go through", { detail: error instanceof Error ? error.message : undefined, failed: true });
    return false;
  } finally {
    busy.set("");
  }
}

function actionOff(action: BrainWorkAction, slip: BrainWorkSlip): boolean {
  return Boolean(busy() && busy().startsWith(`${slip.workId}:`)) || (connection() !== "connected" && action.kind !== "open");
}
const actionTestID = (action: BrainWorkAction) => `work-action-${action.kind}${action.text ? `-${action.text}` : ""}`;
const actionBusy = (action: BrainWorkAction, slip: BrainWorkSlip) => busy() === `${slip.workId}:${action.kind}:${action.text ?? ""}`;

/**
 * An answer to what the Work asks: a chip; Brain's pick is the filled one and says so. Not optimistic (SPEC §16.2
 * pattern 8): the press, then "…" in the chip after `wait.quiet`.
 */
function AnswerChip(props: { action: BrainWorkAction; slip: () => BrainWorkSlip; onPress: () => void }) {
  const waiting = delayed(() => actionBusy(props.action, props.slip()));
  const pick = () => Boolean(props.action.pick);
  return (
    <Button testID={actionTestID(props.action)} accessibilityLabel={pick() ? `${props.action.label}, Brain's pick` : props.action.label} disabled={actionOff(props.action, props.slip())} onPress={props.onPress}
      class={`min-h-[44px] max-w-full flex-row items-center gap-2 rounded-(--radius-bubble) px-4 py-2.5 active:opacity-80 disabled:opacity-40 ${pick() ? "bg-primary" : "border border-border"}`}>
      <Text class={`min-w-0 shrink text-body ${pick() ? "font-semibold text-primary-foreground" : ""}`}>{waiting() ? `${props.action.label} …` : props.action.label}</Text>
      <If when={pick()}><Text testID="work-pick" class="shrink-0 text-caption text-primary-foreground opacity-70">Brain's pick</Text></If>
    </Button>
  );
}

const CLOSED_STATUS: Partial<Record<BrainWorkStatus, string>> = { done: "Done", cancelled: "Cancelled" };

function Notice() {
  return (
    <View>
      <If when={notice()}><View testID="work-notice" class="gap-0.5 px-1 pt-3">
          <Text class="text-sub font-semibold">{notice()!.text}</Text>
          <If when={notice()!.detail}><Text class="text-sub text-muted-foreground">{notice()!.detail!}</Text></If>
        </View></If>
    </View>
  );
}

/** "13:20" today, "Nov 10" before. */
function when(at: string | undefined): string {
  const ms = at ? Date.parse(at) : NaN;
  if (!Number.isFinite(ms)) return "";
  const c = clock();
  const zone = c.zones.device;
  return c.zones.dateKey(ms, zone) === c.zones.dateKey(c.now, zone) ? c.format.time(ms, zone) : c.format.shortDate(ms, zone);
}

/**
 * The other computer the Work's Worker runs on, on the meta line (none for local Work): its mark, its name, and red
 * "offline" while it is not heard from. A tap opens that computer's page (ComputerDetail), however this app reaches it.
 */
function WorkComputer(props: { lines: () => WorkWorkerLine[] }) {
  const where = () => (props.lines().find((line) => line.state === "running" && line.where) ?? props.lines().find((line) => line.where))?.where;
  const peer = () => (where()?.daemonId ? computersView()?.computers.find((c) => c.daemonId === where()!.daemonId) : undefined);
  const away = () => Boolean(where()?.away) || (peer() ? !peer()!.online : false);
  const open = () => {
    const id = where()?.daemonId;
    if (!id) return push({ name: "computer" });
    // The computer's own page, the same whether this app is paired with it or only the computer in use reaches it.
    push({ name: "peer", key: id.toLowerCase() });
  };
  return (
    <If when={where()}>{(w) => <>
      <Text class="text-sub text-faint">·</Text>
      <Button testID="work-computer" accessibilityLabel={`${w().name}, ${away() ? "offline" : "online"}`} onPress={open} hitSlop={{ top: 6, bottom: 6 }} class="min-h-[32px] min-w-0 shrink flex-row items-center gap-1 active:opacity-60">
        <Icon name="desktop" size={14} {...(away() ? { color: "seal" as const } : { tone: "soft" as const })} />
        <Text class={`min-w-0 shrink text-sub line-clamp-1 ${away() ? "text-seal" : "text-muted-foreground"}`}>{away() ? `${w().name} offline` : w().name}</Text>
      </Button>
    </>}</If>
  );
}

/** The Workers on the meta line: those running, else all who worked on it; three marks at most, then "+N". */
function WorkerMarks(props: { lines: () => WorkWorkerLine[]; nameOf: (line: WorkWorkerLine) => string; open: () => boolean; onPress: () => void; disabled?: boolean }) {
  const running = () => props.lines().filter((line) => line.state === "running");
  const shown = () => (running().length ? running() : props.lines());
  const label = () => (props.lines().length === 1 ? `Open ${props.nameOf(props.lines()[0]!)}'s Session` : `${props.open() ? "Hide" : "Show"} the Workers: ${props.lines().map(props.nameOf).join(", ")}`);
  return (
    <Button testID="work-workers-row" accessibilityLabel={label()} disabled={props.disabled} onPress={props.onPress} hitSlop={{ top: 6, bottom: 6 }} class="min-h-[32px] flex-row items-center gap-1 active:opacity-60">
      <View class="flex-row">
        {shown().slice(0, 3).map((line, index) => (
          <View class={`size-[26px] items-center justify-center overflow-hidden rounded-full border-2 border-background bg-card ${index ? "-ml-2" : ""}`}><AgentIcon kind={line.agent} flavor={line.flavor} size={14} slot={22} bare /></View>
        ))}
      </View>
      <If when={shown().length > 3}><Text class="text-caption text-muted-foreground">{`+${shown().length - 3}`}</Text></If>
      <If when={props.lines().length > 1}><Icon name={props.open() ? "chevron-up" : "chevron-down"} size={14} tone="faint" /></If>
    </Button>
  );
}

/** Every Worker that joined, as tray rows, each opening its Session (an ended one its conversation, read only). */
function WorkersList(props: { lines: () => WorkWorkerLine[]; project: () => string | undefined; onOpen: (sessionId: string) => void; reachable: (line: WorkWorkerLine) => boolean }) {
  const rows = () => props.lines().map((line) => ({ line, row: workDetailWorkerRow(line, elapsedNow(), props.project()) }));
  return (
    <View testID="work-workers" class="mt-2 overflow-hidden rounded-(--radius-group) bg-card">
      {rows().map(({ line, row }, index, list) => (
        <Button testID="work-worker" accessibilityLabel={[row.title, row.line, row.end].filter(Boolean).join(", ")} disabled={!props.reachable(line)} onPress={() => openWorkerLine(line, props.onOpen)}
          class={`min-h-[60px] flex-row items-center gap-3.5 px-4 py-2.5 active:bg-accent ${index ? "border-t border-border" : ""}`}>
          <RowTile tile={() => row.tile} />
          <RowText row={() => row} />
          <RowEnd row={() => row} />
          <If when={!(index === list.length - 1)}><RowHair /></If>
        </Button>
      ))}
    </View>
  );
}

/**
 * The head: the title, then ONE meta line: the state (a red dot and Needs you, a live dot and the running word, a check
 * and Done or Closed), and how long it has run or since when. Process's head (the thread as it was, owner 12-08 redo)
 * also names the project above the title and who is on it (their marks; one opens its Session, several open the list).
 */
function Head(props: {
  project: () => string | undefined; calendar: () => { label: string; open: () => void } | undefined; thing: () => { name: string; open: () => void } | undefined; title: () => string;
  dot: () => "seal" | "live" | null; done: () => boolean; state: () => string; end: () => string;
  workers: () => WorkWorkerLine[]; workersOpen: Signal<boolean>; onOpen: (sessionId: string) => void; reachable: (line: WorkWorkerLine) => boolean;
}) {
  const pressWorkers = () => {
    const lines = props.workers();
    if (lines.length === 1) return props.reachable(lines[0]!) ? openWorkerLine(lines[0]!, props.onOpen) : undefined;
    else props.workersOpen.set(!props.workersOpen());
  };
  return (
    <View class="px-1 pt-3">
      <View>
        <If when={props.project() || props.calendar() || props.thing()}><View class="mb-1 flex-row items-center gap-2">
            <If when={props.project()}><Caption testID="work-eyebrow" text={props.project()!} class="min-w-0 shrink" /></If>
            <If when={props.thing()}><Button testID="work-thing-link" accessibilityLabel={`Part of ${props.thing()!.name}`} onPress={() => props.thing()!.open()} hitSlop={{ top: 12, bottom: 12 }}
                class="min-h-[24px] min-w-0 shrink flex-row items-center gap-1 active:opacity-60">
                <Text class="min-w-0 shrink text-caption font-semibold text-muted-foreground line-clamp-1">{props.thing()!.name}</Text>
                <Icon name="chevron-right" size={14} tone="faint" />
              </Button></If>
            <If when={props.calendar()}><Button testID="work-calendar-link" accessibilityLabel={`From Calendar: ${props.calendar()!.label}`} onPress={() => props.calendar()!.open()} hitSlop={{ top: 12, bottom: 12 }}
                class="min-h-[24px] min-w-0 shrink flex-row items-center gap-1 active:opacity-60">
                <Icon name="calendar" size={14} tone="soft" />
                <Text class="min-w-0 shrink text-caption font-semibold text-muted-foreground line-clamp-1">{props.calendar()!.label}</Text>
              </Button></If>
          </View></If>
        <View selectable><Text testID="work-title" role="header" class={`text-display font-bold tracking-display ${SELECTION}`}>{props.title()}</Text></View>
      </View>
      <View testID="work-state" class="mt-2 min-h-[32px] flex-row flex-wrap items-center gap-x-2">
        <If when={props.dot()} else={<If when={props.done()}><Icon name="check" size={16} tone="soft" /></If>}><View class={`size-2 rounded-full ${props.dot() === "seal" ? "bg-seal" : "bg-foreground"}`} /></If>
        <Text class="text-sub font-semibold">{props.state()}</Text>
        <If when={props.workers().length}>
          <Text class="text-sub text-faint">·</Text>
          <WorkerMarks lines={props.workers} nameOf={(line) => workDetailWorkerRow(line, elapsedNow(), props.project()).title} open={props.workersOpen} onPress={pressWorkers} disabled={props.workers().length === 1 && !props.reachable(props.workers()[0]!)} />
        </If>
        <WorkComputer lines={props.workers} />
        <If when={props.end()}><Text class="text-sub text-muted-foreground">{`· ${props.end()}`}</Text></If>
      </View>
      <If when={props.workersOpen() && props.workers().length > 1}><WorkersList lines={props.workers} project={props.project} onOpen={props.onOpen} reachable={props.reachable} /></If>
    </View>
  );
}

/**
 * What Brain asks (the page's one accent): the question short and bold, the whole question under it, then its
 * answers as chips, Brain's pick filled; the screen a Worker left for the person is one tap from it.
 */
function Ask(props: { slip: () => BrainWorkSlip; answers: () => BrainWorkAction[]; worker: () => string | undefined; whole: Signal<boolean>; onAnswer: (action: BrainWorkAction) => void; links: TextLinks }) {
  const whole = props.whole;
  const short = () => props.slip().ask?.trim() || "";
  return (
    <View testID="work-ask" class="mt-4 rounded-(--radius-group) bg-card px-4 pb-4 pt-3.5">
      <View class="flex-row items-start gap-3">
        <View class="mt-2 size-2 rounded-full bg-seal" />
        <View selectable class="min-w-0 flex-1">
          <If when={short()} else={<LinkedText testID="work-question" text={props.slip().question!} links={props.links} class="text-body font-semibold" />}>
            <LinkedText text={short()} links={props.links} class="text-body font-semibold" />
            <Button testID="work-question-toggle" accessibilityLabel={whole() ? "Fold the question" : "Show the whole question"} onPress={() => whole.set(!whole())} class="mt-0.5 active:opacity-70">
              <LinkedText testID="work-question" text={props.slip().question!} links={props.links} class={`text-sub text-muted-foreground ${whole() ? "" : "line-clamp-3"}`} />
            </Button>
          </If>
        </View>
        <WorkerScreenButton worker={props.worker} />
      </View>
      <If when={props.answers().length}><View class="mt-3.5 flex-row flex-wrap gap-2 pl-5">
          {props.answers().map((action) => <AnswerChip action={action} slip={props.slip} onPress={() => props.onAnswer(action)} />)}
        </View></If>
    </View>
  );
}

/** What the edit sheet sets: the row's title (Rename) or its project (Move to project). */
const EDIT_COPY: Record<"title" | "project", EditCopy> = {
  title: { heading: "Rename", button: "Rename" },
  project: { heading: "Move to project", button: "Move" },
};

/** A picture of a Work: a file on Brain's computer, read as Brain's thread reads one. */
function loadPicture(path: string, full?: boolean): Promise<string | null> {
  const server = untracked(current);
  return server ? chatImage(currentTransport(), server.id, untracked(brain)?.host_worker?.cwd, path, full) : Promise.reject(new Error("No computer yet."));
}

/** A folder of Brain's workspace, as Files opens it: each folder on the way, outermost first. */
function workspaceTrail(path: string): string[] {
  const parts = path.split("/").filter(Boolean);
  return parts.map((_, index) => parts.slice(0, index + 1).join("/"));
}

/**
 * A Work's page (owner 12-09, V3 "由结局算出"): the head, what Brain asks when it asks, the outcomes (not done first, each with its proof at its right), and Process one
 * tap away. It has no composer (owner 12-09): Ask Brain at its foot opens Brain's chat with this Work attached, and a
 * Worker is talked to in its Session, one tap from its round. `process` is the Full log: the Work's whole thread as it was (its Workers, what it produced, every report and note).
 */
export function WorkDetail(props: { workId: string; nav: NavStackState<any>; links: WorkLinks; process?: boolean; /** The page in front of the person: none is pushed over it. */ onTop: () => boolean }) {
  const slip = () => workSurface().slips.find((s) => s.workId === props.workId);
  // The Work as the computer has it: its thread and deliverables, open or closed. Read when the page opens, again
  // when its slip moves on, when Brain ends a turn (its reply about this Work), and after each action here.
  const detail = signal<BrainWorkDetail | null>(null);
  const failure = signal("");
  let readFor: string | undefined;
  let reads = 0;
  const read = () => {
    const transport = untracked(connection) === "connected" ? currentTransport() : null;
    if (!transport) return;
    const n = ++reads;
    workDetail(transport, props.workId).then(
      (work) => n === reads && (detail.set(work), failure.set("")),
      (error) => n === reads && !untracked(detail) && failure.set(error instanceof Error ? error.message : "failed"),
    );
  };
  const brainBusy = computed(() => brainThread().conversation?.activity?.status === "running");
  effect(() => {
    const connected = connection() === "connected" && Boolean(currentTransport());
    const s = slip();
    const key = s
      ? [s.updatedAt, s.changedAt, s.shownLine, s.question, s.status, s.replied?.at, (s.workerSessions ?? []).map((w) => `${w.session_id}:${w.state}`).join(",")].join("|")
      : "closed";
    const settled = !brainBusy();
    if (!connected) return;
    const next = `${key}|${settled}`;
    if (next === readFor) return;
    readFor = next;
    untracked(read);
  });
  const missing = () => failure() === WORK_MISSING;
  const readAgain = () => {
    failure.set("");
    read();
  };
  const closed = () => (slip() ? null : detail());
  const sessions = computed(() => new Map(workers().map((w) => [w.id, w] as const)));
  const workerLines = () => workWorkerLines(slip() ? slip()!.workerSessions : closed()?.worker_sessions, sessions());
  const project = () => workProject(slip()?.project ?? closed()?.shown?.project, workerLines());
  /**
   * Whether a Worker's Session has something to show from here. One of another computer has a terminal here only
   * while its agent runs and that computer is heard from (and the computer in use shows its panes); once it ended,
   * its conversation is on that computer, reached only when this app is paired with it. Else no link leads to it.
   */
  const reachable = (line: WorkWorkerLine) => {
    if (!line.openable) return false;
    if (!line.where && !line.sessionId.startsWith("rw-")) return true;
    const listed = sessions().get(line.sessionId);
    if (listed?.computer && threadIsHere(listed)) return true;
    const live = line.state === "running" || line.state === "blocked" || line.state === "waiting";
    if (live && line.where && !line.where.away && proxiesRemote()) return true;
    return Boolean(line.where?.daemonId && serverForComputer(servers(), line.where.daemonId, current()?.id ?? null));
  };
  const reachableId = (sessionId: string) => {
    const line = workerLines().find((l) => l.sessionId === sessionId);
    return line ? reachable(line) : !sessionId.startsWith("rw-");
  };
  // Opening a result that came back reads it, from whichever way it was opened (the tray, a card, a notification).
  let markedRead = false;
  effect(() => {
    const shown = slip();
    const transport = connection() === "connected" ? currentTransport() : null;
    if (markedRead || !props.onTop() || !shown?.unread || !transport) return;
    markedRead = true;
    markWorkRead(transport, shown.workId);
  });

  // What Brain told of it is seen by opening it: this Work's, once the page has it to show.
  readsNews(props.workId, () => props.onTop() && Boolean(slip() || closed()));

  // A closed Work's title as its row read it: the person's or the judge's, else Brain's.
  const title = () => slip()?.title ?? (closed()?.shown?.title?.trim() || closed()?.title) ?? "";
  const actions = () => (slip() ? brainWorkActions(slip()!) : []);
  const answers = () => actions().filter((action) => action.kind === "answer");
  // The decision a Work back from its Workers waits on (Accept), under the head; the other moves are in ⋯.
  const lead = () => actions().filter((action) => action.primary && action.kind !== "answer" && action.kind !== "open" && action.kind !== "read");
  // Ask Brain, at the page's foot: Brain's chat with this Work attached (the person types there, nothing is sent).
  const askBrain = () => props.links.askBrain({ id: props.workId, title: untracked(title) });
  const moves = () => actions().filter((action) => !action.primary && action.kind !== "answer" && action.kind !== "read" && action.kind !== "open");

  // ⋯: Rename, Move to project, Kind, Move to…, Show on its own, Full log, then the Work's moves (Snooze, Stop…).
  const menuAnchor = createMenuAnchor();
  const editing = signal<"title" | "project" | null>(null);
  const editValue = signal("");
  /** The rows this Work can move into, and whether it shares its row with others. */
  const targets = () => moveTargets(workList(), props.workId);
  const together = () => hasThings(workList()) && (rowOfWork(workList(), props.workId)?.works?.length ?? 0) > 1;
  /** The thing it is one Work of several of: its name leads to them all, back to the page it was opened from. */
  const thing = () => {
    const row = rowOfWork(workList(), props.workId);
    return row?.thing && (row.works?.length ?? 0) > 1 ? { name: row.title, open: () => toThing(row.thing!) } : undefined;
  };
  const toThing = (id: string) => {
    const under = untracked(props.nav.routes).at(-2) as { name?: string; thing?: string } | undefined;
    if (under?.name === "workThing" && under.thing === id) props.nav.pop();
    else props.nav.push({ name: "workThing", thing: id });
  };
  const pageStack = PageStack();
  /** Mewla for Mac: the inspector's whole-window rows first (header-sheet C1), so its title is a menu wherever it is. */
  const shellRows = (): MenuItem[] => (isMacApp() ? shellMenuItems(pageStack) : []);
  const hasMenu = () => Boolean(slip() || closed()) || shellRows().length > 0;
  const menuItems = (): MenuItem[] => [...shellRows(), ...ownItems()];
  const ownItems = (): MenuItem[] => !(slip() || closed()) ? [] : !slip() ? [{ id: "log", label: "Full log" }] : [
    { id: "rename", label: "Rename" },
    { id: "move", label: "Move to project" },
    // The kind Stats counts it under (the model names it; the person's choice stays theirs).
    { id: "kind", label: "Kind", value: kindLabel(detail()?.shown?.kind) || undefined },
    ...(targets().length ? [{ id: "with", label: "Move to…" }] : []),
    ...(together() ? [{ id: "alone", label: "Show on its own" }] : []),
    // The whole thread as it was, one page deeper: for the rare look behind the Process rows.
    { id: "log", label: "Full log" },
    ...moves().map((action) => ({ id: `action:${action.kind}`, label: action.label, destructive: Boolean(action.confirm) })),
  ];
  const save = async (field: WorkShownField, value: string, done: string) => {
    const transport = connection() === "connected" ? currentTransport() : null;
    if (!transport) return say("Offline", { failed: true });
    try {
      await setWorkShown(transport, props.workId, field, value.trim());
      haptic.notification("success");
      say(done);
    } catch (error) {
      say("Not saved", { detail: error instanceof Error ? error.message : undefined, failed: true });
    }
  };
  const moveTo = async () => {
    const target = await showMenu({ title: "Move to", items: untracked(targets).map((row) => ({ id: row.id, label: row.title })), anchor: menuAnchor.node(), testID: "work-with-popover" });
    if (target) await save("with", target, "Moved");
  };
  const chooseKind = async () => {
    const mine = untracked(detail)?.shown?.by_person?.includes("kind");
    const items: MenuItem[] = [...WORK_KINDS.map((kind) => ({ id: kind, label: kindLabel(kind) })), ...(mine ? [{ id: "auto", label: "Let Mewla choose" }] : [])];
    const picked = await showMenu({ title: "Kind", items, anchor: menuAnchor.node(), testID: "work-kind-popover" });
    if (!picked) return;
    const kind = picked === "auto" ? "" : picked;
    await save("kind", kind, kind ? `Counted as ${kindLabel(kind)}` : "Mewla chooses");
  };
  const menu = async () => {
    const choice = await showMenu({ title: untracked(title), items: untracked(menuItems), anchor: menuAnchor.node(), testID: "work-menu-popover" });
    if (runShellMenuItem(pageStack, choice)) return;
    if (choice === "rename" || choice === "move") {
      const field = choice === "rename" ? "title" : "project";
      editValue.set(field === "title" ? untracked(title) : untracked(project) ?? "");
      editing.set(field);
    } else if (choice === "kind") await chooseKind();
    else if (choice === "with") await moveTo();
    else if (choice === "alone") await save("with", "", "Shown on its own");
    else if (choice === "log") props.nav.push({ name: "workDetail", workId: props.workId, process: true });
    else if (choice?.startsWith("action:")) {
      const kind = choice.slice("action:".length);
      const action = untracked(moves).find((a) => a.kind === kind);
      const current = untracked(slip);
      if (action && current) await runWorkAction(action, current, context());
    }
  };
  const saveEdit = () => {
    const field = untracked(editing);
    if (!field) return;
    editing.set(null);
    void save(field, untracked(editValue), field === "title" ? "Renamed" : "Moved");
  };
  // Back from what a chip opened (a file, a folder): the focus returns to that chip, where the person left.
  let away = false;
  effect(() => {
    const top = props.nav.routes().at(-1) as { name?: string; workId?: string; process?: boolean } | undefined;
    const here = top?.name === "workDetail" && top.workId === props.workId && Boolean(top.process) === Boolean(props.process);
    untracked(() => {
      if (!here) away = true;
      else if (away) {
        away = false;
        setTimeout(returnFocus, 0);
      }
    });
  });
  // The nav bar names the Work once its display title has scrolled away (SPEC §11).
  const titleAway = signal(false);
  // An answer or a move lands in the thread: the page stays and reads the Work again.
  const context = (): ActionContext => ({ links: props.links, done: () => read() });

  // What the Work produced, and where each opens.
  const deliverables = computed(() => detail()?.deliverables ?? [], { equals: sameContent });
  const viewing = signal<string | null>(null);
  const pictures = computed(() => deliverablePictures(deliverables()), { equals: (a, b) => a.length === b.length && a.every((p, i) => p.key === b[i]!.key) });
  const files$ = brainFiles((message) => say(message, { failed: true }));
  const open: DeliverableOpen = {
    picture: (path) => viewing.set(`deliverable:${path}`),
    file: (path) => openChatPath(path, files$),
    folder: (workspacePath) => push({ name: "files-workspace", trail: workspaceTrail(workspacePath), hostSession: brainHostIdentity() ?? undefined }),
    url: (url) => openDeliverableUrl(url, () => say("Could not open the link.", { failed: true })),
    remote: openOnComputer,
    unpinned: (name) => say(`This file is on ${name || "another computer"}`, { detail: "Mewla didn't keep which computer of that name, so it can't open it here." }),
  };
  const sessionIds = () => {
    const s = slip();
    if (s) return [s.sessionId, ...(s.workerSessions ?? []).map((w) => w.session_id)].filter((id): id is string => Boolean(id));
    return (closed()?.worker_sessions ?? []).map((w) => w.session_id);
  };
  const workFile = (): WorkFileCard | undefined => {
    const item = workFileOfWork({ workId: props.workId, runId: slip()?.calendar?.runId, sessionIds: sessionIds() });
    return item ? { name: item.path.split("/").pop() ?? "Work file", at: item.mtime, open: () => props.nav.push({ name: "workFile", id: item.id }) } : undefined;
  };

  // The thread: its items from the computer, what is opened kept while the page lives, the Workers running now at its foot.
  const opened = createOpened();
  const allShown = signal(false);
  const linked = createReplyLinks(brainHostIdentity);
  const openSession = (sessionId: string) => {
    const line = untracked(workerLines).find((l) => l.sessionId === sessionId);
    if (line) openWorkerLine(line, props.links.openSession);
    else props.links.openSession(sessionId);
  };
  const handlers: WorkThreadHandlers = {
    openSession,
    openLink: (url) => {
      const work = workLinkId(url);
      if (work) return work === props.workId ? undefined : push({ name: "workDetail", workId: work });
      openChatLink(url, files$);
    },
    linkify: (body) => linked(body, false),
    agentOf: (sessionId) => {
      const line = workerLines().find((l) => l.sessionId === sessionId);
      return line ? { kind: line.agent, flavor: line.flavor } : undefined;
    },
    canOpen: reachableId,
  };

  // The ink dot is for running Work only; Queued, Waiting, Back and the like say their word with no dot.
  const dot = (): "seal" | "live" | null => (!slip() || slip()!.closed ? null : slip()!.group === "needs" ? "seal" : slip()!.group === "running" ? "live" : null);
  const isClosed = () => !slip() || Boolean(slip()!.closed);
  // The outcomes as the judge keeps them: the slip's while it is open (it moves with each snapshot), else the page's read.
  const progress = () => slip()?.progress ?? detail()?.progress;
  const count = () => outcomeCount(progress());
  const fraction = () => { const steps = count(); return steps ? `${steps.done}/${steps.total}` : ""; };
  const outcomes = computed(() => progressOutcomes(progress()), { equals: sameContent });
  const closedStatus = (): "done" | "cancelled" | undefined => {
    const status = closed()?.status ?? (slip()?.closed ? detail()?.status ?? "done" : undefined);
    return status === "cancelled" ? "cancelled" : status ? "done" : undefined;
  };
  // A closed Work is Done only when every outcome is; one unmet reads Closed.
  const stateWord = () => (closedStatus() === "done" ? closedWord(outcomes()) : slip() ? slip()!.statusLabel : CLOSED_STATUS[closed()?.status ?? "done"] ?? "Closed");
  // Since it began waiting, else since its first Worker joined; never updated_at, which moves on every sync.
  const startedAt = () => slip()?.attentionSince ?? (slip()?.workerSessions ?? []).map((w) => w.joined_at).filter(Boolean).sort()[0];
  // How long it has run while it runs ("2h 36m"), since when it waits ("since 3:54 PM"), when it ended.
  const end = () => {
    if (isClosed()) return when(closed()?.updated_at ?? slip()?.updatedAt);
    if (slip()!.group === "running") return elapsedShort(startedAt() ? Date.parse(startedAt()!) : undefined, elapsedNow());
    const at = when(startedAt());
    return at ? `since ${at}` : "";
  };
  // The Worker whose screen the ask may need (a sign-in it left open): its live one, else its only one.
  const askWorker = () => slip()?.sessionId ?? (workerLines().length === 1 ? workerLines()[0]!.sessionId : undefined);
  const calendar = () => {
    const s = slip();
    return s?.calendar && s.calendarLink ? { label: s.calendarLink, open: () => props.links.openCalendarItem(s.calendar!.itemId, s.calendar!.runId || undefined) } : undefined;
  };

  // What is opened in the head, kept on the page: the head is drawn again whenever the slip moves (a snapshot, the clock).
  const workersOpen = signal(false);
  const questionWhole = signal(false);
  const doneOpen = signal(false);
  const detailsOpen = signal(false);

  // Process in place under the outcomes: open or closed as the person left it on this Work (this session only).
  const processIsOpen = remembered(processOpen, props.workId);
  const processEarlier = remembered(earlierOpen, props.workId);
  const runningLines = computed(() => workerLines().filter((line) => line.state === "running"), { equals: sameWorkWorkerLines });
  const process = computed(() =>
    processRows({
      shown: detail()?.shown, thread: detail()?.thread ?? [], deliverables: deliverables(), created: detail()?.created_at,
      live: runningLines().map((line) => ({ session: line.sessionId, since: line.since, name: line.name })),
    }), { equals: sameContent });
  // What Brain or a Worker made that no outcome shown names.
  const unclaimed = computed(() => unclaimedDeliverables(outcomes(), deliverables(), doneOpen()), { equals: sameContent });
  const stepOpen = signal<ProcessRow | null>(null);
  const stepReport = () => (stepOpen() ? reportOf(stepOpen()!, detail()?.thread ?? []) : undefined);
  // A link pressed in the step's sheet closes it, so Back from the file returns to the page.
  const sheetLinks: TextLinks = { linkify: handlers.linkify, openLink: (url) => { stepOpen.set(null); handlers.openLink(url); } };
  const stepSession = () => {
    const row = stepOpen();
    return row && row.type !== "live" ? row.session : undefined;
  };
  const processHandlers: ProcessHandlers = {
    openLink: handlers.openLink,
    linkify: handlers.linkify,
    openRow: (row) => stepOpen.set(row),
    openSession,
    deliverable: open,
    agentOf: (sessionId) => workerLines().find((line) => line.sessionId === sessionId),
    hasSession: (sessionId) => Boolean(sessionId && workerLines().some((line) => line.sessionId === sessionId && reachable(line))),
  };
  // What the page grows or shrinks under (Process opening, Earlier folding) keeps the pressed row where it was on screen.
  const hold = (node: () => ViewRef | null, change: () => void) => {
    const view = node();
    const bar = scroll;
    if (!view || !bar) return change();
    void view.measure().then((before) => {
      change();
      if (!before) return;
      setTimeout(() => {
        void view.measure().then((after) => {
          const moved = after ? after.pagePosition.y - before.pagePosition.y : 0;
          if (Math.abs(moved) > 1) bar.scrollTo({ y: Math.max(0, scrollY + moved), animated: false });
        });
      }, 50);
    }, () => change());
  };
  let scroll: ScrollRef | null = null;
  let scrollY = 0;

  /** What Brain asks, when it asks: the page's one accent. */
  const ask$ = () => (
    <If when={slip()?.question && !isClosed()}>
      <Ask slip={() => slip()!} answers={answers} worker={askWorker} whole={questionWhole} onAnswer={(action) => void runWorkAction(action, slip()!, context())} links={handlers} />
    </If>
  );

  const leadMoves = () => (
    <If when={slip() && lead().length}><View testID="work-moves" class="mt-3 flex-row flex-wrap gap-2 px-1">
        {lead().map((action) => (
          <Button testID={actionTestID(action)} disabled={actionOff(action, slip()!)} onPress={() => void runWorkAction(action, slip()!, context())} hitSlop={{ top: 2, bottom: 2 }}
            class="h-[40px] flex-row items-center rounded-full bg-primary px-4 active:opacity-80 disabled:opacity-40">
            <Text class="text-sub font-semibold text-primary-foreground">{actionBusy(action, slip()!) ? "…" : action.label}</Text>
          </Button>
        ))}
      </View></If>
  );

  const resultWorkers = () => workerLines().map((line) => ({ sessionId: line.sessionId, name: line.name, state: line.state }));
  const head = (process: boolean) => (
    <Head project={process ? project : () => slip()?.shownProject ?? closed()?.shown?.project} calendar={calendar} thing={() => (process ? undefined : thing())} title={title} dot={dot} done={() => closedStatus() === "done"} state={stateWord} end={end}
      workers={process ? workerLines : runningLines} workersOpen={workersOpen} onOpen={openSession} reachable={reachable} />
  );
  const placed = () => {
    const row = rowOfWork(workList(), props.workId);
    return row?.parts?.find((part) => part.id === props.workId) ?? row;
  };
  const condition = () => {
    const row = placed();
    if (!row) return "";
    if (sectionOf(workList(), props.workId) === "waiting") return row.line || row.state || row.condition;
    return row.condition;
  };
  const check = () => waitDay(placed()?.until, clock().now, clock());
  const devices = computed(() => {
    const devices = new Map<string, { key?: string; name: string }>();
    const here = current();
    for (const line of workerLines()) {
      if (line.where) devices.set(line.where.daemonId || `session:${line.sessionId}`, { key: line.where.daemonId, name: line.where.name });
      else if (here && line.listed && !line.sessionId.startsWith("rw-")) devices.set(serverKey(here), { key: serverKey(here), name: here.name });
    }
    return [...devices.values()];
  });
  // The list limits long secondary text to two lines. Keep the whole
  // authored line and the live reports available even with a checklist.
  const fullLines = computed(() => {
    const row = placed();
    const texts = [row?.state, row?.line, row?.condition, ...runningLines().map((line) => line.summary)];
    return [...new Set(texts.filter((text): text is string => Boolean(text && text !== condition() && text !== title())))];
  });
  const page = () => (
    <View>
      <View class="flex-row items-start">
        <View class="min-w-0 flex-1">{head(false)}</View>
        <If when={count()}><View class="mt-4 flex-row items-center gap-1.5" accessible accessibilityLabel={`${fraction()} steps complete`}>
          <If when={count()}>{(value) => <ProgressHalo mark={value} size={21} />}</If>
          <Text testID="work-steps" class="text-body font-semibold">{fraction()}</Text>
        </View></If>
      </View>
      <If when={condition() || check()}><View class="mt-2 gap-1 px-1">
        <If when={condition()}><Text class="text-sub text-muted-foreground">{condition()}</Text></If>
        <If when={check()}><Text class="text-sub text-muted-foreground">{`Next check · ${check()}`}</Text></If>
      </View></If>
      {ask$()}
      {/* No outcomes judged yet: what it is for and what came back, read before the decision under it. */}
      <If when={detail() && !outcomes().length}>
        <WorkResult objective={() => detail()?.objective} thread={() => detail()?.thread ?? []} running={() => runningLines().map((line) => ({ name: line.name, summary: line.summary }))}
          workers={resultWorkers}
          deliverables={deliverables} file={workFile} project={project} load={loadPicture} open={open} opened={opened} handlers={handlers} />
      </If>
      {leadMoves()}
      <Notice />
      <OutcomeList outcomes={outcomes} deliverables={deliverables} doneOpen={doneOpen} load={loadPicture} open={open} links={handlers} />
      {/* With outcomes: the latest report and the files no outcome names, under the checklist and before Process. */}
      <If when={detail() && outcomes().length}>
        <WorkReport thread={() => detail()?.thread ?? []} workers={resultWorkers} deliverables={unclaimed}
          file={workFile} project={project} load={loadPicture} open={open} opened={opened} handlers={handlers} />
      </If>
      <If when={detail()}><View class="mt-4 overflow-hidden rounded-(--radius-group) bg-card px-3">
      <If when={process().rows.length}><ProcessSection rows={() => process().rows} mode={() => process().mode} open={processIsOpen} earlier={processEarlier} handlers={processHandlers} hold={hold} /></If>
        <Button testID="work-details" accessibilityLabel="Details" accessibilityState={{ expanded: detailsOpen() }} onPress={() => detailsOpen.set(!detailsOpen())}
          class="min-h-[50px] flex-row items-center gap-3 px-1 active:opacity-70">
          <Icon name="sessions" size={20} /><Text class="flex-1 text-body">Details</Text><Icon name={detailsOpen() ? "chevron-up" : "chevron-down"} size={16} />
        </Button>
        <If when={detailsOpen()}>
          <If when={detail()?.objective}><View selectable class="px-1 pb-2"><LinkedText text={detail()?.objective ?? ""} links={handlers} class="text-sub text-muted-foreground" /></View></If>
          <Each of={fullLines()}>{(line) => <View selectable class="px-1 pb-2"><Text testID="work-full-line" class={`text-sub text-muted-foreground ${SELECTION}`}>{line()}</Text></View>}</Each>
          <If when={devices().length}>
            <View class="px-1 pt-2"><Text role="header" class="text-caption font-semibold text-muted-foreground">Devices</Text></View>
            <Each of={devices()}>{(device) => <Button testID="work-device" onPress={() => { const key = device().key; push(key ? { name: "peer", key } : { name: "computer" }); }}
              class="min-h-[48px] flex-row items-center gap-3 px-1 py-2 active:opacity-70 focus-visible:ring-2 focus-visible:ring-ring">
              <Icon name="desktop" size={18} tone="soft" />
              <Text class="min-w-0 flex-1 text-sub">{device().name}</Text>
              <Icon name="chevron-right" size={16} tone="faint" />
            </Button>}</Each>
          </If>
          <If when={workerLines().length}>
            <View class="px-1 pt-2"><Text role="header" class="text-caption font-semibold text-muted-foreground">Sessions</Text></View>
            <WorkersList lines={workerLines} project={project} onOpen={openSession} reachable={reachable} />
          </If>
          <Button testID="work-full-log" onPress={() => props.nav.push({ name: "workDetail", workId: props.workId, process: true })} class="min-h-[48px] flex-row items-center justify-between px-1 active:opacity-70">
            <Text class="text-body">Full log</Text><Icon name="chevron-right" size={16} />
          </Button>
        </If>
      </View></If>
    </View>
  );
  // Process: the Work's thread as it was, with its Workers and everything it produced.
  const processPage = () => (
    <View>
      {head(true)}
      <Notice />
      <DeliverableRow deliverables={deliverables} file={workFile} project={project} load={loadPicture} open={open} />
      <WorkThread items={() => detail()?.thread ?? []} opened={opened} handlers={handlers} allShown={allShown} />
    </View>
  );
  const body = () => (props.process ? processPage() : page());
  // ⋯ made once, here: made in the page's props, each read of them made another, and the menu's anchor was a copy never
  // mounted, so the popover opened at the window's top left (owner 12-17).
  const more = (
    <If when={isMacApp()} else={<If when={slip() || closed()}><Button ref={menuAnchor.ref} testID="work-menu" accessibilityLabel="Work menu" onPress={() => void menu()} class="size-[44px] items-center justify-center rounded-full active:bg-accent">
        <Icon name="more-horizontal" size={22} tone="ink" />
      </Button></If>}><If when={hasMenu()}><MoreAction ref={menuAnchor.ref} testID="work-menu" label="Work menu" onPress={() => void menu()} /></If></If>
  );

  return (
    <NavPage title={props.process ? "Full log" : titleAway() ? title() : ""} testID={props.process ? "work-log-page" : "work-detail"} capsuleUnder
      // Mewla for Mac's bar (client/DESIGN.md "The strip"; owner 12-17): the title is always there, plain; the Work menu is
      // ⋯ at the far right while it has one (the bar's right-click opens it too).
      {...(isMacApp() ? {
        headerTitle: <Text role="header" class={`min-w-0 shrink ${headerSize().name} text-foreground line-clamp-1`}>{props.process ? "Full log" : title()}</Text>,
        headerRight: more,
        headerMenu: () => void (untracked(hasMenu) && menu()),
      } : { headerRight: more })}>
      <PictureViewer pictures={pictures} open={viewing} load={loadPicture} />
      <View class="flex-1 bg-background">
        <Scroll ref={(node) => { scroll = node; }} keyboardShouldPersistTaps="handled" class="flex-1" contentClass="px-4 pt-2" contentStyle={{ paddingTop: capsuleScrollTop() ? capsuleScrollTop() + 8 : undefined, paddingBottom: 32 }}
          onScroll={(e) => { scrollY = e.offset.y; titleAway.set(e.offset.y > DISPLAY_TITLE_AWAY); }} scrollEventThrottle={64}>
          <If when={slip()} else={<If when={closed()} else={<If when={failure() || connection() !== "connected"}><If when={!missing()}
              else={<EmptyState testID="work-missing" icon="document" tone="soft" title="This Work no longer exists" />}>
              <If when={failure()} else={<EmptyState testID="work-offline" icon="cloud-offline" tone="soft" title="This Work is no longer open" />}>
                <EmptyState testID="work-failed" icon="alert-circle" tone="soft" title="Couldn't read this Work" action="Try again" onAction={readAgain} />
              </If>
            </If></If>}>{body()}</If>}>{body()}</If>
        </Scroll>
        {/* Where the composer was: Brain's chat with this Work attached, open or done (Brain decides what a done one needs). */}
        <If when={slip() || closed()}><View testID="work-foot" class="px-4 pt-2" style={{ paddingBottom: 12 + bottomBarInset() }}>
            <Button testID="work-ask-brain" accessibilityLabel="Ask Brain about this Work" onPress={askBrain}
              class="h-[48px] flex-row items-center justify-center gap-2 rounded-full bg-card active:opacity-70">
              <Icon name="brain" size={18} tone="ink" />
              <Text class="text-body font-semibold">Ask Brain</Text>
            </Button>
          </View></If>
      </View>
      <AppSheet open={stepOpen() !== null} onOpenChange={({ open: isOpen }) => { if (!isOpen) stepOpen.set(null); }} popupClass="rounded-t-(--radius-sheet) bg-background py-4 gap-3" sidePadding={16} backdropClass="bg-black/40">
        <If when={stepOpen()}>{(row) => <View testID="work-step-sheet" class="gap-3 pb-6">
            <View selectable><LinkedText text={rowTitle(row())} links={sheetLinks} class="text-body font-semibold" /></View>
            <If when={row().type === "round" && (row() as Extract<ProcessRow, { type: "round" }>).note}><View selectable><LinkedText text={(row() as Extract<ProcessRow, { type: "round" }>).note!} links={sheetLinks} class="text-sub text-muted-foreground" /></View></If>
            <If when={stepReport()}><View testID="work-step-report" selectable class="gap-1 rounded-(--radius-control) bg-card px-3 py-2.5">
                <Text class="text-caption text-muted-foreground">Worker's report</Text>
                <LinkedText text={stepReport()!.text ?? ""} links={sheetLinks} class="text-caption" />
              </View></If>
            <If when={stepSession() && processHandlers.hasSession(stepSession())}><View class="flex-row">
                <Button testID="work-step-session" onPress={() => { const id = stepSession()!; stepOpen.set(null); openSession(id); }} class="h-[44px] justify-center rounded-full bg-primary px-5 active:opacity-80">
                  <Text class="text-body font-semibold text-primary-foreground">Open Session</Text>
                </Button>
              </View></If>
          </View>}</If>
      </AppSheet>
      <EditSheet copy={() => (editing() ? EDIT_COPY[editing()!] : null)} value={editValue} placeholder={() => (editing() === "title" ? "Named by Mewla" : "Chosen by Mewla")} onCancel={() => editing.set(null)} onSave={saveEdit} />
    </NavPage>
  );
}

