/**
 * Home's state control and tray (soft-final SPEC §1.1–§1.3, §3.2): what waits for you, what runs,
 * today, what is idle and what is done, all from one pure model so the pill, the tray's title and
 * its rows always agree. The count counts the rows you can open, not Workers (§1.2 "The count").
 */
import type { BrainHostProblem, BrainSurface, BrainWorkerRef } from "../brain";
import { approvalAsk, approvalTitle, BARE_STATE_WORDS, promptAsk, elapsedShort, isQuestionApproval, promptTitle, readableSummary, sessionActivity } from "../sessions/activity";
import { listTime, sessionRowModel, withoutSessionId } from "../sessions/listRow";
import { agentKindFromProvider, typeLabel, workerWhere, type WorkerWhere } from "../sessions/workerPresentation";
import type { AgentKind, TerminalFlavor } from "../sessions/workerPresentation";
import type { Worker, WorkerApproval, WorkerPrompt } from "../sessions/workers";
import type { WorkWorkerSession } from "../work/types";
import { questionTitle, type BrainAsk } from "../timeline/asks";
import { promptRequestKey } from "../timeline/types";
import { liveWorkerIds } from "../work/workers";
import { brainWorkSurface, foldMergedSlips, workName, type BrainWorkSlip } from "../work/surface";
import { brainProviderLabel } from "../brainMenu";
import type { ProgressMark } from "../work/judgedProgress";
import type { BrainCurrentWork, BrainOpenWork } from "../work/types";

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
  /** Nothing to answer in the row (a failed Session, a Trigger, an alert, a grant): its tag is "Open" and opens it (Brain 11-14). */
  opens?: true;
}

export type TrayTile =
  | { kind: "agent"; agent: AgentKind; flavor: TerminalFlavor }
  /** Brain's mark: a Work with several Workers or none. */
  | { kind: "brain" }
  | { kind: "calendar" }
  /** A Trigger's eye, as on the Calendar's Triggers row and page. */
  | { kind: "trigger" };

/** What a row opens. */
export type TrayTarget =
  | { open: "session"; workerId: string }
  | { open: "work"; workId: string }
  | { open: "item"; itemId: string; sessionId?: string };

export interface TrayRow {
  key: string;
  title: string;
  /** What it is doing, in words (core/sessions/activity), never the terminal's text. */
  line: string;
  /** The end's soft text: how long it has run while live, else when it last changed; "" when nothing. */
  end: string;
  /** Running: a live 8 pt ink dot before the end. */
  live?: boolean;
  /** Waits for you (All Sessions; the tray lists it under Needs you instead): an 8 pt red dot. */
  needs?: boolean;
  tile: TrayTile;
  target: TrayTarget;
  /** An unread result (an ink dot before the end). */
  unread?: boolean;
  /** Done rows: 400-weight title, the time and a check. */
  done?: boolean;
  /** Queued and waiting Work: a quiet row under Running. */
  quiet?: boolean;
  /** Today: already past (dimmed above the now line). */
  past?: boolean;
  /** Today: its wall-clock time, also while it runs (the Mac's time-first rows). */
  time?: string;
  /** A Work's judged progress (§11 Progress, `workProgressMark`): Running's and Waiting's Work rows only; absent: none. */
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

/** A project the open Work is under, with how many of the tray's open rows are (the tray's chips). */
export interface TrayProject {
  name: string;
  count: number;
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
  /** "N need you" and "N running": the N, which a collapsed capsule shows after the dot ("● 3"). */
  count?: number;
}

/** The state control's words in a collapsed capsule (SPEC §11): the count for need you and running, else the words. */
export function stateShortWords(state: StateControlModel): string {
  return (state.kind === "needs" || state.kind === "running") && state.count ? String(state.count) : state.words;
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

export type TraySort = "opened" | "activity";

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
  openWork?: readonly BrainOpenWork[];
  today: readonly TrayTodayInput[];
  /** Calendar alerts nobody answered (core/calendar/alerts `openAlerts`). */
  alerts: readonly { id: string; title: string }[];
  /** A Mac grant a Worker waits for (Brain's thread's permission card, `m-perm`), while it is open: it needs you. */
  grants?: readonly { id: string; title: string; reason: string; permission?: string }[];
  /** Triggers that need the person (core/triggers `triggersNeedingYou`): failing, or paused themselves. */
  triggers?: readonly { id: string; title: string; ask: string }[];
  /** The Works the computer's Triggers fire into: their Trigger row is where they live, so the tray lists one only
   *  while Brain is handling a firing (or it asks you something). */
  triggerWorkIds?: readonly string[];
  /** Requests answered here that the computer has not cleared yet: sealed everywhere at once (§1.1). */
  answered?: ReadonlySet<string>;
  /** When each Session was last opened here (core/sessions/deviceState `getRecentWorkerOpens`). */
  opened: Readonly<Record<string, number>>;
  sort?: TraySort;
  now: number;
}

export interface TrayModel {
  state: StateControlModel;
  /** The tray's title: the same words as the state control. */
  title: string;
  notice: TrayNotice | null;
  /**
   * "N running": the Running rows that count (§1.2 "The count"), queued and waiting Work left out. The
   * state control, the tray's title and the cat all read this one number, so they never disagree.
   */
  runningCount: number;
  /** The lists are last known: dimmed under the notice (offline, connecting, pair again). */
  dimmed: boolean;
  needs: TrayRequest[];
  /** New: a Work's result is back and nobody has opened it yet (ink dot), newest first. */
  fresh: TrayRow[];
  running: TrayRow[];
  /** The projects of the open Work, most rows first; empty unless two or more have open Work. */
  projects: TrayProject[];
  today: TrayRow[];
  /** More of today than the three shown: the "Calendar ›" link says so. */
  todayCount: number;
  idle: TrayRow[];
  /** Done: results read and ended Sessions, newest first; one collapsed row that opens in place. */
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
    out.push({ key: `work:${slip.workId}`, kind: "work", where: "work", title: slip.question, ask: slip.ask ?? slip.question, question: questionTitle(slip.question), source: slip.title, workId: slip.workId, project: slip.shownProject });
  }
  for (const ask of input.asks ?? []) {
    if (ask.state !== "open") continue;
    const work = ask.work_id ? input.currentWork?.find((item) => item.work_id === ask.work_id) : undefined;
    out.push({ key: `ask:${ask.id}`, kind: "ask", where: "brain", title: ask.question, ask: ask.question, question: questionTitle(ask.question), source: (work && workName(work)) || "Brain", askId: ask.id, project: work?.shown?.project });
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
 * What a Work's Worker does, in words: what it reported (never the terminal's footer), else its phase's word
 * ("Verifying"), else which agent it is ("Claude Code"); never the bare "Working".
 */
function workerLine(row: WorkWorkerSession | undefined): string {
  if (!row) return "";
  const reported = readableSummary(row.summary);
  if (reported) return reported;
  const phase = row.phase ? sessionActivity({ status: "running", summary: "", phase: row.phase }) : "";
  if (phase && !BARE_STATE_WORDS.has(phase)) return phase;
  return row.provider ? typeLabel(agentKindFromProvider(row.provider), "shell") : "";
}

/** A Work's own word that says something (§11 Tray row): not one that only repeats its section ("Working", "Queued"). */
function telling(word: string | undefined): string {
  return word && !BARE_STATE_WORDS.has(word) && word !== "Queued" && word !== "Running" ? word : "";
}

function workRow(slip: BrainWorkSlip, sessions: ReadonlyMap<string, Worker>, now: number): TrayRow {
  const joined = slip.workerSessions ?? [];
  // A Work with several Workers is one row with Brain's mark, "N Workers", opening Work detail (§1.3).
  const several = joined.length > 1;
  const sessionId = several ? undefined : joined[0]?.session_id ?? slip.sessionId;
  const session = sessionId ? sessions.get(sessionId) : undefined;
  const model = session ? sessionRowModel(session) : null;
  const done = slip.group === "back";
  const running = slip.group === "running";
  const lead = joined.find((row) => row.live) ?? (several ? undefined : joined[0]);
  // What its Worker does (the first live one of several), as the Session's own row says it.
  const doing = several ? workerLine(lead) : model ? model.line : workerLine(lead);
  // What the judge wrote in the person's language says where the thing stands; until it has, the Worker's words.
  const judged = slip.shownLine ?? "";
  const since = lead ? Date.parse(lead.joined_at) : session?.started_at;
  // The line never repeats the section (§11 Tray row): a running Work says what its Worker does; a result,
  // what came back; a queued or waiting one, what it waits for, else what its Worker is (the live case: a
  // Claude Session reports neither status nor progress), else the Work's own context (Brain's summary, its
  // Session's agent and project), and only then why it sits quiet ("Not started yet"), never "Queued".
  // Brain's wait note (`waitFor`) is Brain's shorthand, never the row's words (owner 2026-11-19): a parked Work
  // asks nothing of the person, and says so until the judge has said what it waits for.
  const quietLine = () =>
    (slip.group === "waiting" ? telling(slip.statusLabel) : "")
    || doing || slip.summary || slip.who
    || (slip.group === "queued" ? "Not started yet" : "Nothing needed from you");
  // A result's line is the judge's once it read how the Work ended; until then what came back.
  const ended = done && slip.shownStatus === "done" ? judged : "";
  const line = several
    ? [`${joined.length} Workers`, judged || (running || !done ? doing : "")].filter(Boolean).join(" · ")
    : done ? ended || slip.summary || judged || doing || slip.who || ""
    : judged || (running ? doing || telling(slip.statusLabel) || slip.summary || slip.who || ""
    : quietLine());
  const changed = slip.changedAt ? Date.parse(slip.changedAt) : NaN;
  return {
    key: `work:${slip.workId}`,
    title: slip.title,
    line,
    // Running: how long; queued or waiting: that word, never a date (§1.2, §11 Tray row end); a result: when it
    // came back ("11:20", as a Session's row).
    // Running: how long since it last changed once the judge says where it stands, else how long it has run.
    end: running ? elapsedShort(judged && Number.isFinite(changed) ? changed : since, now)
      : slip.group === "queued" ? "Queued"
      : slip.group === "waiting" ? "Waiting"
      : slip.updatedAt ? listTime(Date.parse(slip.updatedAt), new Date(now)) : "",
    live: running || undefined,
    // The row opens the Work; the logo of the one Worker that runs it opens its Session (owner 11-19 16:10).
    tile: model ? { kind: "agent", agent: model.kind, flavor: model.flavor } : { kind: "brain" },
    target: { open: "work", workId: slip.workId },
    tileTarget: session ? { open: "session", workerId: session.id } : undefined,
    project: slip.shownProject,
    unread: done && slip.unread ? true : undefined,
    done: done || undefined,
    quiet: slip.group === "waiting" || slip.group === "queued" || undefined,
    // Its judged progress while it runs or waits on Brain; a result back, queued or needing you has none.
    mark: slip.group === "running" || slip.group === "waiting" ? slip.mark : undefined,
    where: workerWhere(session ?? (lead ? sessions.get(lead.session_id) : undefined)),
  };
}

/** Queued and waiting Work under Running, as the quiet state's words ("1 queued", "2 queued, 1 waiting"). */
function quietWords(queued: number, waiting: number): string {
  return [queued ? `${queued} queued` : "", waiting ? `${waiting} waiting` : ""].filter(Boolean).join(", ");
}

function stateOf(input: TrayInput, needs: number, running: number, quiet = ""): StateControlModel {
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
  if (needs > 0) return { ...s("needs", needs === 1 ? "1 needs you" : `${needs} need you`, "seal", true), count: needs };
  if (input.surface === "waking") return s("starting", "Starting…", "ring", false);
  if (running > 0) return { ...s("running", `${running} running`, "ink", true), count: running };
  // Nothing else runs, but Brain is answering: it says so, with the ink mark, until the turn ends.
  if (input.brainTurn) return s("working", "Working", "ink", true);
  // SPEC §1.2 The count: "All quiet" only when Running is empty; queued or waiting rows say so, soft, no dot.
  return s("quiet", quiet || "All quiet", null, false);
}

/**
 * The tray's headline (the mock's "12 running, 3 need you"): both counts, the running one being the rows the
 * Running group shows, so the headline and the group never disagree. Other states keep the control's words.
 */
function headlineOf(state: StateControlModel, running: number, needs: number): string {
  if (state.kind !== "needs" && state.kind !== "running" && state.kind !== "quiet") return state.words || "Mewla";
  const counts = [running > 0 ? `${running} running` : "", needs > 0 ? (needs === 1 ? "1 needs you" : `${needs} need you`) : ""].filter(Boolean);
  return counts.join(", ") || state.words || "Mewla";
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
  // A Session that runs a listed Work is that Work's row; asking you, it is a Needs you row only, and
  // the Work has no row of its own until it is answered.
  const asking = new Set(input.workers.filter(hasRequest).map((worker) => worker.id));
  const triggerWork = new Set(input.triggerWorkIds ?? []);
  const slips = foldMergedSlips(brainWorkSurface(input.currentWork, workerRefs(input.workers), input.now, input.openWork).slips)
    .filter((slip) => !triggerWork.has(slip.workId) || slip.group === "running" || slip.group === "needs")
    .filter((slip) => slip.group === "needs" || ![slip.sessionId, ...liveWorkerIds(slip.workerSessions)].some((id) => id && asking.has(id)));
  const folded = new Set(slips.flatMap((slip) => [slip.sessionId, ...liveWorkerIds(slip.workerSessions)]).filter((id): id is string => Boolean(id)));
  const opened = (id: string) => input.opened[id] ?? 0;
  const activity = (worker: Worker) => worker.updated_at ?? worker.started_at ?? 0;
  const order = (a: Worker, b: Worker) =>
    input.sort === "activity" ? activity(b) - activity(a) : opened(b.id) - opened(a.id) || activity(b) - activity(a);

  const live = input.workers.filter((worker) => !folded.has(worker.id) && !hasRequest(worker));
  const row = (worker: Worker) => sessionRow(worker, input.now);
  const work = (slip: BrainWorkSlip) => workRow(slip, sessions, input.now);
  const runningSessions = live.filter((worker) => worker.status === "running").sort(order).map(row);
  // Running Work moves to the top as it changes, so where things stand reads top down; quiet rows keep the end.
  const runningWork = slips.filter((slip) => slip.group === "running").sort(byChange).map(work);
  const quietWork = slips.filter((slip) => slip.group === "waiting" || slip.group === "queued").sort(byChange).map(work);
  const running = [...runningSessions, ...runningWork, ...quietWork];

  const idle = live.filter((worker) => worker.status === "blocked" || worker.status === "unknown").sort(order).map(row);
  const doneWork = slips.filter((slip) => slip.group === "back").sort(byChange).map(work);
  const ended = live.filter((worker) => worker.status === "done" || worker.status === "failed").sort((a, b) => activity(b) - activity(a)).map(row);
  const fresh = doneWork.filter((row) => row.unread);
  const done = [...doneWork.filter((row) => !row.unread), ...ended];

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

  const runningCount = running.filter((row) => !row.quiet).length;
  const quiet = quietWords(slips.filter((slip) => slip.group === "queued").length, slips.filter((slip) => slip.group === "waiting").length);
  const state = stateOf(input, needs.length, runningCount, quiet);
  return {
    state,
    title: headlineOf(state, runningCount, needs.length),
    notice: noticeOf(input),
    runningCount,
    dimmed: input.hasServer && (input.pairAgain || input.connection !== "connected"),
    needs,
    fresh,
    running,
    projects: projectsOf([...needs, ...fresh, ...running]),
    today,
    todayCount: todayRows.length,
    idle,
    done,
  };
}

/** Newest change first; a Work with no time keeps its place after those with one. */
function byChange(a: BrainWorkSlip, b: BrainWorkSlip): number {
  const at = (slip: BrainWorkSlip) => {
    const value = slip.changedAt ? Date.parse(slip.changedAt) : NaN;
    return Number.isFinite(value) ? value : 0;
  };
  return at(b) - at(a);
}

/** The projects of the open rows, most rows first, only when there are two or more (one project is no filter). */
export function projectsOf(rows: readonly { project?: string }[]): TrayProject[] {
  const count = new Map<string, number>();
  for (const row of rows) if (row.project) count.set(row.project, (count.get(row.project) ?? 0) + 1);
  if (count.size < 2) return [];
  return [...count].map(([name, n]) => ({ name, count: n })).sort((a, b) => b.count - a.count || a.name.localeCompare(b.name));
}

/** What the tray lists under its filter: one project (the chips under the title). The counts are section labels, not filters. */
export type TrayFilter = { project?: string };

/**
 * The filter that still holds: a project whose chip has gone no longer filters. What is picked is always something on
 * screen that can be tapped off (owner 12-03: "Nothing here" under "22 running" when a picked count went to 0). The
 * same object when nothing lapsed.
 */
export function liveFilter(m: TrayModel, filter: TrayFilter): TrayFilter {
  return filter.project !== undefined && !m.projects.some((project) => project.name === filter.project) ? {} : filter;
}

/**
 * The tray's lists under a filter (as `liveFilter` leaves it). A project keeps only its Work, so Sessions, Today and
 * Idle (which belong to no project) step aside while one is picked.
 */
export function filterTray(m: TrayModel, picked: TrayFilter): Pick<TrayModel, "needs" | "fresh" | "running" | "today" | "idle" | "done"> {
  const filter = liveFilter(m, picked);
  const inProject = <T extends { project?: string }>(rows: readonly T[]) => (filter.project ? rows.filter((row) => row.project === filter.project) : [...rows]);
  const other = !filter.project;
  return {
    needs: inProject(m.needs),
    fresh: inProject(m.fresh),
    running: inProject(m.running),
    today: other ? m.today : [],
    idle: other ? m.idle : [],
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
