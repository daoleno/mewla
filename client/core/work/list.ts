/**
 * The Work page as the computer sends it (`brain_snapshot.work_list`, daemon brain/work_list.go): every open thing in
 * one section, in order, one row each. The app draws these rows and counts them; it decides nothing about where a Work
 * stands, so the phone, the Mac, the web and the widget say the same.
 */
import { DateStyle, formatDate } from "../timeline/dates";
import { listTime } from "../sessions/listRow";
import { progressMark, type JudgedProgressStage, type ProgressMark } from "./judgedProgress";
import { workOfSnapshot } from "./brainWork";
import { workName, type BrainWorkSlip, type BrainWorkSurface } from "./surface";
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
  /** A part's own section; for a row in New, the one it goes to once it is seen (none: it is done). */
  section?: WorkSection;
  title: string;
  /** Where it stands in a few words ("Drafting"), and in a sentence. */
  state?: string;
  line?: string;
  project?: string;
  /** The agent whose mark it carries; absent for several Works, or one no Worker joined. */
  provider?: string;
  /** The live Worker Sessions it stands for. */
  sessions?: string[];
  ring?: { stage: JudgedProgressStage; percent: number };
  /** A Trigger's own Work: its eye. */
  trigger?: boolean;
  /** When Brain told of it; when it ended; since when it is stuck. */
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
export const SECTIONS: readonly WorkSection[] = ["needs", "fresh", "progress", "stuck", "waiting"];

/**
 * The snapshot's list. A computer before it sends each Work's own status only: that is where its row goes. There the
 * Works its Triggers fire into (`triggerWorks`) have a row only while something is done or asked about one, and a Work
 * shown under another is in that one's row.
 */
export function workListOf(snapshot: Record<string, unknown> | null | undefined, triggerWorks: readonly string[] = []): WorkList {
  const sent = snapshot?.work_list as Partial<Record<WorkSection, unknown>> | undefined;
  if (sent) {
    const rows = (value: unknown) => (Array.isArray(value) ? (value as WorkListRow[]).filter((row) => row && typeof row.id === "string") : []);
    const { done, told } = sent as { done?: unknown; told?: WorkList["told"] };
    return { ...(Object.fromEntries(SECTIONS.map((section) => [section, rows(sent[section])])) as Record<WorkSection, WorkListRow[]>), done: rows(done), told: told ?? {} };
  }
  const list: WorkList = { needs: [], fresh: [], progress: [], stuck: [], waiting: [] };
  const work = workOfSnapshot(snapshot);
  const items = ([...work.current, ...work.open] as (BrainOpenWork & Partial<BrainCurrentWork>)[]).filter((item) => item.status !== "cancelled");
  const open = new Set(items.filter((item) => item.status !== "done").map((item) => item.work_id));
  const under = (item: BrainOpenWork & Partial<BrainCurrentWork>) => {
    const into = item.shown?.merged_into;
    return into && into !== item.work_id && open.has(into) && !item.question?.trim() ? into : undefined;
  };
  for (const item of items) {
    const active = item.status === "running" || item.status === "needs_input" || Boolean(item.question?.trim());
    if (under(item) || (!active && triggerWorks.includes(item.work_id))) continue;
    const parts = items.filter((other) => under(other) === item.work_id);
    const sessions = item.worker_sessions?.filter((worker) => worker.live).map((worker) => worker.session_id) ?? [];
    const own = item.attempt_session_id;
    const row: WorkListRow = {
      id: item.work_id, ...(parts.length ? { works: [item, ...parts].map((part) => part.work_id) } : {}), title: workName(item), state: item.shown?.state, line: item.shown?.line, project: item.shown?.project,
      provider: item.worker_sessions?.length === 1 ? item.worker_sessions[0]!.provider : undefined,
      sessions: own && !sessions.includes(own) ? [...sessions, own] : sessions, ring: item.progress, at: item.updated_at,
    };
    if (item.status !== "done" && item.question?.trim()) list.needs.push(row);
    else if (item.status !== "done") list[item.status === "running" || item.status === "needs_input" ? "progress" : "waiting"].push(row);
    else if (item.unread_result) list.fresh.push(row);
  }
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

/**
 * A thing's sections while its page is open: a Work that was new there stays under New once it is seen (`read`), and has
 * no second row below. One that asks the person now is where it asks.
 */
export function holdNew(sections: readonly { section: WorkSection; rows: WorkListRow[] }[], held: ReadonlyMap<string, WorkListRow>): { section: WorkSection; rows: (WorkListRow & { read?: boolean })[] }[] {
  const rowsOf = (section: WorkSection) => sections.find((part) => part.section === section)?.rows ?? [];
  const now = new Map(rowsOf("fresh").map((row) => [row.id, row] as const));
  const asks = new Set(rowsOf("needs").map((row) => row.id));
  const stays = [...held].filter(([id]) => !asks.has(id)).map(([id, row]) => now.get(id) ?? { ...row, read: true });
  const staying = new Set(stays.map((row) => row.id));
  return SECTIONS.map((section) => ({
    section,
    rows: section === "fresh" ? [...rowsOf("fresh").filter((row) => !staying.has(row.id)), ...stays] : rowsOf(section).filter((row) => !staying.has(row.id)),
  })).filter((part) => part.rows.length);
}

/** The slips with a Work's page saying what the list does: a waiting Work whose Worker is on it works, one Brain has read waits. */
export function placedSurface(surface: BrainWorkSurface, list: WorkList): BrainWorkSurface {
  const place = (slip: BrainWorkSlip): BrainWorkSlip => {
    const section = sectionOf(list, slip.workId);
    if (section === "progress" && (slip.group === "waiting" || slip.group === "queued")) return { ...slip, group: "running", status: "running", statusLabel: "Working" };
    if (section === "waiting" && slip.group === "running") return { ...slip, group: "waiting", status: "blocked", statusLabel: "Waiting" };
    if (section === "stuck") return { ...slip, ...(slip.group === "running" ? { group: "waiting" as const, status: "blocked" as const } : {}), statusLabel: "Stuck" };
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
