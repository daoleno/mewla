import { elapsedNow } from "../kit/elapsedClock";
import { computed, signal, Storage, untracked } from "nsh";
import { asksOfSnapshot } from "../../core/timeline/asks";
import { answeredKeys, parseAnsweredRequest, sealedOfAnswered, type AnsweredRequest } from "../../core/timeline/answered";
import { brainAgentInstalls, brainSurface } from "../../core/brain";
import { openAlerts } from "../../core/calendar/alerts";
import { dayKey, dayRows } from "../../core/calendar/agenda";
import { getRecentWorkerOpens } from "../../core/sessions/deviceState";
import { normalizePrompt } from "../../core/sessions/workers";
import { latestPendingChoice } from "../../core/timeline/claudeChoiceModel";
import type { SealedRequest } from "../../core/timeline/requestCards";
import { trayModel, type TraySort, type TrayTodayInput } from "../../core/tray/model";
import type { BrainCurrentWork, BrainOpenWork } from "../../core/work/types";
import { clock } from "../calendar/clock";
import { calendarItems } from "../calendar/state";
import { triggers } from "../calendar/triggerState";
import { triggersNeedingYou } from "../../core/triggers/model";
import { currentIssue } from "../more/settings/computers";
import { currentDiagnosis, offlineSince } from "../computer/computers";
import { brain, brainThread, connection, current, onTransport, shownConnection, workers } from "../session";
import { grantRequestTimelineItem, grantTitle } from "../../core/timeline/grantRequestModel";

const SORT_KEY = "mewla:tray:sort";

/** Running's order (the tray's ⋯ › Sort): last opened here, or last active. */
export const traySort = signal<TraySort>("opened");
void Storage.getItem(SORT_KEY).then((value) => {
  if (value === "activity" || value === "opened") traySort.set(value);
}).catch(() => {});

export function setTraySort(sort: TraySort): void {
  traySort.set(sort);
  void Storage.setItem(SORT_KEY, sort).catch(() => {});
}

/** When each Session was last opened here: read again whenever the tray opens. */
const opened = signal<Record<string, number>>({});
export function refreshOpened(): void {
  void getRecentWorkerOpens(Storage).then((value) => opened.set(value)).catch(() => {});
}
refreshOpened();

/**
 * Requests answered (or found passed) here, newest last: their cards seal to a quiet line in every
 * thread that shows them and their tray rows go in the same frame, before the computer clears them
 * (SPEC §1.1 "Sealed everywhere at once"). Kept while the app runs; keys are unique per prompt.
 */
export const sealedRequests = signal<readonly SealedRequest[]>([]);
/** Keys the computer said were answered (on any device, by Brain, in the terminal): beside each sealed line's own key. */
const answeredKeysSeen = signal<ReadonlySet<string>>(new Set());
const answered = computed(() => new Set([...sealedRequests().map((sealed) => sealed.key), ...answeredKeysSeen()]));

export function sealRequest(sealed: SealedRequest): void {
  // The computer's record of this answer can come first (its broadcast precedes the answer's reply): it stands, with
  // when it was answered, so the line still leaves the foot once the thread moves on.
  if (untracked(sealedRequests).some((s) => s.key === sealed.key && s.at != null)) return;
  sealedRequests.set([...untracked(sealedRequests).filter((s) => s.key !== sealed.key), sealed]);
}

/**
 * The computer recorded an answer (WIRE §2 `request_answered`): its card seals on this device too,
 * in the same frame, with who answered; the thread's own row of it follows.
 */
export function sealAnswered(record: AnsweredRequest): void {
  const keys = answeredKeys(record);
  if (!keys.length) return;
  answeredKeysSeen.set(new Set([...untracked(answeredKeysSeen), ...keys]));
  const sealed = sealedOfAnswered(record, (ms) => untracked(clock).format.time(ms, untracked(clock).zones.device));
  sealedRequests.set([...untracked(sealedRequests).filter((s) => !keys.includes(s.key)), sealed]);
}

onTransport((transport) => transport.on("request_answered", (frame) => {
  const record = parseAnsweredRequest((frame as Record<string, unknown>).request);
  if (record) sealAnswered(record);
}));

/** The question a notification named (core/tray/model `requestNamed`), until its Needs you row opened it (NeedsYou.tsx). */
export const wantedRequest = signal("");

/** Brain's own host Session, with the prompt it is blocked on. */
export const brainHost = computed(() => {
  const host = brain()?.host_worker;
  return host?.id ? { id: host.id, prompt: normalizePrompt(host.prompt) } : null;
});

/** Brain's pending chat question (AskUserQuestion), from its transcript. */
export const brainChoice = computed(() => {
  const pending = latestPendingChoice(brainThread().conversation?.events);
  return pending?.call_id ? { callId: pending.call_id, choice: pending.choice } : null;
});

/**
 * What the tray reads of Brain's thread: its pending question and whether a turn runs. Each stays the same
 * value while the thread's other news comes in, so a reply streaming in does not rerun the tray.
 */
let lastAsk: { callId: string; question: string } | null = null;
const brainAsk = computed(() => {
  const choice = brainChoice();
  const next = choice ? { callId: choice.callId, question: choice.choice.questions.find((q) => q.question)?.question ?? "" } : null;
  if (next && lastAsk && next.callId === lastAsk.callId && next.question === lastAsk.question) return lastAsk;
  lastAsk = next;
  return next;
});
/** Brain's turn is running (the rail's Brain dot, the tray's Working). */
export const brainTurn = computed(() => brainThread().conversation?.activity?.status === "running");

function today(): TrayTodayInput[] {
  const now = clock();
  const listed = new Set(workers().map((worker) => worker.id));
  // The same rows as Calendar's Today (core/calendar/agenda.ts): repeats at their time today, with the run they made.
  // One entry per item (a repeat run by hand earlier still has its time later): the running one, else the next to come,
  // else its last.
  const rows = dayRows(calendarItems(), dayKey(now), now);
  const pick = new Map<string, (typeof rows)[number]>();
  for (const row of rows) {
    const held = pick.get(row.item.id);
    const rank = (r: typeof row) => (r.state === "running" ? 0 : r.at > now.now ? 1 : 2);
    if (!held || rank(row) < rank(held) || (rank(row) === rank(held) && rank(row) === 2)) pick.set(row.item.id, row);
    else if (rank(row) === rank(held) && rank(row) === 1 && row.at < held.at) pick.set(row.item.id, row);
  }
  return rows.filter((row) => pick.get(row.item.id) === row).map((row) => {
    const run = row.run;
    const sessionId = run?.status === "running" && run.worker_session && listed.has(run.worker_session) ? run.worker_session : undefined;
    return { id: row.item.id, title: row.item.title, time: now.format.time(row.at, now.zones.device), at: row.at, running: row.state === "running", sessionId };
  });
}

/**
 * The permission cards in Brain's thread still waiting on the person (asked, System Settings opened, or a restart):
 * each needs you, in the tray and on the menu bar cat, until it seals (DESIGN-MAC.md §2.4, `m-perm`; Brain 11-22).
 */
const grantKey = computed(() => {
  const latest = new Map<string, ReturnType<typeof grantRequestTimelineItem>>();
  for (const event of brainThread().conversation?.events ?? []) {
    const item = grantRequestTimelineItem(event);
    if (item) latest.set(item.id, item);
  }
  const open = [...latest.values()].filter((item) => item && (item.state === "asked" || item.state === "opened" || item.state === "restart"))
    .map((item) => ({ id: item!.id, title: grantTitle(item!.permission), reason: item!.reason, permission: item!.permission }));
  // A string, equal while the open cards are: Brain's reply streaming in reruns this, never the tray (FrameBurst.test).
  return JSON.stringify(open);
});
const openGrants = computed((): { id: string; title: string; reason: string; permission: string }[] => JSON.parse(grantKey()));

/** Home's tray and state control, from the current computer's state (one model: the pill and the tray agree). */
export const tray = computed(() => {
  const snapshot = brain();
  const server = current();
  const issue = currentIssue();
  return trayModel({
    hasServer: Boolean(server),
    computerName: server?.name ?? "",
    connection: shownConnection(),
    pairAgain: issue === "device_not_paired",
    diagnosis: currentDiagnosis(),
    offlineSince: offlineSince(),
    surface: brainSurface({ hasServer: Boolean(server), connected: connection() === "connected", snapshot }),
    hostProblem: snapshot?.host_problem,
    hostWorkerId: snapshot?.host_worker?.id,
    installsOffered: brainAgentInstalls(snapshot).length > 0,
    workers: workers(),
    brainHost: brainHost(),
    brainTurn: brainTurn(),
    brainChoice: brainAsk(),
    answered: answered(),
    currentWork: snapshot?.current_work as BrainCurrentWork[] | undefined,
    asks: asksOfSnapshot(snapshot),
    openWork: snapshot?.open_work as BrainOpenWork[] | undefined,
    today: today(),
    alerts: openAlerts(calendarItems(), clock().now).map((item) => ({ id: item.id, title: item.title })),
    triggers: triggersNeedingYou(triggers(), clock().now),
    triggerWorkIds: triggers().map((trigger) => trigger.work_id),
    grants: openGrants(),
    opened: opened(),
    sort: traySort(),
    // The elapsed-time clock (every second), so a row's "● 16s" and the Working line agree.
    now: elapsedNow(),
  });
});
