/**
 * Getting back to an earlier message: the person's search of their history with Brain
 * (`brain_history_search`) and a Brain thread read around any of its messages
 * (`brain_history_page`). A chat is sent only its newest events (240), so a hit older than those opens
 * in a window of its own that pages older and newer from its ends, until its newest end reaches what
 * the live chat holds and the two are one again.
 */
import type { Frame } from "../transport";
import { normalizeCodexConversation, type CodexConversationEvent } from "../conversation/conversation";
import { dateFormatter, dayKeyFromTimestamp, formatDateDividerLabel } from "../timeline/dates";

/** What a request needs of the connection (Transport; tests pass a stand-in). */
export interface HistoryTransport {
  request<T = Frame>(type: string, body: Record<string, unknown>, options: { reply: string; errors?: string[]; timeoutMs?: number; signal?: AbortSignal }): Promise<T>;
}

/** A run of a hit's text; `hit` marks what matched. */
export interface HistorySegment {
  text: string;
  hit: boolean;
}

export type HistoryWho = "user" | "brain" | "work";

export interface HistoryHit {
  id: string;
  /** The Brain thread it is in. */
  threadId: string;
  /** Milliseconds since the epoch. */
  at: number;
  who: HistoryWho;
  workId?: string;
  segments: HistorySegment[];
}

export interface HistoryResult {
  query: string;
  /** Newest first. */
  hits: HistoryHit[];
  /** All the matches there are; more than `hits` when the limit cut them. */
  total: number;
}

export interface HistorySearch {
  query: string;
  /** One thread only (this chat); none searches every thread. */
  threadId?: string;
  from?: "user" | "brain" | "work";
  limit?: number;
}

/** A search, refused for an empty query. The first after an upgrade may wait for the index to rebuild. */
export async function searchHistory(transport: HistoryTransport, search: HistorySearch, signal?: AbortSignal): Promise<HistoryResult> {
  const query = search.query.trim();
  if (!query) return { query, hits: [], total: 0 };
  const frame = await transport.request<Frame>(
    "brain_history_search",
    { query, ...(search.threadId ? { thread_id: search.threadId } : {}), ...(search.from ? { from: search.from } : {}), ...(search.limit ? { limit: search.limit } : {}) },
    { reply: "brain_history_search", errors: ["error"], timeoutMs: 35_000, signal },
  );
  const hits = Array.isArray(frame.hits) ? frame.hits.map(historyHit).filter((hit): hit is HistoryHit => hit !== null) : [];
  return { query, hits, total: typeof frame.total === "number" ? Math.max(frame.total, hits.length) : hits.length };
}

function historyHit(value: unknown): HistoryHit | null {
  if (!value || typeof value !== "object") return null;
  const raw = value as Record<string, unknown>;
  const who = raw.who === "user" || raw.who === "brain" || raw.who === "work" ? raw.who : null;
  const at = typeof raw.at === "string" ? Date.parse(raw.at) : NaN;
  if (typeof raw.id !== "string" || !raw.id || typeof raw.conversation_id !== "string" || !who || !Number.isFinite(at)) return null;
  const segments = Array.isArray(raw.segments)
    ? raw.segments
        .filter((segment): segment is { text: string; hit?: unknown } => Boolean(segment) && typeof (segment as { text?: unknown }).text === "string")
        .map((segment) => ({ text: segment.text, hit: segment.hit === true }))
    : [];
  return { id: raw.id, threadId: raw.conversation_id, at, who, ...(typeof raw.work_id === "string" && raw.work_id ? { workId: raw.work_id } : {}), segments };
}

/** The timeline row a hit is in: a Work's results are one card per Work. */
export function rowIdOfHit(hit: Pick<HistoryHit, "id" | "who" | "workId">): string {
  return hit.who === "work" && hit.workId ? `brain-work:${hit.workId}` : hit.id;
}

/** How many rows a page takes on each side of where it opens or continues. */
export const HISTORY_PAGE_SIDE = 40;

/** A run of one thread's events read from history, oldest first. */
export interface HistoryWindow {
  threadId: string;
  events: CodexConversationEvent[];
  /** There are rows before the first / after the last. */
  older: boolean;
  newer: boolean;
}

export interface HistoryPageRequest {
  threadId: string;
  /** The message the page is around (included). */
  id: string;
  before: number;
  after: number;
}

export async function historyPage(transport: HistoryTransport, page: HistoryPageRequest, signal?: AbortSignal): Promise<HistoryWindow> {
  const frame = await transport.request<Frame>(
    "brain_history_page",
    { thread_id: page.threadId, id: page.id, before: page.before, after: page.after },
    { reply: "brain_history_page", errors: ["error"], timeoutMs: 15_000, signal },
  );
  return {
    threadId: typeof frame.thread_id === "string" ? frame.thread_id : page.threadId,
    events: normalizeCodexConversation({ available: true, events: frame.events }).events,
    older: frame.older === true,
    newer: frame.newer === true,
  };
}

/** The window opened at a message: HISTORY_PAGE_SIDE rows on each side of it. */
export function openWindow(transport: HistoryTransport, threadId: string, id: string, signal?: AbortSignal): Promise<HistoryWindow> {
  return historyPage(transport, { threadId, id, before: HISTORY_PAGE_SIDE, after: HISTORY_PAGE_SIDE }, signal);
}

/** The window with the rows before its first (the page ends with that row, which it already holds). */
export function withOlder(window: HistoryWindow, page: HistoryWindow): HistoryWindow {
  const have = new Set(window.events.map((event) => event.id));
  const fresh = page.events.filter((event) => !have.has(event.id));
  return { ...window, events: [...fresh, ...window.events], older: page.older };
}

/** The window with the rows after its last. */
export function withNewer(window: HistoryWindow, page: HistoryWindow): HistoryWindow {
  const have = new Set(window.events.map((event) => event.id));
  const fresh = page.events.filter((event) => !have.has(event.id));
  return { ...window, events: [...window.events, ...fresh], newer: page.newer };
}

/** Reads older rows from the window's first. */
export async function loadOlder(transport: HistoryTransport, window: HistoryWindow, signal?: AbortSignal): Promise<HistoryWindow> {
  const first = window.events[0];
  if (!first || !window.older) return window;
  return withOlder(window, await historyPage(transport, { threadId: window.threadId, id: first.id, before: HISTORY_PAGE_SIDE, after: 0 }, signal));
}

/** Reads newer rows from the window's last. */
export async function loadNewer(transport: HistoryTransport, window: HistoryWindow, signal?: AbortSignal): Promise<HistoryWindow> {
  const last = window.events[window.events.length - 1];
  if (!last || !window.newer) return window;
  return withNewer(window, await historyPage(transport, { threadId: window.threadId, id: last.id, before: 0, after: HISTORY_PAGE_SIDE }, signal));
}

/**
 * The window has reached what the live chat holds (its newest row is one of the live events, or there is
 * nothing newer): from here the live chat shows it, with the reader's place kept by the row ids they share.
 */
export function reachesLive(window: HistoryWindow, liveIds: ReadonlySet<string>): boolean {
  if (!window.newer) return true;
  const last = window.events[window.events.length - 1];
  return Boolean(last && liveIds.has(last.id));
}

/**
 * Stepping through the hits of one chat: `index` 0 is the newest. "4 of 25" counts from the newest; older
 * moves up the chat, newer down. The ends stop rather than wrap: wrapping from the oldest to the newest would
 * jump across the whole history without the person asking.
 */
export interface FindPlace {
  hits: readonly HistoryHit[];
  total: number;
  index: number;
}

export function findCounter(place: FindPlace): string {
  if (place.hits.length === 0) return "No results";
  return `${place.index + 1} of ${place.total}`;
}

export function stepOlder(place: FindPlace): FindPlace {
  return place.index + 1 < place.hits.length ? { ...place, index: place.index + 1 } : place;
}

export function stepNewer(place: FindPlace): FindPlace {
  return place.index > 0 ? { ...place, index: place.index - 1 } : place;
}

/**
 * Latest-wins search as the person types: each change waits `delayMs` for the next keystroke, and an answer
 * to a query that is no longer the field's is dropped.
 */
export class LiveHistorySearch {
  private timer: ReturnType<typeof setTimeout> | null = null;
  private abort: AbortController | null = null;
  private asked = 0;

  constructor(
    private readonly run: (query: string, signal: AbortSignal) => Promise<HistoryResult>,
    private readonly onResult: (result: HistoryResult | null, error?: Error) => void,
    private readonly delayMs = 180,
  ) {}

  set(query: string): void {
    const asked = ++this.asked;
    if (this.timer) clearTimeout(this.timer);
    this.abort?.abort();
    this.abort = null;
    if (!query.trim()) {
      this.timer = null;
      this.onResult(null);
      return;
    }
    this.timer = setTimeout(() => {
      this.timer = null;
      const abort = new AbortController();
      this.abort = abort;
      this.run(query, abort.signal).then(
        (result) => asked === this.asked && this.onResult(result),
        (error: unknown) => asked === this.asked && !abort.signal.aborted && this.onResult(null, error instanceof Error ? error : new Error(String(error))),
      );
    }, this.delayMs);
  }

  stop(): void {
    this.asked += 1;
    if (this.timer) clearTimeout(this.timer);
    this.timer = null;
    this.abort?.abort();
    this.abort = null;
  }
}

/** The person's words for who wrote a hit. */
export function whoLabel(who: HistoryWho): string {
  return who === "user" ? "You" : who === "work" ? "Work" : "Brain";
}

/** "From me" / "Brain" in the hit list: offered only when both sides have hits. */
export type HistoryFilter = "all" | "user" | "brain";

export function filtersOffered(hits: readonly HistoryHit[]): boolean {
  return hits.some((hit) => hit.who === "user") && hits.some((hit) => hit.who !== "user");
}

export function filterHits(hits: readonly HistoryHit[], filter: HistoryFilter): readonly HistoryHit[] {
  if (filter === "all") return hits;
  return hits.filter((hit) => (filter === "user" ? hit.who === "user" : hit.who !== "user"));
}

export interface HitDay {
  key: string;
  /** "Today", "Yesterday", "November 20": the chat's own day labels. */
  label: string;
  hits: { hit: HistoryHit; index: number }[];
}

/** Hits (newest first) in runs of one day each, keeping each hit's place in the list it came from. */
export function hitsByDay(hits: readonly HistoryHit[]): HitDay[] {
  const days: HitDay[] = [];
  hits.forEach((hit, index) => {
    const stamp = new Date(hit.at).toISOString();
    const key = dayKeyFromTimestamp(stamp) ?? "";
    const last = days[days.length - 1];
    if (last && last.key === key) last.hits.push({ hit, index });
    else days.push({ key, label: formatDateDividerLabel(stamp) ?? "", hits: [{ hit, index }] });
  });
  return days;
}

const clockTime = dateFormatter({ hour: "2-digit", minute: "2-digit", hour12: false });

/** A hit's time of day, "16:55". */
export function hitTime(hit: Pick<HistoryHit, "at">): string {
  return clockTime.format(new Date(hit.at));
}

/**
 * A page's rows with its matches among them, also those the chat leaves out (`aside`), each in its place. A Work has
 * one card: where its newest result is the match, the one the chat shows elsewhere gives way to it.
 */
export function withMatches<T extends { id?: unknown; aside?: unknown; source?: unknown; work_id?: unknown }>(events: readonly T[], found: ReadonlySet<string>): T[] {
  const isCard = (event: T) => event.source === "work_result";
  const brought = events.filter((event) => event.aside === true && found.has(String(event.id)));
  const works = new Set(brought.filter(isCard).map((event) => event.work_id));
  return events.map((event) => (brought.includes(event) ? { ...event, aside: false } : isCard(event) && works.has(event.work_id) ? { ...event, aside: true } : event));
}
