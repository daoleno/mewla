/**
 * Pure render-semantic equality for timeline row stabilization.
 * Allocation-free: no serialize, hash, clone, normalize, mutate, or retain.
 * No React runtime dependency — safe for Bun tests and microbenchmarks.
 * From the Expo app's components/terminal/timelineItemsSemanticEqual.ts.
 */

import { sameProgress } from "../work/judgedProgress";
import { sameResultActions } from "../work/resultActions";
import type { BrainWorkResultEvent } from "./brainWorkEvent";
import type { ToolDeveloperDetails } from "./toolCallDetails";
import type {
  BrainCurrentWork,
  DisplayAttachment,
  PlanTimelineItem,
  TimelineItem,
} from "./types";
import type {
  PatchFileSummary,
  ActivityChild,
  ActivityTimelineItem,
} from "./activityTypes";
import type { TaskNotificationTimelineItem } from "./taskNotificationCardModel";

/**
 * Returns true only when every field that can affect the rendered row,
 * accessibility, expansion details, action, or lifecycle is semantically equal.
 * Identity fast path is checked first.
 */
export function timelineItemsSemanticEqual(
  left: TimelineItem,
  right: TimelineItem,
): boolean {
  if (left === right) {
    return true;
  }
  if (
    left.type !== right.type ||
    left.id !== right.id ||
    left.timestamp !== right.timestamp
  ) {
    return false;
  }
  if (left.type === "message" && right.type === "message") {
    return (
      left.role === right.role &&
      left.body === right.body &&
      left.pending === right.pending &&
      left.pendingLifecycle === right.pendingLifecycle &&
      // An action is made anew on every projection (a closure over the same message): the row is the
      // same while it has the same actions. Compared by identity, every pending row was new each time.
      Boolean(left.onRetryPending) === Boolean(right.onRetryPending) &&
      Boolean(left.onDiscardPending) === Boolean(right.onDiscardPending) &&
      left.streaming === right.streaming &&
      left.turnFocusAnchorId === right.turnFocusAnchorId &&
      left.delegatedTask === right.delegatedTask &&
      left.work?.id === right.work?.id &&
      left.work?.title === right.work?.title &&
      attachmentsEqual(left.attachments, right.attachments)
    );
  }
  if (left.type === "plan" && right.type === "plan") {
    return planItemsEqual(left, right);
  }
  if (left.type === "activity" && right.type === "activity") {
    return activityItemsEqual(left, right);
  }
  if (
    left.type === "brain-work-event" &&
    right.type === "brain-work-event"
  ) {
    return (
      brainWorkResultEventsEqual(left.event, right.event) &&
      brainCurrentWorkEqual(left.currentWork, right.currentWork) &&
      left.sourceCount === right.sourceCount &&
      left.catPerched === right.catPerched &&
      brainWorkResultEventArraysEqual(left.events, right.events) &&
      // `onPress` is a new closure on every projection: what it does is its event (above) and where it leads.
      // Compared by identity, every Work card of Brain's thread was drawn anew on each Brain snapshot (owner 11-13).
      Boolean(left.onPress) === Boolean(right.onPress) &&
      left.canOpenSession === right.canOpenSession
    );
  }
  if (
    left.type === "task-notification" &&
    right.type === "task-notification"
  ) {
    return taskNotificationItemsEqual(left, right);
  }
  if (left.type === "plugin-notice" && right.type === "plugin-notice") {
    return left.title === right.title && left.body === right.body && left.accountId === right.accountId;
  }
  if (left.type === "grant-request" && right.type === "grant-request") {
    return left.permission === right.permission && left.state === right.state && left.reason === right.reason;
  }
  if (left.type === "comic" && right.type === "comic") {
    // Small, and any of it shows.
    return JSON.stringify(left.comic) === JSON.stringify(right.comic);
  }
  if (left.type === "answered" && right.type === "answered") {
    // A stronger answer (who, not "in the terminal") replaces the record under the same id.
    return JSON.stringify(left.record) === JSON.stringify(right.record);
  }
  return false;
}

function taskNotificationItemsEqual(
  left: TaskNotificationTimelineItem,
  right: TaskNotificationTimelineItem,
): boolean {
  return (
    left.kindLabel === right.kindLabel &&
    left.title === right.title &&
    left.detail === right.detail &&
    left.status === right.status &&
    left.body === right.body &&
    stringArraysEqual(left.facts, right.facts) &&
    taskNotificationDetailsEqual(left.details, right.details)
  );
}

function taskNotificationDetailsEqual(
  left: TaskNotificationTimelineItem["details"],
  right: TaskNotificationTimelineItem["details"],
): boolean {
  if (left.length !== right.length) {
    return false;
  }
  for (let index = 0; index < left.length; index += 1) {
    if (
      left[index]?.label !== right[index]?.label ||
      left[index]?.value !== right[index]?.value
    ) {
      return false;
    }
  }
  return true;
}

function brainCurrentWorkEqual(
  left: BrainCurrentWork | undefined,
  right: BrainCurrentWork | undefined,
): boolean {
  if (left === right) return true;
  if (!left || !right) return false;
  return (
    left.work_id === right.work_id &&
    left.revision === right.revision &&
    left.title === right.title &&
    left.status === right.status &&
    left.progress_mode === right.progress_mode &&
    left.attempt_session_id === right.attempt_session_id &&
    left.attempt_delegated === right.attempt_delegated &&
    left.wait_for === right.wait_for &&
    left.wake?.kind === right.wake?.kind &&
    left.wake?.ref === right.wake?.ref &&
    left.attention_state === right.attention_state &&
    left.unread_result === right.unread_result &&
    sameProgress(left.progress, right.progress) &&
    brainSessionFinalizationsEqual(
      left.session_finalizations,
      right.session_finalizations,
    )
  );
}

function brainSessionFinalizationsEqual(
  left: BrainCurrentWork["session_finalizations"],
  right: BrainCurrentWork["session_finalizations"],
): boolean {
  if (left === right) return true;
  if (!left || !right || left.length !== right.length) return false;
  for (let index = 0; index < left.length; index += 1) {
    const leftItem = left[index];
    const rightItem = right[index];
    if (
      !leftItem ||
      !rightItem ||
      leftItem.session_id !== rightItem.session_id ||
      leftItem.delegated !== rightItem.delegated ||
      leftItem.state !== rightItem.state ||
      leftItem.attempts !== rightItem.attempts ||
      leftItem.last_error !== rightItem.last_error ||
      leftItem.updated_at !== rightItem.updated_at
    ) {
      return false;
    }
  }
  return true;
}

function brainWorkResultEventArraysEqual(
  left: BrainWorkResultEvent[],
  right: BrainWorkResultEvent[],
) {
  if (left === right) {
    return true;
  }
  if (left.length !== right.length) {
    return false;
  }
  for (let index = 0; index < left.length; index += 1) {
    if (!brainWorkResultEventsEqual(left[index], right[index])) {
      return false;
    }
  }
  return true;
}

function planItemsEqual(
  left: PlanTimelineItem,
  right: PlanTimelineItem,
): boolean {
  if (left.explanation !== right.explanation) {
    return false;
  }
  if (left.steps.length !== right.steps.length) {
    return false;
  }
  for (let index = 0; index < left.steps.length; index += 1) {
    const leftStep = left.steps[index];
    const rightStep = right.steps[index];
    if (
      leftStep?.step !== rightStep?.step ||
      leftStep?.status !== rightStep?.status
    ) {
      return false;
    }
  }
  return true;
}

function activityItemsEqual(
  left: ActivityTimelineItem,
  right: ActivityTimelineItem,
): boolean {
  return (
    left.statusKey === right.statusKey &&
    left.title === right.title &&
    left.tone === right.tone &&
    left.icon === right.icon &&
    left.activityKind === right.activityKind &&
    left.streaming === right.streaming &&
    left.detail === right.detail &&
    left.body === right.body &&
    left.bodyKind === right.bodyKind &&
    left.commandText === right.commandText &&
    left.queryText === right.queryText &&
    left.statusLine === right.statusLine &&
    left.previewPath === right.previewPath &&
    left.defaultExpanded === right.defaultExpanded &&
    left.accessibilityLabel === right.accessibilityLabel &&
    left.providerToolId === right.providerToolId &&
    stringArraysEqual(left.files, right.files) &&
    patchSummariesEqual(left.fileSummaries, right.fileSummaries) &&
    toolDeveloperDetailsEqual(left.developerDetails, right.developerDetails) &&
    activityChildrenEqual(left.children, right.children) &&
    left.semanticKind === right.semanticKind &&
    ledgerFactsEqual(left.ledger, right.ledger) &&
    activityStepsEqual(left.steps, right.steps) &&
    activityStepsEqual(left.repeats, right.repeats)
  );
}

function ledgerFactsEqual(left?: ActivityTimelineItem["ledger"], right?: ActivityTimelineItem["ledger"]): boolean {
  if (left === right) return true;
  if (!left || !right) return false;
  return left.target === right.target && left.result === right.result && left.added === right.added &&
    left.removed === right.removed && left.durationMs === right.durationMs && left.more === right.more && left.failed === right.failed;
}

function activityStepsEqual(
  left?: ActivityTimelineItem[],
  right?: ActivityTimelineItem[],
): boolean {
  if (left === right) {
    return true;
  }
  if (!left || !right || left.length !== right.length) {
    return false;
  }
  for (let index = 0; index < left.length; index += 1) {
    if (left[index] !== right[index] && !activityItemsEqual(left[index], right[index])) {
      return false;
    }
  }
  return true;
}

/** Owns providerToolId, rawInput, and string-valued transport (no key order). */
export function toolDeveloperDetailsEqual(
  left?: ToolDeveloperDetails,
  right?: ToolDeveloperDetails,
): boolean {
  if (left === right) {
    return true;
  }
  if (!left || !right) {
    return false;
  }
  return (
    left.providerToolId === right.providerToolId &&
    left.rawInput === right.rawInput &&
    stringRecordsEqual(left.transport, right.transport)
  );
}

/**
 * String-valued transport record equality.
 * Key insertion order is not semantic.
 */
export function stringRecordsEqual(
  left?: Record<string, string>,
  right?: Record<string, string>,
): boolean {
  if (left === right) {
    return true;
  }
  if (!left || !right) {
    return false;
  }
  let leftCount = 0;
  for (const key in left) {
    if (!Object.prototype.hasOwnProperty.call(left, key)) {
      continue;
    }
    leftCount += 1;
    if (
      !Object.prototype.hasOwnProperty.call(right, key) ||
      left[key] !== right[key]
    ) {
      return false;
    }
  }
  let rightCount = 0;
  for (const key in right) {
    if (!Object.prototype.hasOwnProperty.call(right, key)) {
      continue;
    }
    rightCount += 1;
  }
  return leftCount === rightCount;
}

/** Owns id, title, tone, providerToolId in array order. */
export function activityChildrenEqual(
  left?: ActivityChild[],
  right?: ActivityChild[],
): boolean {
  if (left === right) {
    return true;
  }
  if (!left || !right || left.length !== right.length) {
    return false;
  }
  for (let index = 0; index < left.length; index += 1) {
    const leftChild = left[index];
    const rightChild = right[index];
    if (
      leftChild?.id !== rightChild?.id ||
      leftChild?.title !== rightChild?.title ||
      leftChild?.tone !== rightChild?.tone ||
      leftChild?.providerToolId !== rightChild?.providerToolId
    ) {
      return false;
    }
  }
  return true;
}

/** Owns every canonical Brain Work event field explicitly. */
export function brainWorkResultEventsEqual(
  left: BrainWorkResultEvent,
  right: BrainWorkResultEvent,
): boolean {
  if (left === right) {
    return true;
  }
  return (
    left.event_id === right.event_id &&
    left.kind === right.kind &&
    left.work_id === right.work_id &&
    left.work_title === right.work_title &&
    left.summary === right.summary &&
    left.session_id === right.session_id &&
    left.session_name === right.session_name &&
    left.occurred_at === right.occurred_at &&
    left.unread === right.unread &&
    left.review_state === right.review_state &&
    left.session_state === right.session_state &&
    left.current_result === right.current_result &&
    left.phase === right.phase &&
    left.attention === right.attention &&
    left.event_kind === right.event_kind &&
    left.details_json === right.details_json &&
    sameResultActions(left.actions, right.actions) &&
    left.wait_for === right.wait_for
  );
}

/**
 * Owns every DisplayAttachment field the preview renderer consumes:
 * name, path, localUri, mimeType — in array order.
 */
export function attachmentsEqual(
  left: DisplayAttachment[],
  right: DisplayAttachment[],
): boolean {
  if (left === right) {
    return true;
  }
  if (left.length !== right.length) {
    return false;
  }
  for (let index = 0; index < left.length; index += 1) {
    const leftAttachment = left[index];
    const rightAttachment = right[index];
    if (
      leftAttachment?.name !== rightAttachment?.name ||
      leftAttachment?.path !== rightAttachment?.path ||
      leftAttachment?.localUri !== rightAttachment?.localUri ||
      leftAttachment?.mimeType !== rightAttachment?.mimeType
    ) {
      return false;
    }
  }
  return true;
}

function stringArraysEqual(left?: readonly string[], right?: readonly string[]) {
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

function patchSummariesEqual(
  left?: PatchFileSummary[],
  right?: PatchFileSummary[],
) {
  if (left === right) {
    return true;
  }
  if (!left || !right || left.length !== right.length) {
    return false;
  }
  for (let index = 0; index < left.length; index += 1) {
    const leftFile = left[index];
    const rightFile = right[index];
    if (
      leftFile?.path !== rightFile?.path ||
      leftFile?.movePath !== rightFile?.movePath ||
      leftFile?.operation !== rightFile?.operation ||
      leftFile?.added !== rightFile?.added ||
      leftFile?.removed !== rightFile?.removed
    ) {
      return false;
    }
  }
  return true;
}
