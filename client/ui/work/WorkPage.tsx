import { elapsedNow } from "../kit/elapsedClock";
import { cleanup, computed, effect, Scroll, signal, Text, untracked, View } from "nsh";
import type { JSX, Signal } from "nsh";
import { Button, Input } from "nsh/base";
import { capsuleScrollTop, NavPage } from "../shell/NavPage";
import type { NavStackState } from "nsh/base";
import { markWorkRead, setWorkShown, WORK_KINDS, WORK_MISSING, workAction, workDetail, type WorkShownField } from "../../core/work/brainWork";
import { kindLabel } from "../../core/stats/insight";
import type { BrainWorkDetail, BrainWorkStatus } from "../../core/work/types";
import { workDetailWorkerRow, workProject, workWorkerLines, type WorkWorkerLine } from "../../core/work/workers";
import { deliverablePictures } from "../../core/work/thread";
import { progressBackLine } from "../../core/work/judgedProgress";
import { RowEnd, RowHair, RowText, RowTile } from "../tray/rowParts";
import {
  BRAIN_WORK_SNOOZE_SECONDS, brainWorkActions, brainWorkAskDraft, brainWorkUserAction, type BrainWorkAction,
} from "../../core/work/actions";
import { mergedWorkers, type BrainWorkSlip } from "../../core/work/surface";
import { ProgressHalo } from "../kit/ProgressHalo";
import { AgentIcon } from "../icons/AgentIcon";
import { SELECTION, WorkerScreenButton } from "../chat/TimelineRows";
import { clock } from "../calendar/clock";
import { createAttachmentUploads } from "../more/files/upload";
import { brain, brainDraft, brainThread, connection, current, currentTransport, workers } from "../session";
import { Composer, createComposerText, writeIntoDraft } from "../chat/Composer";
import type { ComposerAttach } from "../chat/Attach";
import { workFileOfWork, workSurface } from "./state";
import { Icon } from "../kit/Icon";
import { delayed } from "../kit/wait";
import { choiceList, ChoiceMark, ChoiceRow, type ChoiceList } from "../kit/ChoiceRow";
import { haptic } from "../shell/haptics";
import { Caption, DISPLAY_TITLE_AWAY, EmptyState } from "../kit/kit";
import { AttachmentTray } from "../more/files/Attachments";
import { showAlert } from "../shell/alert";
import { bottomBarInset } from "../shell/below";
import { createMenuAnchor, showMenu, type MenuItem } from "../kit/Menu";
import { FileDrop } from "../chat/FileDrop";
import { attachIncoming, type IncomingFiles } from "../more/files/incoming";
import { markNewestUploads } from "../more/files/newestUploads";
import { AppSheet } from "../shell/AppSheet";
import { openWorkerLine } from "./links";
import { chatImage } from "../chat/assets";
import { PictureViewer } from "../chat/PictureViewer";
import { brainFiles, brainHostIdentity, openChatLink, openChatPath } from "../chat/links";
import { createReplyLinks } from "../chat/chatFileLinks";
import { workLinkId } from "../../core/timeline/workHeaders";
import { push } from "../shell/nav";
import { listDetail } from "../shell/layout";
import { DeliverableRail, DeliverableStrip, openDeliverableUrl, type DeliverableOpen, type WorkFileCard } from "./Deliverables";
import { createOpened, WorkThread, type LiveWorker, type WorkThreadHandlers } from "./WorkThread";

/** Where the Work pages lead outside themselves: a Session, the Calendar, Brain's composer. */
export interface WorkLinks {
  openSession(sessionId: string): void;
  /** The item, and its run when the Work came from one (v0.3.1's Calendar origin link). */
  openCalendarItem(itemId: string, runId?: string): void;
  /** "Ask Brain about this": Brain's composer with the Work quoted, never sent. */
  askBrain(text: string): void;
}

/** The action in flight ("<workId>:<kind>:<text>"): its button waits, the Work's others are off. */
const busy = signal("");
/** What the last action did, under the head: "Sent to Brain", or why it failed. */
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
  /** The reply box's words and files, on the Work's page. */
  reply?: { text: string; attachments: readonly unknown[] };
  /** After an action went through: the page stays and reads the Work again. */
  done(): void;
}

/** One action of a Work, from its page: asks first when it cannot be undone, then tells Brain. */
async function runWorkAction(action: BrainWorkAction, slip: BrainWorkSlip, context: ActionContext): Promise<boolean> {
  const transport = currentTransport();
  if (action.kind === "ask") return context.links.askBrain(brainWorkAskDraft(slip)), false;
  if (action.kind === "open") return slip.sessionId ? context.links.openSession(slip.sessionId) : undefined, false;
  if (action.kind === "read") {
    if (transport) markWorkRead(transport, slip.workId);
    context.done();
    return true;
  }
  const words = context.reply?.text.trim() ?? "";
  if (action.kind === "reply" && !words && !context.reply?.attachments.length) return false;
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
    const text = action.kind === "answer" ? action.text : action.kind === "reply" ? words : undefined;
    const result = await workAction(transport, slip.workId, kind, {
      text,
      attachments: action.kind === "reply" ? context.reply?.attachments : undefined,
      snoozeSeconds: kind === "snooze" ? BRAIN_WORK_SNOOZE_SECONDS : undefined,
    });
    if (kind === "reply") {
      if (result.admission === "uncertain") say("Sent, but Brain may not have it", { detail: "Check Brain's chat before sending again." });
      else say("Sent to Brain");
    } else if (action.kind !== "answer") say(action.kind === "stop" ? `Stopped “${slip.title}”` : SAID[action.kind] ?? "Done");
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
  return Boolean(busy() && busy().startsWith(`${slip.workId}:`)) || (connection() !== "connected" && action.kind !== "ask" && action.kind !== "open");
}
const actionTestID = (action: BrainWorkAction) => `work-action-${action.kind}${action.text ? `-${action.text}` : ""}`;
const actionBusy = (action: BrainWorkAction, slip: BrainWorkSlip) => busy() === `${slip.workId}:${action.kind}:${action.text ?? ""}`;

/** An answer to what the Work asks: a row of its request card, with a circle; Brain's pick wears the request card's tag. */
function AnswerRow(props: { action: BrainWorkAction; slip: () => BrainWorkSlip; list: ChoiceList; onPress: () => void }) {
  // Not optimistic (SPEC §16.2 pattern 8): the press, then the ring in the row's circle after `wait.quiet`.
  const ring = delayed(() => actionBusy(props.action, props.slip()));
  return (
    <ChoiceRow list={props.list} testID={actionTestID(props.action)} disabled={actionOff(props.action, props.slip())} busy={actionBusy(props.action, props.slip())} onPress={props.onPress} class="min-h-[52px]">
      <Text class="min-w-0 flex-1 text-body">{props.action.label}</Text>
      <If when={props.action.pick}><Text testID="work-pick" class="text-caption text-muted-foreground">Brain's pick</Text></If>
      <ChoiceMark busy={ring()} pick={props.action.pick} label={props.action.label} />
    </ChoiceRow>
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

/** "since 13:20" today, "since Nov 10" before. */
function since(at: string | undefined): string {
  const ms = at ? Date.parse(at) : NaN;
  if (!Number.isFinite(ms)) return "";
  const c = clock();
  const zone = c.zones.device;
  return `since ${c.zones.dateKey(ms, zone) === c.zones.dateKey(c.now, zone) ? c.format.time(ms, zone) : c.format.shortDate(ms, zone)}`;
}

/**
 * The head's top (design A, owner 12-08): the eyebrow "Work · {project}", the title at display size with the
 * progress ring at its right, then the state line (a red dot and Needs you, a live dot and the running word, or a
 * check and Done; then "· since 13:20").
 */
function TopBlock(props: { project: () => string | undefined; title: () => string; dot: () => "seal" | "live" | null; done: () => boolean; state: () => string; since: () => string; ring?: () => JSX.Element }) {
  return (
    <View class="gap-1 px-1 pb-1 pt-3">
      <Caption testID="work-eyebrow" text={["Work", props.project()].filter(Boolean).join(" · ")} />
      <View class="flex-row items-start gap-3">
        <View selectable class="min-w-0 flex-1"><Text testID="work-title" role="header" class={`text-display font-bold tracking-display ${SELECTION}`}>{props.title()}</Text></View>
        {props.ring?.()}
      </View>
      <View testID="work-state" class="mt-1 flex-row items-center gap-2">
        <If when={props.dot()} else={<If when={props.done()}><Icon name="check" size={16} tone="soft" /></If>}><View class={`size-2 rounded-full ${props.dot() === "seal" ? "bg-seal" : "bg-foreground"}`} /></If>
        <Text class="min-w-0 flex-1 text-sub text-muted-foreground line-clamp-1">
          <Text class="font-semibold text-foreground">{props.state()}</Text>
          {props.since() ? ` · ${props.since()}` : ""}
        </Text>
      </View>
    </View>
  );
}

/**
 * What Brain asks (owner 2026-11-19, design A): first in the head, the question short and bold, the whole question
 * under it, then its answers, Brain's pick tagged; the screen a Worker left for the person is one tap from it.
 */
function Ask(props: { slip: () => BrainWorkSlip; answers: () => BrainWorkAction[]; worker: () => string | undefined; whole: Signal<boolean>; onAnswer: (action: BrainWorkAction) => void }) {
  const list = choiceList();
  const whole = props.whole;
  const short = () => props.slip().ask?.trim() || "";
  return (
    <View testID="work-ask" class="mt-3.5 overflow-hidden rounded-(--radius-group) bg-card">
      <View class="flex-row items-start gap-3 px-4 pb-2.5 pt-3.5">
        <View class="mt-2 size-2 rounded-full bg-seal" />
        <View selectable class="min-w-0 flex-1">
          <If when={short()} else={<Text testID="work-question" class={`text-body font-semibold ${SELECTION}`}>{props.slip().question!}</Text>}>
            <Text class={`text-body font-semibold ${SELECTION}`}>{short()}</Text>
            <Button testID="work-question-toggle" accessibilityLabel={whole() ? "Fold the question" : "Show the whole question"} onPress={() => whole.set(!whole())} class="mt-0.5 active:opacity-70">
              <Text testID="work-question" class={`text-sub text-muted-foreground ${whole() ? "" : "line-clamp-3"} ${SELECTION}`}>{props.slip().question!}</Text>
            </Button>
          </If>
        </View>
        <WorkerScreenButton worker={props.worker} />
      </View>
      {props.answers().map((action) => <AnswerRow action={action} slip={props.slip} list={list} onPress={() => props.onAnswer(action)} />)}
    </View>
  );
}

/**
 * The Workers in the head: their marks overlapped, the one that leads (running, else the newest) with what it does,
 * its state at the end; a tap opens the list, each row its Session.
 */
function WorkersRow(props: { lines: () => WorkWorkerLine[]; project: () => string | undefined; open: Signal<boolean>; onOpen: (sessionId: string) => void }) {
  const open = props.open;
  const rows = () => props.lines().map((line) => ({ line, row: workDetailWorkerRow(line, elapsedNow(), props.project()) }));
  const lead = () => rows().find((r) => r.line.state === "running") ?? rows()[rows().length - 1];
  return (
    <View>
      <Button testID="work-workers-row" accessibilityLabel={open() ? "Hide the Workers" : "Show the Workers"} onPress={() => open.set(!open())} class="min-h-[52px] flex-row items-center gap-2.5 px-4 py-2.5 active:bg-accent">
        <View class="flex-row">
          {props.lines().slice(0, 4).map((line, index) => (
            <View class={`size-[30px] items-center justify-center overflow-hidden rounded-full border-2 border-card bg-background ${index ? "-ml-2.5" : ""}`}><AgentIcon kind={line.agent} flavor={line.flavor} size={16} slot={26} bare /></View>
          ))}
        </View>
        <View class="min-w-0 flex-1">
          <Text class="text-sub font-semibold line-clamp-1">{lead()?.row.title ?? ""}</Text>
          <Text class="text-caption text-muted-foreground line-clamp-1">{lead()?.row.line ?? ""}</Text>
        </View>
        <If when={lead()}><RowEnd row={() => lead()!.row} /></If>
        <Icon name={open() ? "chevron-up" : "chevron-down"} size={16} tone="faint" />
      </Button>
      <If when={open()}><View testID="work-workers">
          {rows().map(({ line, row }, index, list) => (
            <Button testID="work-worker" accessibilityLabel={[row.title, row.line, row.end].filter(Boolean).join(", ")} disabled={!line.openable} onPress={() => openWorkerLine(line, props.onOpen)}
              class="min-h-[60px] flex-row items-center gap-3.5 border-t border-border px-4 py-2.5 active:bg-accent">
              <RowTile tile={() => row.tile} />
              <RowText row={() => row} />
              <RowEnd row={() => row} />
              <If when={!(index === list.length - 1)}><RowHair /></If>
            </Button>
          ))}
        </View></If>
    </View>
  );
}

/** One line of the head card: its label at the left (Now, Next, Ended), the judge's words beside it. */
function HeadLine(props: { testID: string; label: string; text: string; soft?: boolean; first: boolean }) {
  return (
    <View class={`flex-row gap-3 px-4 py-3 ${props.first ? "" : "border-t border-border"}`}>
      <Text class="w-[42px] text-caption font-semibold text-muted-foreground">{props.label}</Text>
      <View selectable class="min-w-0 flex-1"><Text testID={props.testID} class={`text-sub ${props.soft ? "text-muted-foreground" : ""} ${SELECTION}`}>{props.text}</Text></View>
    </View>
  );
}

/** What the edit sheet sets: the row's title (Rename) or its project (Move to project). */
const EDIT_COPY: Record<"title" | "project", { heading: string; note: string; button: string }> = {
  title: { heading: "Rename", note: "Your name for this Work. It stays as you write it; empty lets Mewla name it again.", button: "Rename" },
  project: { heading: "Move to project", note: "The project this Work is listed under. It stays as you write it; empty lets Mewla choose again.", button: "Move" },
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

export function WorkDetail(props: { workId: string; nav: NavStackState<any>; links: WorkLinks }) {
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
  // Works the person merged into this one: their Workers are listed here too.
  const mergedHere = () => workSurface().slips.filter((other) => other.mergedInto === props.workId && other.workId !== props.workId);
  const sessions = computed(() => new Map(workers().map((w) => [w.id, w] as const)));
  const workerLines = () => workWorkerLines(slip() ? mergedWorkers(slip()!, mergedHere()) : closed()?.worker_sessions, sessions());
  const project = () => workProject(slip()?.project, workerLines());
  // Opening a result that came back reads it, from whichever way it was opened (the tray, a card, a notification).
  let markedRead = false;
  effect(() => {
    const shown = slip();
    const transport = connection() === "connected" ? currentTransport() : null;
    if (markedRead || !shown?.unread || !transport) return;
    markedRead = true;
    markWorkRead(transport, shown.workId);
  });

  // A closed Work's title as its row read it: the person's or the judge's, else Brain's.
  const title = () => slip()?.title ?? (closed()?.shown?.title?.trim() || closed()?.title) ?? "";
  const actions = () => (slip() ? brainWorkActions(slip()!) : []);
  const answers = () => actions().filter((action) => action.kind === "answer");
  // Ask Brain about this is always there (it only fills Brain's composer); the table's own wording when it has one.
  const ask = (): BrainWorkAction => actions().find((action) => action.kind === "ask") ?? { kind: "ask", label: "Ask Brain about this" };
  // The decision a Work back from its Workers waits on (Accept), under the head; the other moves are in ⋯.
  const lead = () => actions().filter((action) => action.primary && action.kind !== "answer" && action.kind !== "reply" && action.kind !== "open" && action.kind !== "read" && action.kind !== "ask");
  const moves = () => actions().filter((action) => !action.primary && action.kind !== "answer" && action.kind !== "reply" && action.kind !== "ask" && action.kind !== "read" && action.kind !== "open");

  // ⋯: Rename, Move to project, Kind, Merge with…, then Ask Brain about this and the Work's moves (Snooze, Stop…).
  const menuAnchor = createMenuAnchor();
  const editing = signal<"title" | "project" | null>(null);
  const editValue = signal("");
  const mergeTargets = () => workSurface().slips.filter((other) => other.workId !== props.workId && !other.closed && !other.mergedInto);
  const menuItems = (): MenuItem[] => [
    { id: "rename", label: "Rename" },
    { id: "move", label: "Move to project" },
    // The kind Stats counts it under (the model names it; the person's choice stays theirs).
    { id: "kind", label: "Kind", value: kindLabel(detail()?.shown?.kind) || undefined },
    ...(slip()?.mergedInto ? [{ id: "unmerge", label: "Show on its own" }] : mergeTargets().length && !mergedHere().length ? [{ id: "merge", label: "Merge with…" }] : []),
    { id: "action:ask", label: ask().label },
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
  const merge = async () => {
    const targets = untracked(mergeTargets);
    const target = await showMenu({ title: "Show this Work under", items: targets.map((other) => ({ id: other.workId, label: other.title })), anchor: menuAnchor.node(), testID: "work-merge-popover" });
    if (target) await save("merged_into", target, "Merged");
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
    if (choice === "rename" || choice === "move") {
      const field = choice === "rename" ? "title" : "project";
      editValue.set(field === "title" ? untracked(title) : untracked(project) ?? "");
      editing.set(field);
    } else if (choice === "kind") await chooseKind();
    else if (choice === "merge") await merge();
    else if (choice === "unmerge") await save("merged_into", "", "Shown on its own");
    else if (choice?.startsWith("action:")) {
      const kind = choice.slice("action:".length);
      const action = kind === "ask" ? untracked(ask) : untracked(moves).find((a) => a.kind === kind);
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
  // The nav bar names the Work once its display title has scrolled away (SPEC §11).
  const titleAway = signal(false);
  // On screen while nothing is pushed over it: only then does the dock lift for the keyboard.
  const depth = untracked(() => props.nav.routes?.().length ?? 0);
  const shown = () => (props.nav.routes?.().length ?? depth) === depth;

  // The dock (SPEC §11): the shared composer, its words and files kept on this page only.
  const text = createComposerText(() => null);
  const files = createAttachmentUploads();
  markNewestUploads(files);
  // Leaving the page drops what was picked and stops an upload still going.
  cleanup(() => files.dispose());
  const attachFailure = signal("");
  // A reply or an answer lands in the thread: the page stays, reads the Work again, and the box empties.
  const context = (): ActionContext => ({
    links: props.links,
    reply: { text: text.text(), attachments: files.ready() },
    done: () => {
      text.clear();
      files.clear();
      read();
    },
  });
  // "+": Photos, Camera, Files on a phone, the file dialog elsewhere (chat/Attach.tsx); not while an action runs.
  const attach: ComposerAttach = {
    uploads: files,
    enabled: () => busy() === "" && connection() === "connected",
    onError: (message) => attachFailure.set(message),
  };
  // Pasted into the field or dropped on the page while it has the composer: chips, as picked ones.
  const attachDropped = (incoming: IncomingFiles) => {
    attachFailure.set("");
    void attachIncoming(files, incoming).catch((error) => attachFailure.set(error instanceof Error ? error.message : "Could not attach that file."));
  };
  const uploading = () => files.items().some((item) => item.status !== "ready");

  // What the Work produced, and where each opens.
  const deliverables = () => detail()?.deliverables ?? [];
  const viewing = signal<string | null>(null);
  const pictures = computed(() => deliverablePictures(deliverables()), { equals: (a, b) => a.length === b.length && a.every((p, i) => p.key === b[i]!.key) });
  const files$ = brainFiles((message) => say(message, { failed: true }));
  const open: DeliverableOpen = {
    picture: (path) => viewing.set(`deliverable:${path}`),
    file: (path) => openChatPath(path, files$),
    folder: (workspacePath) => push({ name: "files-workspace", trail: workspaceTrail(workspacePath), hostSession: brainHostIdentity() ?? undefined }),
    url: (url) => openDeliverableUrl(url, () => say("Could not open the link.", { failed: true })),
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
  };
  const live = (): LiveWorker[] => workerLines()
    .filter((line) => line.state === "running")
    .map((line) => {
      const row = workDetailWorkerRow(line, elapsedNow(), project());
      return { sessionId: line.sessionId, name: row.title, line: row.line || "Working", end: row.end ?? "", kind: line.agent, flavor: line.flavor };
    });

  // The ink dot is for running Work only; Queued, Waiting, Back and the like say their word with no dot.
  const dot = (): "seal" | "live" | null => (slip()!.group === "needs" ? "seal" : slip()!.group === "running" ? "live" : null);
  // "N running" while Workers run (SPEC §11), else the Work's own word.
  const stateWord = () => {
    const running = workerLines().filter((line) => line.state === "running").length;
    return slip()!.group === "running" && running ? `${running} running` : slip()!.statusLabel;
  };
  // Since it began waiting, else since its first Worker joined; never updated_at, which moves on every sync.
  const startedAt = () => slip()!.attentionSince ?? (slip()!.workerSessions ?? []).map((w) => w.joined_at).filter(Boolean).sort()[0];
  // The Worker whose screen the ask may need (a sign-in it left open): its live one, else its only one.
  const askWorker = () => slip()?.sessionId ?? (workerLines().length === 1 ? workerLines()[0]!.sessionId : undefined);
  // The dock is made once while the Work is open: snapshots and the clock rebuild the slip, never the field under a reply.
  const docked = computed(() => Boolean(slip() && !slip()!.closed));
  const nowLine = () => (slip()?.closed && slip()!.shownStatus !== "done" ? "" : slip()?.shownLine) || slip()?.summary || "";
  const endedLine = () => (closed()?.shown?.status === "done" ? closed()!.shown?.line?.trim() ?? "" : "");

  // The ring at the title's right: the Work's progress around its Worker's mark (Brain's with several or none).
  const ring = () => (
    <If when={slip()?.mark}>{(mark) => <View class="size-[52px] items-center justify-center">
        <View class="absolute" style={{ left: 0, top: 0 }}><ProgressHalo mark={() => mark()!} size={52} testID="work-progress-ring" /></View>
        <If when={workerLines().length === 1} else={<Icon name="brain" size={24} tone="ink" />}><AgentIcon kind={workerLines()[0]?.agent ?? "terminal"} flavor={workerLines()[0]?.flavor} size={24} /></If>
      </View>}</If>
  );

  // What is opened in the head, kept on the page: the head is drawn again whenever the slip moves (a snapshot, the clock).
  const workersOpen = signal(false);
  const questionWhole = signal(false);
  // Why the ring went back, when it did (SPEC §11 Progress): the judge's reason, in amber.
  const back = () => progressBackLine(slip()?.progress);
  const headCard = (lines: { testID: string; label: string; text: string; soft?: boolean }[]) => {
    const shownLines = lines.filter((line) => line.text);
    const calendar = slip()?.calendar && slip()?.calendarLink ? slip()! : undefined;
    return (
      <If when={shownLines.length || workerLines().length || calendar}><View testID="work-head-card" class="mt-3.5 overflow-hidden rounded-(--radius-group) bg-card">
          <If when={back()}><View testID="work-progress-back" class="min-h-[44px] flex-row items-center gap-3 border-b border-border px-4 py-2.5">
              <View class="w-[42px]"><View class="size-2 rounded-full bg-warning" /></View>
              <Text class="min-w-0 flex-1 text-sub font-semibold">{back()}</Text>
            </View></If>
          {shownLines.map((line, index) => <HeadLine testID={line.testID} label={line.label} text={line.text} soft={line.soft} first={index === 0} />)}
          <If when={workerLines().length}><View class={shownLines.length ? "border-t border-border" : ""}><WorkersRow lines={workerLines} project={project} open={workersOpen} onOpen={props.links.openSession} /></View></If>
          <If when={calendar}><Button testID="work-calendar-link" accessibilityLabel={`From Calendar: ${calendar!.calendarLink!}`} onPress={() => props.links.openCalendarItem(calendar!.calendar!.itemId, calendar!.calendar!.runId || undefined)}
              class={`min-h-[52px] flex-row items-center gap-3 px-4 active:bg-accent ${shownLines.length || workerLines().length ? "border-t border-border" : ""}`}>
              <Icon name="calendar" size={22} tone="soft" />
              <Text class="min-w-0 flex-1 text-sub line-clamp-1">{calendar!.calendarLink!}</Text>
              <Icon name="chevron-right" size={18} tone="faint" />
            </Button></If>
        </View></If>
    );
  };

  const openHead = () => (
    <View>
      <TopBlock project={project} title={title} dot={dot} done={() => Boolean(slip()!.closed)} state={stateWord} since={() => since(startedAt())} ring={ring} />
      <If when={slip()!.question}><Ask slip={() => slip()!} answers={answers} worker={askWorker} whole={questionWhole} onAnswer={(action) => void runWorkAction(action, slip()!, context())} /></If>
      {headCard([
        { testID: "work-summary", label: slip()!.closed ? "Ended" : "Now", text: slip()!.question ? "" : nowLine() },
        { testID: "work-next", label: "Next", text: slip()!.closed ? "" : slip()!.shownNext ?? "", soft: true },
      ])}
      <If when={lead().length}><View testID="work-moves" class="mt-3 flex-row flex-wrap gap-2">
          {lead().map((action) => (
            <Button testID={actionTestID(action)} disabled={actionOff(action, slip()!)} onPress={() => void runWorkAction(action, slip()!, context())} hitSlop={{ top: 2, bottom: 2 }}
              class="h-[40px] flex-row items-center rounded-full bg-primary px-4 active:opacity-80 disabled:opacity-40">
              <Text class="text-sub font-semibold text-primary-foreground">{actionBusy(action, slip()!) ? "…" : action.label}</Text>
            </Button>
          ))}
        </View></If>
      <Notice />
    </View>
  );

  const closedHead = () => (
    <View>
      <TopBlock project={project} title={title} dot={() => null} done={() => closed()!.status === "done"} state={() => CLOSED_STATUS[closed()!.status] ?? "Closed"} since={() => since(closed()!.updated_at)} />
      {headCard([{ testID: "work-summary", label: "Ended", text: endedLine() }])}
    </View>
  );

  const strip = () => <If when={!listDetail()}><DeliverableStrip deliverables={deliverables} file={workFile} load={loadPicture} open={open} /></If>;
  const thread = () => <WorkThread items={() => detail()?.thread ?? []} live={live} opened={opened} handlers={handlers} allShown={allShown} />;
  const page = (head: () => JSX.Element) => (
    <View class="flex-row items-start gap-6">
      <View class="min-w-0 flex-1" style={listDetail() ? { maxWidth: 640 } : undefined}>
        {head()}
        {strip()}
        {thread()}
      </View>
      <If when={listDetail()}><DeliverableRail deliverables={deliverables} file={workFile} load={loadPicture} open={open} /></If>
    </View>
  );

  return (
    <NavPage title={titleAway() ? title() : ""} testID="work-detail" capsuleUnder
      headerRight={<If when={slip()}><Button ref={menuAnchor.ref} testID="work-menu" accessibilityLabel="Work menu" onPress={() => void menu()} class="size-[44px] items-center justify-center rounded-full active:bg-accent">
          <Icon name="more-horizontal" size={22} tone="ink" />
        </Button></If>}>
      <PictureViewer pictures={pictures} open={viewing} load={loadPicture} />
      <FileDrop testID={`file-drop-work-${props.workId}`} class="flex-1 bg-background" onFiles={() => (docked() ? attachDropped : null)}>
        <Scroll keyboardShouldPersistTaps="handled" class="flex-1" contentClass="px-4 pt-2" contentStyle={{ paddingTop: capsuleScrollTop() ? capsuleScrollTop() + 8 : undefined, paddingBottom: 32 + (docked() ? 0 : bottomBarInset()) }}
          onScroll={(e) => titleAway.set(e.offset.y > DISPLAY_TITLE_AWAY)} scrollEventThrottle={64}>
          <If when={slip()} else={<If when={closed()} else={<If when={failure() || connection() !== "connected"}><If when={!missing()}
              else={<EmptyState testID="work-missing" icon="document" tone="soft" title="This Work no longer exists" />}>
              <If when={failure()} else={<EmptyState testID="work-offline" icon="cloud-offline" tone="soft" title="This Work is no longer open" />}>
                <EmptyState testID="work-failed" icon="alert-circle" tone="soft" title="Couldn't read this Work" action="Try again" onAction={readAgain} />
              </If>
            </If></If>}>{page(closedHead)}</If>}>{page(openHead)}</If>
        </Scroll>
        <If when={docked()}><Composer text={text} placeholder={slip()?.question ? "Reply about this Work" : "Tell Brain about this Work"} active={shown}
            canSend={() => !busy() && !uploading()} attached={() => files.ready().length > 0}
            onFiles={attachDropped}
            disabled={() => connection() !== "connected"} disabledReason={() => "Offline"}
            running={() => false} stopping={() => false} canStop={() => false} onStop={() => {}}
            onSend={() => {
              void runWorkAction({ kind: "reply", label: "Reply" }, slip()!, context());
              // Kept until Brain has it: the box empties then, and a failure leaves the words to send again.
              return false;
            }}
            attach={attach}>
            <If when={files.items().length}><AttachmentTray uploads={files} /></If>
            <If when={attachFailure()}><View class="px-3 pb-1.5"><Text class="text-sub text-muted-foreground">{attachFailure()}</Text></View></If>
          </Composer></If>
      </FileDrop>
      <AppSheet open={editing() !== null} onOpenChange={({ open: isOpen }) => { if (!isOpen) editing.set(null); }} popupClass="rounded-t-(--radius-sheet) bg-background py-4 gap-3" sidePadding={16} backdropClass="bg-black/40">
        <If when={editing()}>{(field) => <View class="gap-3 pb-6">
            <Text class="text-body font-semibold">{EDIT_COPY[field()].heading}</Text>
            <Text class="text-sub text-muted-foreground">{EDIT_COPY[field()].note}</Text>
            <Input testID="work-edit-input" value={editValue()} placeholder={field() === "title" ? title() : project() ?? ""} onChange={({ value }) => editValue.set(value)}
              class="rounded-xl border border-border bg-card px-3.5 py-2.5 text-body" />
            <View class="flex-row justify-end gap-4">
              <Button onPress={() => editing.set(null)}><Text class="text-body text-muted-foreground">Cancel</Text></Button>
              <Button testID="work-edit-save" onPress={saveEdit}><Text class="text-body font-semibold text-primary">{EDIT_COPY[field()].button}</Text></Button>
            </View>
          </View>}</If>
      </AppSheet>
    </NavPage>
  );
}

/** "Ask Brain about this": the quote joins Brain's composer, below anything typed there (SPEC §3.4). */
export function draftForBrain(text: string): void {
  writeIntoDraft(brainDraft(), text);
}
