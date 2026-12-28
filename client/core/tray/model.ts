/**
 * Home's state control and tray (soft-final SPEC §1.1–§1.3, §3.2): what needs you, what came back, what is in
 * progress, stuck or waiting, today and what is done, all from one pure model so the pill and its rows always agree.
 * Where a Work stands is the computer's to say (core/work/list.ts); a number is how many rows a section has.
 */
import type { BrainHostProblem, BrainSurface, BrainWorkerRef } from "../brain";
import { approvalAsk, approvalTitle, promptAsk, elapsedShort, isQuestionApproval, promptTitle, readableSummary } from "../sessions/activity";
import { listTime, sessionRowModel, withoutSessionId } from "../sessions/listRow";
import { agentKindFromProvider, workerWhere, type WorkerWhere } from "../sessions/workerPresentation";
import type { AgentKind, TerminalFlavor } from "../sessions/workerPresentation";
import type { Worker, WorkerApproval, WorkerPrompt } from "../sessions/workers";
import { questionTitle, type BrainAsk } from "../timeline/asks";
import { promptRequestKey } from "../timeline/types";
import { ringMark, SECTIONS, stuckFor, waitDay, type WorkList, type WorkListRow, type WorkSection } from "../work/list";
import { brainWorkSurface, workName } from "../work/surface";
import { brainProviderLabel } from "../brainMenu";
import type { ProgressMark } from "../work/judgedProgress";
import type { BrainCurrentWork } from "../work/types";

/** The app's connection to the current computer (ui/session `connection`). */
export type TrayConnection = "connected" | "connecting" | "waiting" | "idle";

/** Where a request's card lives, which decides what a tap on its tray row does (§1.1 "Row tap"). */
export type RequestWhere = "brain" | "session" | "work" | "alert" | "trigger";

/** A one-tap answer: only a plain yes/no approval of one command or permission has one (§1.1 "One-tap case"). */
export type OneTap =
  | { kind: "approval"; workerId: string; approvalId: string; optionId: string }
  | { kind: "prompt"; workerId: string; promptId: string; number: number };

/** One request: anything that waits for the person, one object with one state (§1.1). */
export interface TrayRequest {
  /** Stable while the request is open: the thread card and the tray row share it. */
  key: string;
  kind: "choice" | "prompt" | "approval" | "attention" | "work" | "ask" | "alert" | "trigger" | "grant";
  where: RequestWhere;
  /** The question, or what is asked ("Run git push?"). */
  title: string;
  /** Who asks: "Brain", a Session's title, a Work's title. */
  source: string;
  /**
   * What is asked, short (SPEC §11 Tray row, Needs you): the line under the source's name in the tray, the words of
   * a stacked row. A call reads as its tool row ("Run git push origin…"); a folder trust as "Trust this folder?".
   */
  ask?: string;
  /** A delegated Session's permission ask in words (`Worker.asking`): its card's heading. */
  says?: string;
  /**
   * What the person is asked, in full words: the title of its Needs you row, over whose it is (`source`). Absent on a
   * row that asks nothing (a failed Session, a Trigger): that one is named by what it is.
   */
  question?: string;
  /** The Session that asks (the Brain host for Brain's own prompts). */
  workerId?: string;
  workId?: string;
  /** What Brain asked in a reply (core/timeline/asks.ts): its row goes to that message. */
  askId?: string;
  itemId?: string;
  /** A Trigger whose watching stopped or whose firing nobody handled (core/triggers). */
  triggerId?: string;
  /** A permission card's grant: its row opens Settings › Permissions there, not the card (item 9: a card far up the
   * thread was never brought into view). */
  permission?: string;
  agent?: AgentKind;
  flavor?: TerminalFlavor;
  /** Approve on the row; absent sends the tap to the card ("Answer"). */
  oneTap?: OneTap;
  /** A Work's project (`shown.project`), for the tray's project filter. */
  project?: string;
  /** Something only the person can do, not a question: a hand, and "Open". */
  todo?: true;
  /** Nothing to answer in the row (a failed Session, a Trigger, an alert, a grant): its tag is "Open" and opens it (Brain 11-14). */
  opens?: true;
}

export type TrayTile =
  | { kind: "agent"; agent: AgentKind; flavor: TerminalFlavor }
  /** Brain's mark: a Work with several Workers or none. */
  | { kind: "brain" }
  | { kind: "calendar" }
  /** A result that came back; what waits; something only the person can do. */
  | { kind: "result" | "waiting" | "todo" }
  /** A Trigger's eye, as on the Calendar's Triggers row and page. */
  | { kind: "trigger" };

/** What a row opens. */
export type TrayTarget =
  | { open: "session"; workerId: string }
  | { open: "work"; workId: string }
  /** Several Works for one thing: the list of them. */
  | { open: "thing"; thing: string }
  | { open: "item"; itemId: string; sessionId?: string };

export interface TrayRow {
  key: string;
  title: string;
  /** What it is doing, in words (core/sessions/activity), never the terminal's text; "" for a one-line row. */
  line: string;
  /**
   * The end's soft text. The Work page: where it stands in a few words, or a wait's day. Elsewhere how long it has run
   * while live, else when it last changed; "" when nothing.
   */
  end: string;
  /** How many Works it is, after its title; absent for one. */
  count?: number;
  /** A live 8 pt ink dot before the end (All Sessions, Today). */
  live?: boolean;
  /** Waits for you (All Sessions; the tray lists it under Needs you instead): an 8 pt red dot. */
  needs?: boolean;
  tile: TrayTile;
  target: TrayTarget;
  /** News nobody has seen yet (an ink dot before the end). */
  unread?: boolean;
  /** A row in New: where it goes once seen, drawn as it is there; none when it is done. */
  once?: { section: "progress" | "stuck" | "waiting"; row: TrayRow };
  /** Done rows: 400-weight title, the time and a check. */
  done?: boolean;
  /** Today: already past (dimmed above the now line). */
  past?: boolean;
  /** Today: its wall-clock time, also while it runs (the Mac's time-first rows). */
  time?: string;
  /** A Work's judged progress (§11 Progress): In progress only; absent: none. */
  mark?: ProgressMark;
  /**
   * What a tap on the tile opens when it is not what the row opens: a Work its one Worker runs opens Work detail
   * from the row and that Worker's Session from its logo (owner 11-19 16:10).
   */
  tileTarget?: TrayTarget;
  /** A Work's project (`shown.project`), for the tray's project filter. */
  project?: string;
  /** The other computer its Worker runs on: the row's computer mark; absent for local Work. */
  where?: WorkerWhere;
}

/** A Calendar item of today, as the caller reads it with the phone's clock. */
export interface TrayTodayInput {
  id: string;
  title: string;
  /** Its wall-clock time on the row ("9:30 AM"). */
  time: string;
  at: number;
  running: boolean;
  /** The Session its newest run works in, when that Session is listed. */
  sessionId?: string;
}

export type StateDot = "seal" | "ink" | "ring" | "ok" | null;

export type StateKind = "none" | "quiet" | "working" | "running" | "needs" | "connecting" | "offline" | "pair" | "starting" | "cant_start";

/** The header's state control (§11 State control). */
export interface StateControlModel {
  kind: StateKind;
  words: string;
  dot: StateDot;
  /** Ink text, else soft. */
  ink: boolean;
  /** Pair again has no chevron: its tap goes straight to pairing. */
  chevron: boolean;
  /** "N need you" and "N in progress": the N. */
  count?: number;
  /** "N need you": how many are in progress beside. */
  running?: number;
}

/** The phone's Work button: how many rows are in progress (a ring), what waits for the person (a badge), and both in words for a screen reader. */
export interface WorkMark { running: number; badge: string; label: string }

/**
 * What the phone's Work button shows, or null while the state stops the person and is said in words (offline,
 * connecting, pair again, Brain starting or not starting). Requests known while it connects still wait, so they count.
 * Brain answering in its own chat is no Work: the chat and the cat show it.
 */
export function workMark(state: StateControlModel): WorkMark | null {
  const needs = state.kind === "needs" || state.kind === "connecting" ? state.count ?? 0 : 0;
  if (!needs && state.kind !== "quiet" && state.kind !== "working" && state.kind !== "running") return null;
  const running = state.kind === "running" ? state.count ?? 0 : state.running ?? 0;
  const says = needs && running ? `${running} in progress, ${state.words}` : state.words;
  return { running, badge: needs > 99 ? "99+" : needs ? String(needs) : "", label: `Work, ${says}` };
}

export type TrayNoticeAction = "try_again" | "details" | "pair_again" | "open_terminal" | "use_suggested" | "switch_executor";

/** The tray's first group when something is wrong (§11 Tray notice). */
export interface TrayNotice {
  kind: "offline" | "pair" | "cant_start";
  title: string;
  detail: string;
  /** Ink first. */
  actions: { id: TrayNoticeAction; label: string; executor?: string; worker?: string }[];
}

export interface TrayInput {
  hasServer: boolean;
  computerName: string;
  connection: TrayConnection;
  /** The phone found the computer forgot it (ui/more/settings/computers `currentIssue()`). */
  pairAgain: boolean;
  /** Why it can't connect, as the diagnosis names it ("Relay unreachable"), with when it was seen. */
  diagnosis?: string;
  /** Offline: when this phone last heard from the computer ("06:47", "Nov 30"), so the words say since when. */
  offlineSince?: string;
  surface: BrainSurface;
  hostProblem?: BrainHostProblem;
  /** Brain's host Session, when the computer has one open (`brain.host_worker.id`). */
  hostWorkerId?: string;
  /** Brain's thread offers the agent installs (Mewla for Mac, no agent on this Mac): it says why itself, so the tray
   * has no "Brain can't start" notice (its Switch executor has nothing to switch to). */
  installsOffered?: boolean;
  /** The current computer's Sessions; Brain's host is never among them. */
  workers: readonly Worker[];
  /** Brain's own host Session, for the prompts it is blocked on. */
  brainHost?: { id: string; prompt?: WorkerPrompt } | null;
  /** Brain's own turn is running (its reply is being written): the state is not "All quiet" meanwhile. */
  brainTurn?: boolean;
  /** The question Brain asked in its chat that is still pending (AskUserQuestion). */
  brainChoice?: { callId: string; question: string } | null;
  currentWork?: readonly BrainCurrentWork[];
  /** What Brain asked in its replies (`brain_snapshot.asks`). */
  asks?: readonly BrainAsk[];
  /** Where every Work stands (`workListOf`). */
  work?: WorkList;
  today: readonly TrayTodayInput[];
  /** Calendar alerts nobody answered (core/calendar/alerts `openAlerts`). */
  alerts: readonly { id: string; title: string }[];
  /** A Mac grant a Worker waits for (Brain's thread's permission card, `m-perm`), while it is open: it needs you. */
  grants?: readonly { id: string; title: string; reason: string; permission?: string }[];
  /** Triggers that need the person (core/triggers `triggersNeedingYou`): failing, or paused themselves. */
  triggers?: readonly { id: string; title: string; ask: string }[];
  /** Requests answered here that the computer has not cleared yet: sealed everywhere at once (§1.1). */
  answered?: ReadonlySet<string>;
  now: number;
}

export interface TrayModel {
  state: StateControlModel;
  notice: TrayNotice | null;
  /** The lists are last known: dimmed under the notice (offline, connecting, pair again). */
  dimmed: boolean;
  needs: TrayRequest[];
  /** New: what Brain told the person in Chat and they have not seen (ink dot), newest first. */
  fresh: TrayRow[];
  /** In progress: the person's own running Sessions, then the Work a Worker or Brain is on. The pill counts these. */
  progress: TrayRow[];
  /** Nobody took it up for a day. */
  stuck: TrayRow[];
  /** For someone, a date, or to be started; the earliest first. */
  waiting: TrayRow[];
  /** Each Work of a thing of several, as a row of its own: the thing has the one row above. */
  parts: TrayRow[];
  /** The projects of the open Work, most rows first; empty unless two or more have open Work. */
  projects: string[];
  today: TrayRow[];
  /** More of today than the three shown: the "Calendar ›" link says so. */
  todayCount: number;
  /** Done: what ended in the last week and the person's own ended Sessions, newest first; one collapsed row that opens in place. */
  done: TrayRow[];
}

/** Today's rows shown before "Calendar ›". */
export const TODAY_SHOWN = 3;

const NEGATIVE = /^(?:no|deny|reject|cancel|don'?t)\b/i;
const ALWAYS = /\b(?:always|don'?t ask|for this session|for all|remember)\b/i;

/** Approve on the row only for a plain yes/no of one command or permission. */
function approvalOneTap(workerId: string, approval: WorkerApproval): OneTap | undefined {
  if (approval.options.length !== 2) return undefined;
  const allow = approval.options.find((option) => option.scope === "once");
  const deny = approval.options.find((option) => option.scope === "deny");
  if (!allow || !deny || ALWAYS.test(allow.label)) return undefined;
  return { kind: "approval", workerId, approvalId: approval.id, optionId: allow.id };
}

function promptOneTap(workerId: string, prompt: WorkerPrompt): OneTap | undefined {
  if (prompt.kind === "choice" || prompt.kind === "plan" || prompt.kind === "signin") return undefined;
  const options = prompt.options ?? [];
  if (options.length !== 2) return undefined;
  const yes = options.find((option) => !NEGATIVE.test(option.label.trim()));
  const no = options.find((option) => NEGATIVE.test(option.label.trim()));
  if (!yes || !no || ALWAYS.test(yes.label)) return undefined;
  // A default on the negative answer is a destructive default: go to the card.
  if (no.selected) return undefined;
  return { kind: "prompt", workerId, promptId: prompt.id, number: yes.number };
}

/** What a prompt asks as its row's title: a question whole, a call in its tool row's words. */
function promptQuestion(prompt: WorkerPrompt): string {
  return prompt.kind === "choice" ? questionTitle(promptTitle(prompt)) : promptAsk(prompt);
}

function titleOf(worker: Worker): string {
  return sessionRowModel(worker).title || withoutSessionId(worker.name) || "Session";
}

/**
 * The open requests, oldest first as they arrived: Brain's own (its chat's question, the prompt its
 * Session is blocked on), each Session's (its reported decisions, else the prompt on its terminal,
 * else that it waits on you), the Work that waits on a decision and the unanswered calendar alerts.
 * A request of a Session that works for Brain's delegated Work shows in Brain's thread too, so its
 * row leads there; one of a Session the person started is only in that Session.
 */
export function requestsOf(input: Pick<TrayInput, "workers" | "brainHost" | "brainChoice" | "currentWork" | "asks" | "alerts" | "triggers" | "grants" | "answered" | "now">): TrayRequest[] {
  const out: TrayRequest[] = [];
  if (input.brainChoice) {
    out.push({ key: `brain-choice:${input.brainChoice.callId}`, kind: "choice", where: "brain", title: input.brainChoice.question || "Brain asks", ask: input.brainChoice.question || "Brain asks", question: questionTitle(input.brainChoice.question) || "Brain asks", source: "Brain", workerId: input.brainHost?.id });
  }
  const host = input.brainHost;
  if (host?.prompt && !(host.prompt.kind === "choice" && input.brainChoice && host.prompt.call_id === input.brainChoice.callId)) {
    out.push({ key: promptRequestKey(host.id, host.prompt), kind: "prompt", where: "brain", title: promptTitle(host.prompt), ask: promptAsk(host.prompt), question: promptQuestion(host.prompt), source: "Brain", workerId: host.id, oneTap: promptOneTap(host.id, host.prompt) });
  }
  for (const worker of input.workers) {
    const where: RequestWhere = worker.delegated ? "brain" : "session";
    const model = sessionRowModel(worker);
    const base = { where, source: titleOf(worker), workerId: worker.id, agent: model.kind, flavor: model.flavor };
    const decisions = (worker.approvals ?? []).filter((approval) => !isQuestionApproval(approval));
    // A permission reaches the person in words, not as its command. A delegated Session's has no one-tap: with
    // the command off the row, it is read on the card before it is allowed.
    const says = worker.asking;
    const words = says ? { title: says, ask: says, question: says, says } : undefined;
    if (decisions.length > 0) {
      for (const approval of decisions) out.push({ ...base, key: `approval:${worker.id}:${approval.id}`, kind: "approval", ...(words ?? { title: approvalTitle(approval), ask: approvalAsk(approval), question: approvalAsk(approval) }), oneTap: worker.delegated && words ? undefined : approvalOneTap(worker.id, approval) });
    } else if (worker.prompt) {
      out.push({ ...base, key: promptRequestKey(worker.id, worker.prompt), kind: "prompt", ...(words ?? { title: promptTitle(worker.prompt), ask: promptAsk(worker.prompt), question: promptQuestion(worker.prompt) }), oneTap: worker.delegated && words ? undefined : promptOneTap(worker.id, worker.prompt) });
    } else if (worker.needs_attention) {
      // Blocked on something the computer could not read: its card says "Open terminal".
      const said = readableSummary(worker.summary) || "Waiting for you";
      out.push({ ...base, key: `attention:${worker.id}`, kind: "attention", title: said, ask: said, ...(worker.status === "failed" ? { opens: true as const } : { question: said }) });
    }
  }
  for (const slip of brainWorkSurface(input.currentWork, workerRefs(input.workers), input.now).slips) {
    // Only Brain's question puts a Work here (owner 2026-11-19): never a row with nothing to answer.
    if (slip.group !== "needs" || !slip.question) continue;
    out.push({ key: `work:${slip.workId}`, kind: "work", where: "work", title: slip.question, ask: slip.ask ?? slip.question, question: slip.ask ?? questionTitle(slip.question), source: slip.title, workId: slip.workId, project: slip.shownProject });
  }
  for (const ask of input.asks ?? []) {
    if (ask.state !== "open") continue;
    const work = ask.work_id ? input.currentWork?.find((item) => item.work_id === ask.work_id) : undefined;
    // The judge's few words for it, while they are of this very ask.
    const short = work?.shown?.ask_of?.trim() === ask.question.trim() ? work.shown.ask?.trim() : undefined;
    out.push({ key: `ask:${ask.id}`, kind: "ask", where: "brain", title: ask.question, ask: ask.question, question: short || questionTitle(ask.question), source: (work && workName(work)) || "Brain", askId: ask.id, project: work?.shown?.project, ...(ask.todo ? { todo: true as const } : {}) });
  }
  for (const alert of input.alerts) out.push({ key: `alert:${alert.id}`, kind: "alert", where: "alert", title: alert.title, source: "Calendar", itemId: alert.id, opens: true });
  for (const trigger of input.triggers ?? []) out.push({ key: `trigger:${trigger.id}:${trigger.ask}`, kind: "trigger", where: "trigger", title: trigger.title, ask: trigger.ask, source: trigger.title, triggerId: trigger.id, opens: true });
  for (const grant of input.grants ?? []) out.push({ key: `grant:${grant.id}`, kind: "grant", where: "brain", title: grant.title, ask: grant.title, question: grant.title, source: "Brain", opens: true, ...(grant.permission ? { permission: grant.permission } : {}) });
  const answered = input.answered;
  return answered?.size ? out.filter((request) => !answered.has(request.key)) : out;
}

/**
 * The request a live notification, a widget or a push names: by its own key, by its Session (`session:<id>`), or
 * `brain`, the prompt Brain's own Session waits at (daemon/live items.go `Item.Key`).
 */
export function requestNamed(needs: readonly TrayRequest[], name: string): TrayRequest | undefined {
  const session = /^session:(.+)$/.exec(name)?.[1];
  return needs.find((request) => request.key === name)
    ?? (session ? needs.find((request) => request.workerId === session) : undefined)
    ?? (name === "brain" ? needs.find((request) => request.where === "brain" && request.source === "Brain" && (request.kind === "choice" || request.kind === "prompt")) : undefined);
}

/** The Sessions as Brain's Work names them, so a Work finds the live Session that runs it. */
function workerRefs(workers: readonly Worker[]): BrainWorkerRef[] {
  return workers.map((worker) => ({ id: worker.id, name: worker.name, status: worker.status, phase: worker.phase, cwd: worker.cwd, command: worker.command, provider: worker.provider }));
}

function hasRequest(worker: Worker): boolean {
  return Boolean(worker.needs_attention || worker.prompt || (worker.approvals ?? []).some((approval) => !isQuestionApproval(approval)));
}

/**
 * A Session as a tray row (§11 Tray row), here and in All Sessions: its logo, its title, what it is doing
 * in words; while it runs a live dot and how long this run has gone on (the daemon's running_since; none without it,
 * never the Session's age), else when it last changed.
 */
export function sessionRow(worker: Worker, now: number, options: { alias?: string; workTitle?: string; calendarLabel?: string } = {}): TrayRow {
  const model = sessionRowModel(worker, options);
  const ended = worker.status === "done" || worker.status === "failed";
  const live = worker.status === "running";
  return {
    key: `session:${worker.id}`,
    title: model.title || withoutSessionId(worker.name) || "Session",
    line: model.line,
    end: live ? elapsedShort(worker.running_since, now) : listTime(worker.updated_at, new Date(now)),
    live: live || undefined,
    needs: hasRequest(worker) || undefined,
    tile: { kind: "agent", agent: model.kind, flavor: model.flavor },
    target: { open: "session", workerId: worker.id },
    done: ended || undefined,
  };
}

/**
 * A Work's row (or a thing's of several), as the computer placed it: its mark with the judged ring, its name, the end its section has, and the
 * computer a Worker of it runs on while that one is not heard from (`where`).
 */
function workRow(row: WorkListRow, sessions: ReadonlyMap<string, Worker>, part: Pick<TrayRow, "line" | "end"> & Partial<TrayRow>): TrayRow {
  const away = row.sessions?.map((id) => workerWhere(sessions.get(id))).find((where) => where?.away);
  return {
    // A thing keeps its row while which of its Works comes first changes.
    key: row.thing ? `thing:${row.thing}` : `work:${row.id}`,
    title: row.title,
    tile: row.trigger ? { kind: "trigger" } : row.provider ? { kind: "agent", agent: agentKindFromProvider(row.provider), flavor: "shell" } : { kind: "brain" },
    target: row.parts && row.thing ? { open: "thing", thing: row.thing } : { open: "work", workId: row.id },
    // The one Worker on it opens its Session from the mark.
    tileTarget: !row.works && row.sessions?.length === 1 && sessions.has(row.sessions[0]!) ? { open: "session", workerId: row.sessions[0]! } : undefined,
    count: row.works?.length,
    project: row.project,
    ...(away ? { where: away } : {}),
    ...part,
  };
}

/** A row as its section draws it: where it stands in a word in progress, how long it is stuck, its line and day while it waits, its line and time when it came back. */
export function sectionRow(section: WorkSection, row: WorkListRow, sessions: ReadonlyMap<string, Worker>, now: number): TrayRow {
  switch (section) {
    case "progress": return workRow(row, sessions, { line: "", end: row.state ?? "", mark: ringMark(row) });
    case "stuck": return workRow(row, sessions, { line: "", end: stuckFor(row.at, now) });
    case "fresh": return workRow(row, sessions, { line: row.line ?? "", end: row.at ? listTime(Date.parse(row.at), new Date(now)) : "", tile: { kind: "result" }, unread: true });
    default: return workRow(row, sessions, { line: row.line ?? "", end: waitDay(row.until, now) });
  }
}

/** What ended: its name and when, one line; it opens its page. */
function doneRow(row: WorkListRow, sessions: ReadonlyMap<string, Worker>, now: number): TrayRow {
  return workRow(row, sessions, { line: "", end: row.at ? listTime(Date.parse(row.at), new Date(now)) : "", done: true });
}

function stateOf(input: TrayInput, needs: number, running: number, waiting: number): StateControlModel {
  const s = (kind: StateKind, words: string, dot: StateDot, ink: boolean, chevron = true): StateControlModel => ({ kind, words, dot, ink, chevron });
  if (!input.hasServer) return s("none", "", null, false, false);
  if (input.pairAgain) return s("pair", "Pair again", "seal", true, false);
  // Connecting with requests known: they still wait on the person, so the count stays (craft V16); the cat and Back's
  // mark already say the link is coming back. Without any, the control says Connecting….
  if (input.connection === "connecting") {
    return needs > 0 ? { ...s("connecting", needs === 1 ? "1 needs you" : `${needs} need you`, "seal", true), count: needs } : s("connecting", "Connecting…", "ring", false);
  }
  if (input.connection !== "connected") return s("offline", input.offlineSince ? `Offline since ${input.offlineSince}` : "Offline", "ring", false);
  if (input.surface === "host_down") return s("cant_start", input.hostProblem?.code === "not_ready" && input.hostProblem.sign_in === true ? "Sign in" : "Can't start", "seal", true);
  // What waits on you outranks Brain still starting: a Session's request can be answered meanwhile.
  if (needs > 0) return { ...s("needs", needs === 1 ? "1 needs you" : `${needs} need you`, "seal", true), count: needs, running };
  if (input.surface === "waking") return s("starting", "Starting…", "ring", false);
  if (running > 0) return { ...s("running", `${running} in progress`, "ink", true), count: running };
  // Nothing else runs, but Brain is answering: it says so, with the ink mark, until the turn ends.
  if (input.brainTurn) return s("working", "Working", "ink", true);
  // Nothing moves: what waits is said, soft, no dot.
  return s("quiet", waiting > 0 ? `${waiting} waiting` : "All quiet", null, false);
}

function noticeOf(input: TrayInput): TrayNotice | null {
  if (!input.hasServer) return null;
  const name = input.computerName || "Your computer";
  if (input.pairAgain) return { kind: "pair", title: "Device not paired", detail: `${name} forgot this phone.`, actions: [{ id: "pair_again", label: "Pair again" }] };
  if (input.connection === "waiting" || input.connection === "idle") {
    const title = input.offlineSince ? `${name} has been offline since ${input.offlineSince}` : `${name} is offline`;
    return { kind: "offline", title, detail: input.diagnosis || "Can't reach it", actions: [{ id: "try_again", label: "Try again" }, { id: "details", label: "Details" }] };
  }
  if (input.connection === "connected" && input.surface === "host_down" && !input.installsOffered) {
    const suggested = input.hostProblem?.suggest_executor;
    // Open but not ready: the agent's own screen (a sign-in, a question) is in Brain's terminal, where the person answers it.
    const terminal = input.hostProblem?.code === "not_ready" && input.hostWorkerId ? input.hostWorkerId : "";
    // Its own sign-in is the one next step: said as that, with no screen quote (owner 12-12).
    const signIn = Boolean(terminal) && input.hostProblem?.sign_in === true;
    return {
      kind: "cant_start",
      title: signIn ? `Sign in to ${brainProviderLabel(input.hostProblem?.executor) || "the agent"}` : "Brain can't start",
      detail: signIn ? "" : input.hostProblem?.detail || "",
      actions: [
        ...(terminal ? [{ id: "open_terminal" as const, label: signIn ? "Sign in" : "Open terminal", worker: terminal }] : []),
        ...(suggested ? [{ id: "use_suggested" as const, label: `Use ${suggested}`, executor: suggested }] : []),
        { id: "switch_executor", label: "Switch executor" },
      ],
    };
  }
  return null;
}

export function trayModel(input: TrayInput): TrayModel {
  const needs = requestsOf(input);
  const sessions = new Map(input.workers.map((worker) => [worker.id, worker] as const));
  const work = input.work ?? { needs: [], fresh: [], progress: [], stuck: [], waiting: [] };
  // A Session that runs a listed Work is that Work's row; asking you, it is a Needs you row only, and the Work has no
  // row of its own until it is answered.
  const asking = new Set(input.workers.filter(hasRequest).map((worker) => worker.id));
  const onWork = new Set(SECTIONS.flatMap((section) => work[section]).flatMap((row) => row.sessions ?? []));
  const own = input.workers.filter((worker) => !onWork.has(worker.id) && !asking.has(worker.id));
  const newest = (at: (worker: Worker) => number | undefined) => (a: Worker, b: Worker) => (at(b) ?? 0) - (at(a) ?? 0);
  const progress = [
    ...own.filter((worker) => worker.status === "running").sort(newest((worker) => worker.running_since ?? worker.started_at))
      .map((worker) => ({ ...sessionRow(worker, input.now), line: "", end: "", live: undefined })),
    ...work.progress.filter((row) => !row.sessions?.some((id) => asking.has(id))).map((row) => sectionRow("progress", row, sessions, input.now)),
  ];
  const stuck = work.stuck.map((row) => sectionRow("stuck", row, sessions, input.now));
  const waiting = work.waiting.map((row) => sectionRow("waiting", row, sessions, input.now));
  const fresh = work.fresh.map((row) => {
    const section = row.section;
    const once = section === "progress" || section === "stuck" || section === "waiting" ? { section, row: sectionRow(section, row, sessions, input.now) } : undefined;
    return { ...sectionRow("fresh", row, sessions, input.now), once };
  });
  const parts = SECTIONS.flatMap((section) => work[section]).flatMap((row) => row.parts ?? []).map((part) => sectionRow(part.section ?? "progress", part, sessions, input.now));
  const ended: { at: number; row: TrayRow }[] = [
    ...own.filter((worker) => worker.status === "done" || worker.status === "failed").map((worker) => ({ at: worker.updated_at ?? worker.started_at ?? 0, row: sessionRow(worker, input.now) })),
    ...(work.done ?? []).map((row) => ({ at: Date.parse(row.at ?? "") || 0, row: doneRow(row, sessions, input.now) })),
  ];
  const done = ended.sort((a, b) => b.at - a.at).map((entry) => entry.row);

  const todayRows: TrayRow[] = [...input.today]
    .sort((a, b) => a.at - b.at)
    .map((item) => {
      // A running item says what its run's Session does and how long it has run ("● 12m"), as Running's rows do.
      const run = item.running && item.sessionId ? sessions.get(item.sessionId) : undefined;
      const live = run ? sessionRow(run, input.now) : null;
      return {
      key: `today:${item.id}`,
      title: item.title,
      line: item.running ? live?.line || `Started ${item.time}` : item.time,
      end: item.running ? live?.end ?? "" : item.time,
      time: item.time,
      live: item.running || undefined,
      tile: { kind: "calendar" as const },
      target: item.running && item.sessionId ? { open: "session" as const, workerId: item.sessionId } : { open: "item" as const, itemId: item.id, sessionId: item.sessionId },
      past: !item.running && item.at < input.now ? true : undefined,
      };
    });
  // The next three: running and still to come, before what has passed.
  const upcoming = todayRows.filter((row) => !row.past);
  const today = (upcoming.length ? upcoming : todayRows).slice(0, TODAY_SHOWN);

  const state = stateOf(input, needs.length, progress.length, waiting.length);
  return {
    state,
    notice: noticeOf(input),
    dimmed: input.hasServer && (input.pairAgain || input.connection !== "connected"),
    needs,
    fresh,
    progress,
    stuck,
    waiting,
    parts,
    projects: projectsOf([...needs, ...fresh, ...progress, ...stuck, ...waiting]),
    today,
    todayCount: todayRows.length,
    done,
  };
}

/** The projects of the open rows, most rows first, only when there are two or more (one project is no filter). */
export function projectsOf(rows: readonly { project?: string }[]): string[] {
  const count = new Map<string, number>();
  for (const row of rows) if (row.project) count.set(row.project, (count.get(row.project) ?? 0) + 1);
  if (count.size < 2) return [];
  return [...count].sort(([a, m], [b, n]) => n - m || a.localeCompare(b)).map(([name]) => name);
}

/** What the tray lists under its filter: one project (the chips under the title). The counts are section labels, not filters. */
export type TrayFilter = { project?: string };

/**
 * The filter that still holds: a project whose chip has gone no longer filters. What is picked is always something on
 * screen that can be tapped off (owner 12-03: "Nothing here" under "22 running" when a picked count went to 0). The
 * same object when nothing lapsed.
 */
export function liveFilter(m: TrayModel, filter: TrayFilter): TrayFilter {
  return filter.project !== undefined && !m.projects.includes(filter.project) ? {} : filter;
}

/**
 * The tray's lists under a filter (as `liveFilter` leaves it). A project keeps only its Work, so Sessions and Today
 * (which belong to no project) step aside while one is picked.
 */
export function filterTray(m: TrayModel, picked: TrayFilter): Pick<TrayModel, "needs" | "fresh" | "progress" | "stuck" | "waiting" | "today" | "done"> {
  const filter = liveFilter(m, picked);
  const inProject = <T extends { project?: string }>(rows: readonly T[]) => (filter.project ? rows.filter((row) => row.project === filter.project) : [...rows]);
  const other = !filter.project;
  return {
    needs: inProject(m.needs),
    fresh: inProject(m.fresh),
    progress: inProject(m.progress),
    stuck: inProject(m.stuck),
    waiting: inProject(m.waiting),
    today: other ? m.today : [],
    done: inProject(m.done),
  };
}

/**
 * SPEC §1.3, "the connection mark follows you": on a pushed page, while the computer is offline,
 * connecting or must be paired again, Back carries an 8 pt dot (grey; red for Pair again) and says it.
 */
export function backMark(kind: StateKind): { tone: "grey" | "red"; label: string } | null {
  if (kind === "offline") return { tone: "grey", label: "Back · Offline" };
  if (kind === "connecting") return { tone: "grey", label: "Back · Connecting" };
  if (kind === "pair") return { tone: "red", label: "Back · Pair again" };
  return null;
}
