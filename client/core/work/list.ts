/**
 * The Work page as the computer sends it (`brain_snapshot.work_list`, daemon brain/work_list.go): every open thing in
 * one section, in order. Older lists need a live Session to establish execution and may still put news first.
 */
import { dayKey } from "../calendar/agenda";
import type { CalendarClock } from "../calendar/model";
import { DateStyle, formatDate } from "../timeline/dates";
import { outcomeCount, progressMark, type JudgedProgressStage, type ProgressMark } from "./judgedProgress";
import { workOfSnapshot } from "./brainWork";
import { workName, type BrainWorkSlip, type BrainWorkSurface } from "./surface";
import type { Worker } from "../sessions/workers";
import type { BrainCurrentWork, BrainOpenWork } from "./types";

export type WorkListRow = {
  /** The Work the row opens. */
  id: string;
  /** The thing it is: what the person would call done on its own (daemon brain/things.go). */
  thing?: string;
  /** Its open Works when it has more than one, by their ids. */
  works?: string[];
  /** The same as rows of their own, each with the section it would be in; the row opens this list. */
  parts?: WorkListRow[];
  /** A part’s own section, or the placement behind a legacy unread row. */
  section?: WorkSection;
  title: string;
  /** Where it stands in a few words ("Drafting"), and in a sentence. */
  state?: string;
  line?: string;
  project?: string;
  /** The agent whose mark it carries; absent for several Works, or one no Worker joined. */
  provider?: string;
  /** The open Worker Sessions it stands for. */
  sessions?: string[];
  ring?: { stage: JudgedProgressStage; percent: number };
  /** A Trigger’s own Work. */
  trigger?: boolean;
  /** Execution is distinct from a pane being open. Older lists lack this witness. */
  running_session?: string;
  /** Computed from this snapshot’s outcome checklist only. */
  steps?: ReturnType<typeof outcomeCount>;
  /** Derived from the same snapshot as this row, never from its displayed words. */
  waitKind?: WaitKind;
  executing?: string[];
  /** Work-scoped reports can arrive before the Session list. */
  reports?: ReadonlyMap<string, string>;
  /** An old merged_into group has no server-side thing to rename or move. */
  merged?: boolean;
  condition?: string;
  /** When it ended or became blocked. */
  at?: string;
  /** When a wait is looked at again at the latest. */
  until?: string;
};

export type WorkSection = "needs" | "fresh" | "progress" | "stuck" | "waiting";
export type WorkList = Record<WorkSection, WorkListRow[]> & {
  /** What ended in the last week, newest first. */
  done?: WorkListRow[];
  /** The Works Brain told of that the person has not seen, each with the replies that did (their message ids). */
  told?: News;
};

/** Replies of Brain's about Works, by Work: a Work is new until every one of its replies is seen. */
export type News = Readonly<Record<string, readonly string[]>>;

/** The sections a Work can be in, in the page's order. */
export const SECTIONS: readonly WorkSection[] = ["needs", "stuck", "progress", "waiting", "fresh"];

type Item = BrainOpenWork & Partial<BrainCurrentWork>;
export type WaitKind = "review" | "external" | "check" | "other";

// The daemon reserves these namespaces for its own maintenance (brain/work_list.go).
// Never match a title, a project or a user-created calendar job.
const maintenance = /^(?:no-owner|overdue-waits|grant-answers|unsorted|resource-pressure|note-compaction|t-review|daemon-down):/;

// Placement priority differs from display order (Blocked is drawn first).
function leadingPart(parts: WorkListRow[]): WorkListRow {
  return parts.find((part) => part.section === "needs") ?? parts.find((part) => part.section === "progress")
    ?? parts.find((part) => part.section === "stuck") ?? parts[0]!;
}

function waitingRow(row: WorkListRow, item: Item | undefined, now: number): WorkListRow {
  const wake = item?.wake;
  const snoozed = Date.parse(item?.snoozed_until ?? "") > now;
  const until = row.until ?? (snoozed ? item?.snoozed_until : item?.review_delivery?.retry_at ?? wake?.next_attempt_at ?? wake?.until);
  const timed = Number.isFinite(Date.parse(until ?? ""));
  // A named wait can also be a bare park. Match the runtime's bareParkRef
  // identities, never keywords from a person's title or prose.
  const ref = wake?.ref?.trim();
  const bare = !ref || ref === `operator:${row.id}` || ref.startsWith("brain-thread:");
  const named = wake?.kind === "named" && !bare;
  const condition = wake?.kind === "named" && bare && row.condition === ref ? undefined
    : row.condition || (named && !row.state && !row.line ? item?.wait_for?.trim() : undefined);
  let waitKind: WaitKind = "other";
  if (snoozed || item?.review_delivery?.retry_at || wake?.kind === "due_retry") waitKind = timed ? "check" : "other";
  else if (named || (wake?.kind === "session_terminal" && ref)) waitKind = "external";
  else if (!wake && (item?.attention_reason === "turn_done" || item?.attention_state === "reviewing" || (item?.status === "needs_input" && !item.question))) waitKind = "review";
  else if (timed) waitKind = "check";
  return { ...row, until, waitKind, condition };
}

/**
 * The snapshot's list. A computer before it sends each Work's own status only: that is where its row goes. There the
 * Works its Triggers fire into (`triggerWorks`) appear for questions and faults, and a Work
 * shown under another is in that one's row.
 */
export function workListOf(snapshot: Record<string, unknown> | null | undefined, triggerWorks: readonly string[] = [], workers: readonly Worker[] = [], now = Date.now()): WorkList {
  const list: WorkList = { needs: [], fresh: [], progress: [], stuck: [], waiting: [], done: [] };
  const work = workOfSnapshot(snapshot);
  const items = new Map<string, Item>();
  for (const item of [...work.current, ...work.open]) if (!items.has(item.work_id) && item.status !== "cancelled") items.set(item.work_id, item);
  // Old snapshots counted a bare running flag and unreviewed results. Only
  // recover execution from a live Session, never from the flag or the news.
  const refs = snapshot?.workers;
  const active = new Set(workers.filter((w) => w.status === "running" && !w.handed && !(w.asleep_until && w.asleep_until > now)
    && w.relaunch?.state !== "waiting" && w.relaunch?.state !== "restarting" && w.relaunch?.state !== "stopped"
    && (!w.updated_at || now - w.updated_at < 86_400_000)).map((w) => w.id));
  // A legacy brain_snapshot can precede the Session list on reconnect.
  if (Array.isArray(refs)) {
    const known = new Set(workers.map((w) => w.id));
    for (const ref of refs) {
      if (ref?.status === "running" && ref.id && !known.has(ref.id) && !ref.handed && (!ref.updated_at || now - Date.parse(ref.updated_at) < 86_400_000)) active.add(ref.id);
    }
  }
  const running = (row: WorkListRow) => row.running_session || (Array.isArray(row.sessions) && row.sessions.find((id) => active.has(id)));
  const triggerIds = new Set(triggerWorks);
  const background = (row: WorkListRow) => Boolean(row.trigger || triggerIds.has(row.id) || maintenance.test(row.id));
  const hidden = (row: WorkListRow, section: WorkSection | "done") =>
    section !== "needs" && section !== "stuck" && !items.get(row.id)?.question?.trim() && background(row);
  const enrich = (row: WorkListRow, section: WorkSection | "done"): WorkListRow => {
    const item = items.get(row.id);
    const joined = Array.isArray(item?.worker_sessions) ? item.worker_sessions.filter((s) => s?.live && !s.ended_at) : [];
    const reports = new Map<string, string>();
    for (const entry of joined) if (entry.summary?.trim()) reports.set(entry.session_id, entry.summary);
    row = { ...row, reports, state: row.state || item?.shown?.state, line: row.line || item?.shown?.line };
    if (section === "waiting") return waitingRow(row, item, now);
    if (section !== "progress") return row;
    const executing = new Set(row.sessions?.filter((id) => {
      const entry = joined.find((s) => s.session_id === id);
      return active.has(id) && (!entry || (entry.state === "running" && !entry.handed));
    }));
    if (row.running_session) executing.add(row.running_session);
    return { ...row, executing: [...executing], steps: row.works?.length ? undefined : outcomeCount(item?.progress) };
  };
  const sent = snapshot?.work_list as Partial<WorkList> | undefined;
  if (sent) {
    const rows = (value: unknown): WorkListRow[] => {
      if (!Array.isArray(value)) return [];
      return (value as WorkListRow[]).filter((r) => r && typeof r.id === "string" && r.id).map((row) => ({
        ...row, title: typeof row.title === "string" ? row.title : "",
        executing: undefined, reports: undefined, steps: undefined, waitKind: undefined, merged: undefined,
        works: Array.isArray(row.works) ? row.works : undefined,
        sessions: Array.isArray(row.sessions) ? row.sessions : undefined,
      }));
    };
    const seen = new Set<string>();
    const add = (row: WorkListRow, section: WorkSection | "done") => {
      const key = row.thing ? `thing:${row.thing}` : `work:${row.id}`;
      if (seen.has(key)) return;
      if (row.parts?.length) {
        const parts: WorkListRow[] = [];
        for (const part of rows(row.parts)) {
          const place = part.section === "needs" || part.section === "stuck" ? part.section
            : (part.section === "progress" || part.section === "fresh") && running(part) ? "progress" : "waiting";
          if (!hidden(part, place)) parts.push(enrich({ ...part, section: place }, place));
        }
        if (!parts.length) return;
        // A legacy thing may have been placed by an unread reply or by a
        // background part. A mixed thing never disappears with that part.
        const first = leadingPart(parts);
        if (parts.length !== row.parts.length) {
          row = { ...first, thing: row.thing, title: row.title, project: first.project ?? row.project,
            works: parts.length > 1 ? parts.map((part) => part.id) : undefined, sessions: parts.flatMap((part) => part.sessions ?? []) };
          section = first.section!;
        } else if (!row.running_session && section !== "needs") section = first.section!;
        row = { ...row, parts: parts.length > 1 ? parts : undefined };
      } else if (hidden(row, section)) return;
      if (section === "progress" && !running(row) && !row.parts?.some((part) => part.section === "progress")) section = "waiting";
      seen.add(key);
      list[section]!.push(enrich(row, section));
    };
    for (const section of ["needs", "progress", "stuck", "waiting", "done"] as const) {
      for (const row of rows(sent[section])) add(row, section);
    }
    for (const row of rows(sent.fresh)) {
      const item = items.get(row.id);
      // Its timestamp dates a Chat reply. Never reuse it as completion.
      const section = row.section === "needs" || row.section === "progress" || row.section === "stuck" || row.section === "waiting"
        ? row.section : item && item.status !== "done" ? "waiting" : "done";
      add({ ...row, at: section === "done" && item?.status === "done" ? item.updated_at : undefined }, section);
    }
    list.told = sent.told ?? {};
    return list;
  }
  const open = new Set([...items.values()].filter((item) => item.status !== "done").map((item) => item.work_id));
  const under = (item: Item) => {
    const into = item.shown?.merged_into;
    return into && into !== item.work_id && open.has(into) && !item.question?.trim() ? into : undefined;
  };
  // Before work_list, only an explicit merge identifies a group. Keep each
  // part addressable, with its own Session evidence and wait.
  const groups = new Map<string, WorkListRow[]>();
  for (const item of items.values()) {
    const live = Array.isArray(item.worker_sessions) ? item.worker_sessions.filter((s) => s?.live && !s.ended_at) : [];
    const sessions = item.worker_sessions?.length ? live.map((s) => s.session_id) : item.attempt_session_id ? [item.attempt_session_id] : [];
    const runningID = item.worker_sessions?.length
      ? live.find((s) => !s.handed && s.state === "running" && active.has(s.session_id))?.session_id
      : sessions.find((id) => active.has(id));
    const row: WorkListRow = {
      id: item.work_id, title: workName(item), state: item.shown?.state, line: item.shown?.line, project: item.shown?.project,
      provider: live.length === 1 ? live[0]!.provider : undefined, sessions,
    };
    const asleep = item.snoozed_until && Date.parse(item.snoozed_until) > now;
    if (item.status === "done") {
      const ended = Date.parse(item.updated_at ?? "");
      if (!hidden(row, "done") && (!Number.isFinite(ended) || now - ended <= 7 * 86_400_000)) list.done!.push({ ...row, at: item.updated_at });
      continue;
    }
    let section: WorkSection;
    if (item.question?.trim() && !asleep) section = "needs";
    else if (item.wake?.kind === "calendar_result") continue;
    else if (asleep) section = "waiting";
    else if (runningID) {
      section = "progress";
      row.running_session = runningID;
      row.ring = item.progress;
    } else if (item.review_delivery?.exhausted) {
      section = "stuck";
      row.condition = "Delivery failed";
      row.at = item.review_delivery.last_failed_at;
    } else if (["turn_failed", "turn_lost", "lease_expired"].includes(item.attention_reason ?? "") && !item.wake && !item.review_delivery?.retry_at) {
      section = "stuck";
      row.condition = "Worker stopped";
      row.at = item.attention_since;
    } else section = "waiting";
    if (hidden(row, section)) continue;
    const key = under(item) ?? item.work_id;
    const parts = groups.get(key) ?? [];
    parts.push(enrich({ ...row, section }, section));
    groups.set(key, parts);
  }
  for (const [id, parts] of groups) {
    const parent = parts.find((part) => part.id === id) ?? parts[0]!;
    const first = leadingPart(parts);
    const section = first.section!;
    list[section].push(parts.length === 1 ? first : {
      ...first, title: parent.title, project: parent.project ?? first.project, thing: id, merged: true, works: parts.map((part) => part.id), parts,
      sessions: parts.flatMap((part) => part.sessions ?? []), ring: undefined, steps: undefined,
    });
  }
  list.waiting.sort((a, b) => (Date.parse(a.until ?? "") || Infinity) - (Date.parse(b.until ?? "") || Infinity));
  list.done!.sort((a, b) => (Date.parse(b.at ?? "") || 0) - (Date.parse(a.at ?? "") || 0));
  return list;
}

/** Where the list has a Work: its section, or none (it is closed, or a Trigger's at rest). */
export function sectionOf(list: WorkList, workId: string): WorkSection | undefined {
  for (const section of SECTIONS) {
    for (const row of list[section]) {
      const part = row.parts?.find((work) => work.id === workId);
      if (part) return part.section ?? section;
      if (row.id === workId || row.works?.includes(workId)) return section;
    }
  }
  return undefined;
}

/** A thing's row, while it has a row. */
export function thingRow(list: WorkList, thing: string): WorkListRow | undefined {
  return SECTIONS.flatMap((section) => list[section]).find((row) => row.thing === thing);
}

/** The row a Work is in, with its section. */
export function rowOfWork(list: WorkList, workId: string): WorkListRow | undefined {
  return SECTIONS.flatMap((section) => list[section]).find((row) => row.id === workId || row.works?.includes(workId));
}

/** Whether this computer keeps things: one from before them cannot move a Work. */
export function hasThings(list: WorkList): boolean {
  return SECTIONS.some((section) => list[section].some((row) => row.thing && !row.merged));
}

/** The rows a Work can move into: every other one but those Mewla made itself (a Trigger's event, a Calendar run). */
export function moveTargets(list: WorkList, workId: string): WorkListRow[] {
  const own = rowOfWork(list, workId);
  if (!own || own.trigger || !hasThings(list)) return [];
  return SECTIONS.flatMap((section) => list[section]).filter((row) => row !== own && !row.trigger);
}

/** A row's Works by the section each is in, in the page's order: a thing of one Work is that Work. */
export function rowSections(list: WorkList, row: WorkListRow): { section: WorkSection; rows: WorkListRow[] }[] {
  const at = SECTIONS.find((section) => list[section].some((other) => other.id === row.id)) ?? "waiting";
  const parts = row.parts ?? [row];
  return SECTIONS.map((section) => ({ section, rows: parts.filter((part) => (row.parts ? part.section : at) === section) })).filter((part) => part.rows.length);
}

/** The news of what a page shows: the given Works among those Brain told of, each with its replies nobody has seen. */
export function newsOf(list: WorkList, workIds: readonly string[]): News {
  return Object.fromEntries(workIds.flatMap((id) => (list.told?.[id]?.length ? [[id, list.told[id]!] as const] : [])));
}

/** The slips with a Work's page saying what the list does: a waiting Work whose Worker is on it works, one Brain has read waits. */
export function placedSurface(surface: BrainWorkSurface, list: WorkList): BrainWorkSurface {
  const place = (slip: BrainWorkSlip): BrainWorkSlip => {
    const section = sectionOf(list, slip.workId);
    if (section === "progress" && (slip.group === "waiting" || slip.group === "queued")) return { ...slip, group: "running", status: "running", statusLabel: "Working" };
    if (section === "waiting" && slip.group === "running") return { ...slip, group: "waiting", status: "blocked", statusLabel: "Waiting" };
    if (section === "stuck") return { ...slip, ...(slip.group === "running" ? { group: "waiting" as const, status: "blocked" as const } : {}), statusLabel: "Blocked" };
    return slip;
  };
  const slips = surface.slips.map(place);
  const counts = { ...surface.counts };
  for (const group of Object.keys(counts) as (keyof typeof counts)[]) counts[group] = slips.filter((slip) => slip.group === group).length;
  return { slips, counts };
}

/** The ring round a row's mark. */
export function ringMark(row: WorkListRow): ProgressMark | undefined {
  return progressMark(row.ring, { running: true });
}

/** The next look at a wait, always with the device's local clock time. */
export function waitDay(until: string | undefined, now: number, clock?: CalendarClock): string {
  const at = new Date(until ?? "");
  if (!Number.isFinite(at.getTime())) return "";
  // The native JS runtime knows only UTC. Use the same zone and hour
  // preference as Today and the Work detail whenever a host clock is present.
  if (clock) {
    const { zones, format } = clock;
    const zone = zones.device;
    const ms = at.getTime();
    const key = zones.dateKey(ms, zone);
    const day = key === dayKey(clock) ? "Today" : key === dayKey(clock, 1) ? "Tomorrow"
      : ms > now && ms - now < 6 * 86_400_000 ? format.weekday(ms, zone).slice(0, 3)
      : Math.abs(ms - now) < 300 * 86_400_000 ? format.shortDate(ms, zone) : key;
    return `${day} ${format.time(ms, zone)}`;
  }
  const day = new Date(now);
  const time = formatDate(at, DateStyle.time);
  if (at.toDateString() === day.toDateString()) return `Today ${time}`;
  day.setDate(day.getDate() + 1);
  if (at.toDateString() === day.toDateString()) return `Tomorrow ${time}`;
  const ahead = at.getTime() - now;
  const date = ahead > 0 && ahead < 6 * 86_400_000
    ? formatDate(at, DateStyle.weekday)
    : formatDate(at, DateStyle.shortDate, Math.abs(ahead) < 300 * 86_400_000 ? undefined : { year: "numeric" });
  return `${date} ${time}`;
}

/** How long a row has been stuck, in whole days: "18d". */
export function stuckFor(since: string | undefined, now: number): string {
  const ms = since ? now - Date.parse(since) : NaN;
  return Number.isFinite(ms) ? `${Math.max(1, Math.floor(ms / 86_400_000))}d` : "";
}
