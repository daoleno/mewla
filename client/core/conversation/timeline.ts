import { awaitingChoiceAnswer } from "../timeline/claudeChoiceModel";
import { createToolRunFolder, gatherTurnTools } from "../timeline/foldToolRuns";
import { withoutClosingLines } from "../timeline/quietTurns";
import type { BrainWorkResultEvent } from "../timeline/brainWorkEvent";
import {
  attachBrainWorkEventActions,
  mergePendingUserMessagesIntoTimeline,
  mergeRunningActivityIntoTimeline,
  PROVIDER_ACTIVITY_ITEM_PREFIX,
} from "../timeline/model";
import { projectTimeline, type TimelineProjectionCache } from "../timeline/projectTimeline";
import { withScreenRows } from "../timeline/screenRows";
import { timelineItemsSemanticEqual } from "../timeline/timelineItemsSemanticEqual";
import type { BrainCurrentWork, TimelineItem } from "../timeline/types";
import type { CodexConversationEvent } from "./conversation";
import type { PendingUserMessageAction } from "./pendingUserMessages";
import type { InterfaceChatThreadState } from "./thread";

export type ChatTimelineOptions = {
  /** A turn's finished tool rows as one row at its end (Mewla for Mac's Brain; `gatherTurnTools`). */
  turnEnd?: boolean;
  onPendingAction?: (id: string, action: PendingUserMessageAction) => void;
  onWorkEvent?: (event: BrainWorkResultEvent, canOpenSession: boolean) => void;
  openSessionIds?: ReadonlySet<string>;
  currentWork?: readonly BrainCurrentWork[];
  /** A Session's: a turn that used the agent's screen shows it (screenRows.ts). */
  screens?: boolean;
};

const NO_EVENTS: CodexConversationEvent[] = [];

/** The rows the chat shows: where a Worker stands is not among them (`aside`). */
function shownEvents(events: CodexConversationEvent[]): CodexConversationEvent[] {
  return events.some((event) => event.aside) ? events.filter((event) => !event.aside) : events;
}

/**
 * A chat's rows, from its thread state: the projected events (messages, tools,
 * plans, task and Work cards, without the ones that only say where a Worker stands), finished tool runs folded into one summary row
 * ("Ran 1 command, edited 1 file", Brain and a Session alike; turns without words share one), "Working" while a
 * reply runs (not while a question waits: its card says what is needed), and
 * what the person sent that the computer has not shown yet.
 *
 * One per chat: it keeps the projection cache, so a streamed reply re-projects
 * only its own message, and returns the previous item object for every row
 * that did not change, so a list redraws only the rows that did. Which chat it
 * is does not change the rows (soft-final SPEC §11 Tool row).
 */
export function createChatTimeline(_kind: "brain" | "session") {
  let projected: { events: CodexConversationEvent[]; items: TimelineItem[]; cache: TimelineProjectionCache | null } = {
    events: NO_EVENTS,
    items: [],
    cache: null,
  };
  const fold = createToolRunFolder();
  let previous: { items: TimelineItem[]; byId: Map<string, TimelineItem> } = { items: [], byId: new Map() };

  return (state: InterfaceChatThreadState, options: ChatTimelineOptions = {}): TimelineItem[] => {
    const events = state.conversation?.events ?? NO_EVENTS;
    if (events !== projected.events) {
      const result = projectTimeline(shownEvents(events), projected.cache);
      projected = { events, items: result.items, cache: result.cache };
    }
    let items = attachBrainWorkEventActions(projected.items, options.onWorkEvent, options.openSessionIds, options.currentWork);
    items = withoutClosingLines(items);
    if (options.turnEnd) items = gatherTurnTools(items);
    // Brain on a Work's event: the header's state control says so, not the chat.
    const activity = state.conversation?.activity?.aside && !state.pendingUserMessages.length ? undefined : state.conversation?.activity;
    items = fold(items, { running: activity?.status === "running" });
    if (options.screens) items = withScreenRows(items);
    if (!awaitingChoiceAnswer(events)) items = mergeRunningActivityIntoTimeline(items, activity);
    items = mergePendingUserMessagesIntoTimeline(items, state.pendingUserMessages, options.onPendingAction);

    const byId = new Map<string, TimelineItem>();
    let changed = items.length !== previous.items.length;
    const stable = items.map((item, index) => {
      const before = previous.byId.get(item.id);
      const kept = before && timelineItemsSemanticEqual(before, item) ? before : item;
      if (previous.items[index] !== kept) changed = true;
      byId.set(item.id, kept);
      return kept;
    });
    if (!changed) return previous.items;
    previous = { items: stable, byId };
    return stable;
  };
}

/** The "Working" row the timeline adds while a reply runs. */
export function isWorkingRow(item: TimelineItem): boolean {
  return item.id.startsWith(PROVIDER_ACTIVITY_ITEM_PREFIX);
}
