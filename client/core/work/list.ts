/**
 * The Work page as the computer sends it (`brain_snapshot.work_list`, daemon brain/work_list.go): every open thing in
 * one section, in order. Older lists need a live Session to establish execution and may still put news first.
 */
import { DateStyle, formatDate } from "../timeline/dates";
import { listTime } from "../sessions/listRow";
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
  kind?: string;
  created_at?: string;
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

/**
 * The snapshot's list. A computer before it sends each Work's own status only: that is where its row goes. There the
 * Works its Triggers fire into (`triggerWorks`) have a row only while something is done or asked about one, and a Work
 * shown under another is in that one's row.
 */
export function workListOf(snapshot: Record<string, unknown> | null | undefined, triggerWorks: readonly string[] = [], workers: readonly Worker[] = [], now = Date.now()): WorkList {
  const list: WorkList = { needs: [], fresh: [], progress: [], stuck: [], waiting: [], done: [] };
  const work = workOfSnapshot(snapshot);
  const items = new Map<string, BrainOpenWork & Partial<BrainCurrentWork>>();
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
  const sent = snapshot?.work_list as Partial<WorkList> | undefined;
  if (sent) {
    const rows = (value: unknown): WorkListRow[] => {
      if (!Array.isArray(value)) return [];
      return (value as WorkListRow[]).filter((r) => r && typeof r.id === "string" && r.id).map((row) => ({
        ...row, title: typeof row.title === "string" ? row.title : "",
        works: Array.isArray(row.works) ? row.works : undefined,
        sessions: Array.isArray(row.sessions) ? row.sessions : undefined,
      }));
    };
    const seen = new Set<string>();
    const add = (row: WorkListRow, section: WorkSection | "done") => {
      const key = row.thing ? `thing:${row.thing}` : `work:${row.id}`;
      if (seen.has(key)) return;
      seen.add(key);
      if (row.parts) {
        const parts = rows(row.parts).map((part) => {
          const section = part.section;
          if (section === "needs" || section === "stuck") return part;
          if ((section === "progress" || section === "fresh") && running(part)) {
            return { ...part, section: "progress" as const, steps: outcomeCount(items.get(part.id)?.progress) };
          }
          return { ...part, section: "waiting" as const };
        });
        row = { ...row, parts: parts.length ? parts : undefined };
        // An older aggregate could have been picked by news instead of
        // execution. Recover the strongest actual part before placing it.
        if (parts.length && !row.running_session && section !== "needs") {
          section = parts.some((r) => r.section === "progress") ? "progress" : parts.some((r) => r.section === "stuck") ? "stuck" : "waiting";
        }
      }
      if (section === "progress" && !running(row) && !row.parts?.some((part) => part.section === "progress")) section = "waiting";
      if (section === "progress" && !row.works?.length) row = { ...row, steps: outcomeCount(items.get(row.id)?.progress) };
      list[section]!.push({ ...row, kind: items.get(row.id)?.shown?.kind });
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
  const under = (item: BrainOpenWork & Partial<BrainCurrentWork>) => {
    const into = item.shown?.merged_into;
    return into && into !== item.work_id && open.has(into) && !item.question?.trim() ? into : undefined;
  };
  const members = new Map<string, string[]>();
  for (const item of items.values()) {
    const parent = under(item);
    if (parent) members.set(parent, [...(members.get(parent) ?? []), item.work_id]);
  }
  for (const item of items.values()) {
    if (under(item)) continue;
    const parts = members.get(item.work_id) ?? [];
    const ids = [item.work_id, ...parts];
    const sessions = ids.flatMap((id) => {
      const part = items.get(id)!;
      if (Array.isArray(part.worker_sessions) && part.worker_sessions.length) return part.worker_sessions.filter((s) => s?.live && !s.handed && s.state === "running" && !s.ended_at).map((s) => s.session_id);
      return part.attempt_session_id ? [part.attempt_session_id] : [];
    });
    const row: WorkListRow = {
      id: item.work_id, ...(parts.length ? { works: ids } : {}), title: workName(item), state: item.shown?.state, line: item.shown?.line, project: item.shown?.project,
      provider: item.worker_sessions?.length === 1 ? item.worker_sessions[0]!.provider : undefined,
      sessions, ring: parts.length ? undefined : item.progress, steps: parts.length ? undefined : outcomeCount(item.progress),
      until: item.wake?.until ?? item.wake?.next_attempt_at, kind: item.shown?.kind,
    };
    const asleep = item.snoozed_until && Date.parse(item.snoozed_until) > now;
    if (item.status === "done") {
      const ended = Date.parse(item.updated_at ?? "");
      if (!Number.isFinite(ended) || now - ended <= 7 * 86_400_000) list.done!.push({ ...row, at: item.updated_at });
    } else if (item.question?.trim() && !asleep) list.needs.push({ ...row, at: item.attention_since });
    else if (item.wake?.kind === "calendar_result") continue;
    else if (asleep) list.waiting.push({ ...row, until: item.snoozed_until });
    else if (running(row)) list.progress.push(row);
    else if (item.review_delivery?.exhausted) list.stuck.push({ ...row, condition: "Delivery failed", at: item.review_delivery.last_failed_at });
    else if (!triggerWorks.includes(item.work_id)) list.waiting.push(row);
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
  return SECTIONS.some((section) => list[section].some((row) => row.thing));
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

/** When a wait is looked at again: "7:00 PM" today, "Tomorrow", "Sat" this week, else "Dec 30". */
export function waitDay(until: string | undefined, now: number): string {
  const at = until ? new Date(until) : undefined;
  if (!at || !Number.isFinite(at.getTime())) return "";
  if (at.getTime() < now) return listTime(at.getTime(), new Date(now));
  const day = new Date(now);
  if (at.toDateString() === day.toDateString()) return formatDate(at, DateStyle.time);
  day.setDate(day.getDate() + 1);
  if (at.toDateString() === day.toDateString()) return "Tomorrow";
  if (at.getTime() - now < 6 * 86_400_000) return formatDate(at, DateStyle.weekday);
  // "Jan 7" can only be the coming one; the year is said when it is most of a year away.
  return formatDate(at, DateStyle.shortDate, at.getTime() - now < 300 * 86_400_000 ? undefined : { year: "numeric" });
}

/** How long a row has been stuck, in whole days: "18d". */
export function stuckFor(since: string | undefined, now: number): string {
  const ms = since ? now - Date.parse(since) : NaN;
  return Number.isFinite(ms) ? `${Math.max(1, Math.floor(ms / 86_400_000))}d` : "";
}
