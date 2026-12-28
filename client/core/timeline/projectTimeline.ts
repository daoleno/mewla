import { sameResultActions } from "../work/resultActions";
import {
  conversationChoicesEqual,
  conversationSubagentsEqual,
  conversationToolsEqual,
  type CodexConversationEvent,
} from "../conversation/conversation";
import { compareConversationEvents } from "../conversation/reconciliation";
import { buildTimelineFromSortedEvents } from "./model";
import { sameReactions } from "./reactions";
import type { TimelineItem } from "./types";
import { isWaitSessionPoll } from "./toolCallDetails";
import {
  isTimelineProjectionPerfEnabled,
  recordTimelineProjectionSample,
  type TimelineProjectionFallbackReason,
  type TimelineProjectionMode,
} from "./perf";

export type TimelineProjectionCache = {
  sortedEvents: CodexConversationEvent[];
  items: TimelineItem[];
  /**
   * Computed on canonical full projection. When false, incremental replacement
   * is unsafe (duplicate event/item ids) and must full-fallback. Inherited on
   * proved same-id incremental updates — never re-scanned on the hot path.
   */
  incrementalSafe: boolean;
  /** Present only when incrementalSafe; O(1) item lookup without findIndex. */
  itemIndexById: ReadonlyMap<string, number> | null;
};

export type TimelineEventOrderSource =
  | "cached-ids"
  | "already-sorted"
  | "sorted";

export type TimelineProjectionResult = {
  items: TimelineItem[];
  cache: TimelineProjectionCache;
  mode: TimelineProjectionMode;
  fallbackReason?: TimelineProjectionFallbackReason;
  dirtyStart?: number;
  dirtyEnd?: number;
  stableRowReuse: number;
  stableRowChurn: number;
  /** How event order was established for this projection (exactly one sort when "sorted"). */
  eventOrder: TimelineEventOrderSource;
};

/**
 * Canonical timeline projection entry.
 * Full path uses `buildTimelineFromSortedEvents` after at most one order resolve.
 * Incremental path runs only when a bounded same-id/same-kind message streaming
 * mutation is proven; otherwise falls back without forking presentation semantics.
 *
 * Turn-focus aliases are owned by `useInterfaceTimelineItems` after projection —
 * this API never accepts or caches aliases.
 */
export function projectTimeline(
  events: CodexConversationEvent[],
  previous: TimelineProjectionCache | null | undefined,
): TimelineProjectionResult {
  const measure = isTimelineProjectionPerfEnabled();
  const started = measure ? nowMs() : 0;

  if (!previous) {
    return finishFull(
      resolveProjectionEventOrder(events, null),
      started,
      measure,
      "no-cache",
    );
  }

  const ordered = resolveProjectionEventOrder(events, previous);
  const sortedEvents = ordered.sortedEvents;

  if (sortedEvents.length !== previous.sortedEvents.length) {
    const appended = tryProvenSingleEventAppend(
      sortedEvents,
      previous,
      started,
      measure,
      ordered.source,
    );
    if (appended) {
      return appended;
    }
    const prepended = tryProvenEventPrepend(
      sortedEvents,
      previous,
      started,
      measure,
      ordered.source,
    );
    if (prepended) {
      return prepended;
    }
    return finishFull(ordered, started, measure, "length-change");
  }

  // Uniqueness/item-id eligibility lives on the cache from the last full
  // projection. Do not allocate Sets on the streaming hot path.
  if (!previous.incrementalSafe || !previous.itemIndexById) {
    return finishFull(ordered, started, measure, "duplicate-event-id");
  }

  let dirtyIndex = -1;
  for (let index = 0; index < sortedEvents.length; index += 1) {
    const nextEvent = sortedEvents[index];
    const previousEvent = previous.sortedEvents[index];
    if (nextEvent.id !== previousEvent.id) {
      return finishFull(ordered, started, measure, "id-sequence-change");
    }
    if (
      nextEvent === previousEvent ||
      eventsEqualForProjection(previousEvent, nextEvent)
    ) {
      continue;
    }
    if (dirtyIndex >= 0) {
      return finishFull(ordered, started, measure, "multiple-dirty");
    }
    dirtyIndex = index;
  }

  if (dirtyIndex < 0) {
    return finishMeasured(
      {
        items: previous.items,
        cache: previous,
        mode: "incremental",
        dirtyStart: -1,
        dirtyEnd: -1,
        stableRowReuse: previous.items.length,
        stableRowChurn: 0,
        eventOrder: ordered.source,
      },
      sortedEvents.length,
      started,
      measure,
    );
  }

  const previousEvent = previous.sortedEvents[dirtyIndex];
  const nextEvent = sortedEvents[dirtyIndex];
  const proof = proveBoundedStreamingMutation(previousEvent, nextEvent);
  if (proof) {
    return finishFull(ordered, started, measure, proof);
  }

  const itemIndex = previous.itemIndexById.get(nextEvent.id);
  if (itemIndex == null) {
    return finishFull(ordered, started, measure, "item-missing");
  }
  const previousItem = previous.items[itemIndex];
  if (previousItem.id !== nextEvent.id) {
    return finishFull(ordered, started, measure, "ambiguous");
  }
  if (
    previousItem.type !== "message" &&
    previousItem.type !== "activity"
  ) {
    return finishFull(ordered, started, measure, "ambiguous");
  }

  const nextProjected = buildTimelineFromSortedEvents([nextEvent]);
  if (nextProjected.length !== 1) {
    return finishFull(ordered, started, measure, "presence-change");
  }
  const nextItem = nextProjected[0];
  if (
    nextItem.id !== nextEvent.id ||
    nextItem.type !== previousItem.type
  ) {
    return finishFull(ordered, started, measure, "ambiguous");
  }

  const items = previous.items.slice();
  items[itemIndex] = nextItem;
  // Proved path replaces exactly one same-position item — no O(n) identity scan.
  const stableRowReuse = items.length - 1;
  const stableRowChurn = 1;

  return finishMeasured(
    {
      items,
      cache: {
        sortedEvents,
        items,
        // Same-id incremental keeps uniqueness eligibility from the full owner.
        incrementalSafe: previous.incrementalSafe,
        itemIndexById: previous.itemIndexById,
      },
      mode: "incremental",
      dirtyStart: dirtyIndex,
      dirtyEnd: dirtyIndex,
      stableRowReuse,
      stableRowChurn,
      eventOrder: ordered.source,
    },
    sortedEvents.length,
    started,
    measure,
  );
}

/**
 * Proof-gated historical prepend. Existing event/item references survive when
 * the incoming prefix cannot merge an exploration group across the boundary
 * or mutate the first retained command through a wait-session projection.
 */
function tryProvenEventPrepend(
  sortedEvents: CodexConversationEvent[],
  previous: TimelineProjectionCache,
  started: number,
  measure: boolean,
  eventOrder: TimelineEventOrderSource,
): TimelineProjectionResult | null {
  const addedCount = sortedEvents.length - previous.sortedEvents.length;
  if (
    addedCount <= 0 ||
    !previous.incrementalSafe ||
    !previous.itemIndexById
  ) {
    return null;
  }
  for (let index = 0; index < previous.sortedEvents.length; index += 1) {
    const nextEvent = sortedEvents[addedCount + index];
    const previousEvent = previous.sortedEvents[index];
    if (
      nextEvent.id !== previousEvent.id ||
      (nextEvent !== previousEvent &&
        !eventsEqualForProjection(previousEvent, nextEvent))
    ) {
      return null;
    }
  }
  const prefixEvents = sortedEvents.slice(0, addedCount);
  if (prefixEvents.some((event) => event.source === "work_result")) {
    return null;
  }
  const prefixTail = prefixEvents[prefixEvents.length - 1];
  const retainedHead = previous.sortedEvents[0];
  if (
    prefixTail?.kind === "command" ||
    retainedHead?.kind === "command" ||
    (retainedHead?.kind === "tool" &&
      isWaitSessionPoll(
        retainedHead.tool_name || retainedHead.title || "",
        retainedHead.input || "",
      ))
  ) {
    return null;
  }
  const prefixItems = buildTimelineFromSortedEvents(prefixEvents);
  const itemIndexById = new Map<string, number>();
  for (let index = 0; index < prefixItems.length; index += 1) {
    const item = prefixItems[index];
    if (
      itemIndexById.has(item.id) ||
      previous.itemIndexById.has(item.id)
    ) {
      return null;
    }
    itemIndexById.set(item.id, index);
  }
  for (const [id, index] of previous.itemIndexById) {
    itemIndexById.set(id, prefixItems.length + index);
  }
  const items = prefixItems.concat(previous.items);
  return finishMeasured(
    {
      items,
      cache: {
        sortedEvents,
        items,
        incrementalSafe: true,
        itemIndexById,
      },
      mode: "incremental",
      dirtyStart: 0,
      dirtyEnd: addedCount - 1,
      stableRowReuse: previous.items.length,
      stableRowChurn: prefixItems.length,
      eventOrder,
    },
    sortedEvents.length,
    started,
    measure,
  );
}

/**
 * Proof-gated event order for projection.
 * Prefer the reconciliation contract when raw timestamp + seq + id match the
 * prior sorted cache at each index (exact string/number equality — no
 * Date.parse on the hot path). Changed timestamps fall through to
 * already-sorted verification or a single sort before any full fallback.
 */
export function resolveProjectionEventOrder(
  events: CodexConversationEvent[],
  previous: TimelineProjectionCache | null | undefined,
): {
  sortedEvents: CodexConversationEvent[];
  source: TimelineEventOrderSource;
} {
  if (
    previous &&
    events.length === previous.sortedEvents.length &&
    eventsHaveSameCachedOrderKeys(events, previous.sortedEvents)
  ) {
    // Streaming upserts keep order keys stable while body/partial mutate.
    return { sortedEvents: events.slice(), source: "cached-ids" };
  }
  if (eventsAreSorted(events)) {
    return { sortedEvents: events.slice(), source: "already-sorted" };
  }
  return {
    sortedEvents: events.slice().sort(compareConversationEvents),
    source: "sorted",
  };
}

function finishFull(
  ordered: { sortedEvents: CodexConversationEvent[]; source: TimelineEventOrderSource },
  started: number,
  measure: boolean,
  fallbackReason: TimelineProjectionFallbackReason,
): TimelineProjectionResult {
  const sortedEvents = ordered.sortedEvents;
  const eventOrder = ordered.source;
  // Sorted core — never sort again here.
  const items = buildTimelineFromSortedEvents(sortedEvents);
  const safety = computeIncrementalSafety(sortedEvents, items);
  return finishMeasured(
    {
      items,
      cache: {
        sortedEvents,
        items,
        incrementalSafe: safety.incrementalSafe,
        itemIndexById: safety.itemIndexById,
      },
      mode: "full",
      fallbackReason,
      stableRowReuse: 0,
      stableRowChurn: items.length,
      eventOrder,
    },
    sortedEvents.length,
    started,
    measure,
  );
}

function finishMeasured(
  result: TimelineProjectionResult,
  eventCount: number,
  started: number,
  measure: boolean,
): TimelineProjectionResult {
  if (measure) {
    recordTimelineProjectionSample({
      mode: result.mode,
      durationMs: nowMs() - started,
      eventCount,
      itemCount: result.items.length,
      dirtyStart: result.dirtyStart,
      dirtyEnd: result.dirtyEnd,
      fallbackReason: result.fallbackReason,
      stableRowReuse: result.stableRowReuse,
      stableRowChurn: result.stableRowChurn,
    });
  }
  return result;
}

/** One Set scan on canonical full projection only. */
function computeIncrementalSafety(
  sortedEvents: CodexConversationEvent[],
  items: TimelineItem[],
): {
  incrementalSafe: boolean;
  itemIndexById: Map<string, number> | null;
} {
  const seenEventIds = new Set<string>();
  for (const event of sortedEvents) {
    if (seenEventIds.has(event.id)) {
      return { incrementalSafe: false, itemIndexById: null };
    }
    seenEventIds.add(event.id);
  }
  const itemIndexById = new Map<string, number>();
  for (let index = 0; index < items.length; index += 1) {
    const id = items[index].id;
    if (itemIndexById.has(id)) {
      return { incrementalSafe: false, itemIndexById: null };
    }
    itemIndexById.set(id, index);
  }
  return { incrementalSafe: true, itemIndexById };
}

/**
 * Proof-gated single-event append. Reuses every prior timeline item reference
 * when the newest event cannot merge into exploration grouping or mutate a
 * prior command via wait-status attachment.
 */
function tryProvenSingleEventAppend(
  sortedEvents: CodexConversationEvent[],
  previous: TimelineProjectionCache,
  started: number,
  measure: boolean,
  eventOrder: TimelineEventOrderSource,
): TimelineProjectionResult | null {
  if (
    !previous.incrementalSafe ||
    !previous.itemIndexById ||
    sortedEvents.length !== previous.sortedEvents.length + 1
  ) {
    return null;
  }
  for (let index = 0; index < previous.sortedEvents.length; index += 1) {
    const nextEvent = sortedEvents[index];
    const previousEvent = previous.sortedEvents[index];
    if (nextEvent.id !== previousEvent.id) {
      return null;
    }
    if (
      nextEvent !== previousEvent &&
      !eventsEqualForProjection(previousEvent, nextEvent)
    ) {
      return null;
    }
  }
  const newEvent = sortedEvents[sortedEvents.length - 1];
  if (!newEvent || previous.itemIndexById.has(newEvent.id)) {
    return null;
  }
  if (newEvent.source === "work_result") {
    return null;
  }
  // Exploration commands contiguous with an open explore:* row merge into that
  // row; single-event projection would incorrectly fork a second card.
  if (
    newEvent.kind === "command" &&
    previous.items[previous.items.length - 1]?.type === "activity" &&
    previous.items[previous.items.length - 1]?.id.startsWith("explore:")
  ) {
    return null;
  }
  const projected = buildTimelineFromSortedEvents([newEvent]);
  if (projected.length !== 1) {
    // Empty (wait-status mutation) or multi-row presence is not a pure append.
    return null;
  }
  const newItem = projected[0];
  if (previous.itemIndexById.has(newItem.id)) {
    return null;
  }
  const items = previous.items.concat(newItem);
  const itemIndexById = new Map(previous.itemIndexById);
  itemIndexById.set(newItem.id, items.length - 1);
  return finishMeasured(
    {
      items,
      cache: {
        sortedEvents,
        items,
        incrementalSafe: true,
        itemIndexById,
      },
      mode: "incremental",
      dirtyStart: sortedEvents.length - 1,
      dirtyEnd: sortedEvents.length - 1,
      stableRowReuse: previous.items.length,
      stableRowChurn: 1,
      eventOrder,
    },
    sortedEvents.length,
    started,
    measure,
  );
}

function proveBoundedStreamingMutation(
  previous: CodexConversationEvent,
  next: CodexConversationEvent,
): TimelineProjectionFallbackReason | null {
  if (previous.kind !== next.kind) {
    return "kind-change";
  }
  if (!isIncrementallyProjectableKind(previous.kind)) {
    return "non-message";
  }
  if (previous.timestamp !== next.timestamp) {
    return "timestamp-change";
  }
  if (previous.seq !== next.seq) {
    return "seq-change";
  }
  if (!isBoundedStreamingFieldDelta(previous, next)) {
    return "unbounded-field-delta";
  }
  return null;
}

function isIncrementallyProjectableKind(
  kind: CodexConversationEvent["kind"],
): boolean {
  return (
    kind === "user_message" ||
    kind === "assistant_message" ||
    kind === "tool" ||
    kind === "patch"
  );
}

/**
 * Structural fields must stay fixed. Streaming-mutable fields:
 * - messages: body, partial, status
 * - tools/patches: body, output, partial, status
 */
function isBoundedStreamingFieldDelta(
  previous: CodexConversationEvent,
  next: CodexConversationEvent,
) {
  const toolLike = next.kind === "tool" || next.kind === "patch";
  return (
    previous.id === next.id &&
    previous.kind === next.kind &&
    previous.seq === next.seq &&
    previous.timestamp === next.timestamp &&
    previous.role === next.role &&
    previous.title === next.title &&
    previous.command === next.command &&
    previous.tool_name === next.tool_name &&
    previous.input === next.input &&
    (toolLike || previous.output === next.output) &&
    previous.call_id === next.call_id &&
    previous.exit_code === next.exit_code &&
    previous.transient === next.transient &&
    previous.source === next.source &&
    previous.origin === next.origin &&
    previous.work_id === next.work_id &&
    previous.work_session_id === next.work_session_id &&
    previous.session_name === next.session_name &&
    previous.unread === next.unread &&
    previous.work_review_state === next.work_review_state &&
    previous.work_session_state === next.work_session_state &&
    previous.work_result_current === next.work_result_current &&
    previous.work_phase === next.work_phase &&
    previous.work_attention === next.work_attention &&
    previous.work_event_kind === next.work_event_kind &&
    previous.work_details_json === next.work_details_json &&
    sameResultActions(previous.work_actions, next.work_actions) &&
    previous.plugin_account_id === next.plugin_account_id &&
    previous.grant_permission === next.grant_permission &&
    previous.comic_json === next.comic_json &&
    previous.reply_to?.message_id === next.reply_to?.message_id &&
    previous.reply_to?.words === next.reply_to?.words &&
    previous.reply_to?.ask_id === next.reply_to?.ask_id &&
    previous.reply_to?.title === next.reply_to?.title &&
    sameReactions(previous.reactions, next.reactions) &&
    JSON.stringify(previous.answered) === JSON.stringify(next.answered) &&
    previous.work_wait_for === next.work_wait_for &&
    previous.explanation === next.explanation &&
    sameStringArray(previous.files, next.files) &&
    sameFileChanges(previous.file_changes, next.file_changes) &&
    samePlan(previous.plan, next.plan) &&
    conversationChoicesEqual(previous.choice, next.choice) &&
    conversationSubagentsEqual(previous.subagent, next.subagent) &&
    conversationToolsEqual(previous.tool, next.tool)
  );
}

function eventsEqualForProjection(
  left: CodexConversationEvent,
  right: CodexConversationEvent,
) {
  return (
    isBoundedStreamingFieldDelta(left, right) &&
    left.body === right.body &&
    left.partial === right.partial &&
    left.status === right.status
  );
}

function sameStringArray(left?: string[], right?: string[]) {
  if (left === right) {
    return true;
  }
  if (!left || !right || left.length !== right.length) {
    return false;
  }
  for (let index = 0; index < left.length; index += 1) {
    if (left[index] !== right[index]) {
      return false;
    }
  }
  return true;
}

function sameFileChanges(
  left: CodexConversationEvent["file_changes"],
  right: CodexConversationEvent["file_changes"],
) {
  if (left === right) {
    return true;
  }
  if (!left || !right || left.length !== right.length) {
    return false;
  }
  for (let index = 0; index < left.length; index += 1) {
    const a = left[index];
    const b = right[index];
    if (
      a.path !== b.path ||
      a.move_path !== b.move_path ||
      a.operation !== b.operation ||
      a.additions !== b.additions ||
      a.deletions !== b.deletions
    ) {
      return false;
    }
  }
  return true;
}

function samePlan(
  left: CodexConversationEvent["plan"],
  right: CodexConversationEvent["plan"],
) {
  if (left === right) {
    return true;
  }
  if (!left || !right || left.length !== right.length) {
    return false;
  }
  for (let index = 0; index < left.length; index += 1) {
    if (
      left[index]?.step !== right[index]?.step ||
      left[index]?.status !== right[index]?.status
    ) {
      return false;
    }
  }
  return true;
}

function eventsHaveSameCachedOrderKeys(
  left: CodexConversationEvent[],
  right: CodexConversationEvent[],
) {
  for (let index = 0; index < left.length; index += 1) {
    if (!conversationEventCachedOrderKeysEqual(left[index], right[index])) {
      return false;
    }
  }
  return true;
}

/**
 * Sufficient cached-order proof: exact raw timestamp + seq + id.
 * Avoids parsing timestamps on every streaming token.
 */
function conversationEventCachedOrderKeysEqual(
  left: CodexConversationEvent,
  right: CodexConversationEvent,
) {
  return (
    left.id === right.id &&
    left.seq === right.seq &&
    left.timestamp === right.timestamp
  );
}

function eventsAreSorted(events: CodexConversationEvent[]) {
  for (let index = 1; index < events.length; index += 1) {
    if (compareConversationEvents(events[index - 1], events[index]) > 0) {
      return false;
    }
  }
  return true;
}

function nowMs() {
  const perf = (
    globalThis as { performance?: { now(): number } }
  ).performance;
  return perf?.now?.() ?? Date.now();
}
