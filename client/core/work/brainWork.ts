import type { CalendarTransport } from "../calendar/calendar";
import type { Frame } from "../transport";
import type { BrainCurrentWork, BrainOpenWork, BrainWorkDetail, BrainWorkUserActionKind } from "./types";
import { parseWorkDeliverables, parseWorkThread } from "./thread";

/** The Work parts of `brain_snapshot.brain`. */
export function workOfSnapshot(snapshot: Record<string, unknown> | null | undefined): {
  current: BrainCurrentWork[];
  open: BrainOpenWork[];
} {
  const list = <T>(value: unknown): T[] => (Array.isArray(value) ? (value as T[]).filter((v) => v && typeof v === "object" && typeof (v as { work_id?: unknown }).work_id === "string") : []);
  return {
    current: list<BrainCurrentWork>(snapshot?.current_work),
    open: list<BrainOpenWork>(snapshot?.open_work).filter((work) => work.status !== "done" && work.status !== "cancelled"),
  };
}

export interface WorkActionResult {
  status?: string;
  /** "uncertain": sent, but Brain may not have it. */
  admission?: string;
}

/**
 * Tells Brain what you decided about a Work: reply (an answer, or free text), close,
 * dismiss, stop (closes its Worker too) or snooze. The daemon broadcasts the new
 * snapshot after it. A timeout means it may still have reached Brain.
 */
export async function workAction(
  transport: CalendarTransport,
  workId: string,
  action: BrainWorkUserActionKind,
  options: { text?: string; snoozeSeconds?: number; attachments?: readonly unknown[] } = {},
): Promise<WorkActionResult> {
  try {
    const frame = await transport.request<Frame>("brain_work_action", {
      id: workId,
      action,
      ...(options.text ? { text: options.text } : {}),
      // Files picked into the reply, already on the computer (core/files uploads).
      ...(options.attachments?.length ? { attachments: options.attachments } : {}),
      ...(options.snoozeSeconds ? { snooze_seconds: options.snoozeSeconds } : {}),
    }, { reply: "brain_work_action", errors: ["error", "brain_work_action_failed"], timeoutMs: 30_000 });
    return { status: frame.status as string | undefined, admission: (frame.admission as string | undefined) || undefined };
  } catch (error) {
    const message = error instanceof Error ? error.message : "";
    throw new Error(/timed out/.test(message) ? "Timed out. The action may still have reached Brain." : message || "Brain could not take that action.");
  }
}

/** A field of a Work's row the person sets (⋯ › Rename, Move to project, Kind, Move to…). `with` names another Work whose thing it joins, empty its own; `thing_name` names the thing. */
export type WorkShownField = "title" | "project" | "kind" | "with" | "thing_name";

/** The kinds a Work can be (daemon brain/kind_judge.go WorkKinds), in the menu's order. */
export const WORK_KINDS = ["build", "fix", "review", "research", "ops", "release", "design", "other"] as const;

/**
 * Sets how a Work reads in the person's list (`brain_work_shown_set`): their title or project, which the judge
 * then keeps, or the Work it shows under. An empty value hands it back. The list follows from the next snapshot.
 */
export async function setWorkShown(transport: CalendarTransport, workId: string, field: WorkShownField, value: string): Promise<void> {
  try {
    await transport.request<Frame>("brain_work_shown_set", { id: workId, name: field, text: value }, { reply: "brain_work_shown_set", errors: ["error", "brain_work_shown_set_failed"], timeoutMs: 15_000 });
  } catch (error) {
    const message = error instanceof Error ? error.message : "";
    throw new Error(/timed out/.test(message) ? "Timed out. It may still have been saved." : message || "The computer could not save that.");
  }
}

/** What the computer says of a Work it does not have (daemon/server `brainWorkActionMessage`, ErrWorkNotFound). */
export const WORK_MISSING = "This Work no longer exists.";

/** One Work's page, current or closed (`brain_work_detail`): who worked on it. */
export async function workDetail(transport: CalendarTransport, workId: string): Promise<BrainWorkDetail> {
  const frame = await transport.request<Frame>("brain_work_detail", { id: workId }, { reply: "brain_work_detail", errors: ["error", "brain_work_detail_failed"], timeoutMs: 15_000 });
  const work = frame.work as BrainWorkDetail | undefined;
  // A page is only ever this Work's: an answer about another (or none) is "not found", never borrowed (craft V10).
  if (!work?.work_id || work.work_id !== workId) throw new Error(WORK_MISSING);
  return {
    ...work,
    worker_sessions: work.worker_sessions ?? [],
    thread: parseWorkThread(work.thread),
    thread_earlier: typeof work.thread_earlier === "number" ? work.thread_earlier : 0,
    deliverables: parseWorkDeliverables(work.deliverables),
  };
}

/**
 * The person saw what Brain told them of these Works: in the reply `messageId` on screen in Chat, else on their page or
 * under New (then all of the thing they are in).
 */
export function toldSeen(transport: CalendarTransport, workIds: readonly string[], messageId?: string): void {
  if (!workIds.length) return;
  try {
    transport.send({ type: "brain_told_seen", work_ids: [...workIds], ...(messageId ? { message_id: messageId } : {}) });
  } catch {
    // Said again the next time it shows.
  }
}

/** Marks a Work's result read, so a closed Work leaves the list. */
export function markWorkRead(transport: CalendarTransport, workId: string): void {
  try {
    transport.send({ type: "brain_work_read", id: workId });
  } catch {
    // Read again next time it is opened.
  }
}
