import { normalizeReactions } from "../timeline/reactions";
import type { PieceReaction } from "../timeline/types";
import { parseAnsweredRequest, type AnsweredRequest } from "../timeline/answered";
import { parseResultActions } from "../work/resultActions";
import type { ResultAction } from "../work/types";
export type CodexConversationEventKind =
  | "user_message"
  | "assistant_message"
  | "commentary"
  | "update"
  | "command"
  | "tool"
  | "web_search"
  | "patch"
  | "plan"
  | "status";

export type CodexConversationRole = "user" | "assistant";
export type CodexPlanStepStatus = "pending" | "in_progress" | "completed";

export type ProviderActivityStatus =
  "running" | "completed" | "failed" | "interrupted" | "cancelled";
export type WorkReviewState =
  | "queued"
  | "reserved"
  | "reviewing"
  | "resolved";
export type WorkSessionState =
  | "open"
  | "closing"
  | "finalized"
  | "close_failed"
  | "not_required";

/**
 * Provider-neutral executor lifecycle. Transcript events are deliberately not
 * part of this record: partial text and tool rendering cannot open or settle
 * Activity.
 */
export interface ProviderActivity {
  id: string;
  status: ProviderActivityStatus;
  started_at: string;
  settled_at?: string;
  /** Brain is on a Work's event, not on what the person wrote: its chat does not say Working for it. */
  aside?: boolean;
}

export interface CodexPlanStep {
  step: string;
  status: CodexPlanStepStatus;
}

export type CodexConversationFileOperation = "add" | "delete" | "update";

export interface CodexConversationFileChange {
  path: string;
  move_path?: string;
  operation: CodexConversationFileOperation;
  additions?: number;
  deletions?: number;
}

/** "unanswered": the conversation moved on without a result (interrupt, restart). */
export type ConversationChoiceState = "pending" | "answered" | "declined" | "unanswered";

export interface ConversationChoiceOption {
  label: string;
  description?: string;
  preview?: string;
}

export interface ConversationChoiceQuestion {
  question: string;
  header?: string;
  multi_select?: boolean;
  /** Set when the daemon says the free-text Other row exists; absent in the transcript. */
  allows_other?: boolean;
  options: ConversationChoiceOption[];
}

/** A provider choice prompt (Claude AskUserQuestion) read from the transcript. */
export interface ConversationChoice {
  kind: string;
  state: ConversationChoiceState;
  questions: ConversationChoiceQuestion[];
  /** Recorded answers, aligned with questions, once answered. */
  answers?: string[];
}

/** A file a user message carried: typed by the daemon, never read out of text. */
export interface ConversationAttachment {
  name: string;
  path: string;
  content_type?: string;
}

export interface CodexConversationEvent {
  id: string;
  seq: number;
  /** A `request_answered` row (WIRE §2): the record, sealed where the request was asked. */
  answered?: AnsweredRequest;
  timestamp?: string;
  kind: CodexConversationEventKind;
  role?: CodexConversationRole;
  title?: string;
  body?: string;
  /**
   * Who wrote a user_message: none is the person, "provider" the provider itself (a compaction summary),
   * "delegated" the brief Mewla handed a delegated Worker (`core/timeline/delegatedBrief.ts`).
   */
  origin?: string;
  /** Files a user_message carried; `body` is then only what the person wrote. */
  attachments?: ConversationAttachment[];
  command?: string;
  tool_name?: string;
  input?: string;
  output?: string;
  call_id?: string;
  exit_code?: number;
  status?: string;
  partial?: boolean;
  transient?: boolean;
  /** Where a Worker stands (daemon/brain/aside.go): Brain's chat leaves the row out, the Work's page has it. */
  aside?: boolean;
  /**
   * The reply text block a message is, the same while it streams (a partial row) and once final: the row keeps one
   * identity across the swap (Brain Chat's live text).
   */
  stream_key?: string;
  /** A delta's short form of `body`: the body of the held event `body_from`, then `body_append` (`resolveShortBodies`). */
  body_from?: string;
  body_append?: string;
  files?: string[];
  file_changes?: CodexConversationFileChange[];
  explanation?: string;
  plan?: CodexPlanStep[];
  choice?: ConversationChoice;
  source?: string;
  work_id?: string;
  /** The feed card a user_message is about (core/feed); `title` is its headline. */
  feed_card_id?: string;
  work_session_id?: string;
  /**
   * The piece of the thread this message of the person answers (`send_input`'s `reply_to`), or the question it answers:
   * an ask's (`ask_id`, with the Work it belongs to) or a Work's own.
   */
  reply_to?: { message_id: string; from?: string; words?: string; ask_id?: string; work_id?: string; title?: string };
  /** The person's emoji on pieces of this row of Brain's chat. */
  reactions?: PieceReaction[];
  session_name?: string;
  unread?: boolean;
  work_review_state?: WorkReviewState;
  work_session_state?: WorkSessionState;
  work_result_current?: boolean;
  work_phase?: string;
  work_attention?: string;
  work_event_kind?: string;
  work_details_json?: string;
  /** A Work result's next steps (WIRE §4). */
  work_actions?: ResultAction[];
  /** A plugin notice (source plugin_notice): the Extensions account it is about, which its Sign in renews. */
  plugin_account_id?: string;
  /** A grant request (source grant_request): the macOS permission it asks for (screen_recording, accessibility, chrome); `status` is its state. */
  grant_permission?: string;
  /** A comic row (source `comic`): the comic as the app draws it, JSON (core/comics/comic.ts). */
  comic_json?: string;
  work_wait_for?: string;
  /** The work a delegating call's subagent did, set on the call that started it. */
  subagent?: ConversationSubagent;
  /** What a tool call did, in the same words for every agent (daemon/work/conversation_tool.go). Older daemons omit it. */
  tool?: ConversationTool;
}

/** The kinds of thing a tool call does, whichever agent made it. */
export type ConversationToolKind =
  | "command"
  | "read"
  | "list"
  | "search"
  | "edit"
  | "fetch"
  | "web_search"
  | "agent"
  | "wait"
  | "plan"
  | "image"
  | "browser"
  | "other";

/** One tool call as the daemon reads it: kind, what it worked on, how it ended, what came back, how long it took. */
export interface ConversationTool {
  kind: ConversationToolKind;
  /** The tool's own name, readable, for kinds the app cannot word alone (other, browser). */
  name?: string;
  server?: string;
  target?: string;
  /** Further calls the same call made in parallel. */
  more?: number;
  /** Where a search looked. */
  scope?: string;
  /** The agent's own words for the call (Claude's Bash description). */
  intent?: string;
  status: "running" | "done" | "failed" | "refused" | "interrupted";
  result?: string;
  added?: number;
  removed?: number;
  duration_ms?: number;
}

/** A subagent's own transcript: the calls it made, not its words. */
export interface ConversationSubagent {
  agent_id: string;
  type?: string;
  description?: string;
  /** False while it is still working. */
  finished: boolean;
  started_at?: string;
  ended_at?: string;
  steps: CodexConversationEvent[];
}

export interface CodexConversation {
  available: boolean;
  reason?: string;
  source?: string;
  path?: string;
  session_id?: string;
  cwd?: string;
  updated_at?: string;
  /** The provider's sole lifecycle fact for Working, timer, and Stop. */
  activity?: ProviderActivity;
  events: CodexConversationEvent[];
}

export function normalizeCodexConversation(value: any): CodexConversation {
  const conversation = value && typeof value === "object" ? value : {};
  return {
    available: Boolean(conversation.available),
    reason:
      typeof conversation.reason === "string" ? conversation.reason : undefined,
    source:
      typeof conversation.source === "string" ? conversation.source : undefined,
    path: typeof conversation.path === "string" ? conversation.path : undefined,
    session_id:
      typeof conversation.session_id === "string"
        ? conversation.session_id
        : undefined,
    cwd: typeof conversation.cwd === "string" ? conversation.cwd : undefined,
    updated_at:
      typeof conversation.updated_at === "string"
        ? conversation.updated_at
        : undefined,
    activity: normalizeProviderActivity(conversation.activity),
    events: Array.isArray(conversation.events)
      ? conversation.events.map(normalizeCodexConversationEvent).filter(Boolean)
      : [],
  };
}

export function normalizeProviderActivity(
  value: unknown,
): ProviderActivity | undefined {
  const activity =
    value && typeof value === "object"
      ? (value as Record<string, unknown>)
      : null;
  if (
    !activity ||
    typeof activity.id !== "string" ||
    !activity.id.trim() ||
    typeof activity.started_at !== "string" ||
    !activity.started_at ||
    !Number.isFinite(Date.parse(activity.started_at))
  ) {
    return undefined;
  }
  const status = normalizeProviderActivityStatus(activity.status);
  if (!status) {
    return undefined;
  }
  return {
    id: activity.id.trim(),
    status,
    started_at: activity.started_at,
    settled_at:
      typeof activity.settled_at === "string" &&
      activity.settled_at &&
      Number.isFinite(Date.parse(activity.settled_at))
        ? activity.settled_at
        : undefined,
    ...(activity.aside === true ? { aside: true } : {}),
  };
}

export function isProviderActivityRunning(
  activity?: ProviderActivity | null,
): activity is ProviderActivity & { status: "running" } {
  return activity?.status === "running";
}

function normalizeProviderActivityStatus(
  value: unknown,
): ProviderActivityStatus | undefined {
  switch (value) {
    case "running":
    case "completed":
    case "failed":
    case "interrupted":
    case "cancelled":
      return value;
    default:
      return undefined;
  }
}

function normalizeAttachments(value: unknown): ConversationAttachment[] | undefined {
  if (!Array.isArray(value)) {
    return undefined;
  }
  const attachments = value.flatMap((entry): ConversationAttachment[] => {
    const file = (entry ?? {}) as Record<string, unknown>;
    const path = typeof file.path === "string" ? file.path.trim() : "";
    if (!path) {
      return [];
    }
    return [
      {
        name: typeof file.name === "string" ? file.name.trim() : "",
        path,
        content_type:
          typeof file.content_type === "string" ? file.content_type : undefined,
      },
    ];
  });
  return attachments.length > 0 ? attachments : undefined;
}

function normalizeCodexConversationEvent(
  value: any,
): CodexConversationEvent | null {
  const event = value && typeof value === "object" ? value : {};
  if (isGoalInternalContextEvent(event)) {
    return null;
  }
  const kind = normalizeKind(event.kind);
  if (!kind) {
    return null;
  }
  const id =
    typeof event.id === "string" && event.id
      ? event.id
      : `${kind}:${event.seq ?? ""}`;
  const normalized: CodexConversationEvent = {
    id,
    seq:
      typeof event.seq === "number" && Number.isFinite(event.seq)
        ? event.seq
        : 0,
    timestamp:
      typeof event.timestamp === "string" ? event.timestamp : undefined,
    kind,
    role:
      event.role === "user" || event.role === "assistant"
        ? event.role
        : undefined,
    title: sanitizeGoalInternalContext(event.title),
    body: sanitizeGoalInternalContext(event.body),
    attachments: normalizeAttachments(event.attachments),
    command: sanitizeGoalInternalContext(event.command),
    tool_name:
      typeof event.tool_name === "string" ? event.tool_name : undefined,
    input: sanitizeGoalInternalContext(event.input),
    output: sanitizeGoalInternalContext(event.output),
    call_id: typeof event.call_id === "string" ? event.call_id : undefined,
    exit_code:
      typeof event.exit_code === "number" && Number.isFinite(event.exit_code)
        ? event.exit_code
        : undefined,
    status: typeof event.status === "string" ? event.status : undefined,
    partial: typeof event.partial === "boolean" ? event.partial : undefined,
    stream_key: typeof event.stream_key === "string" && event.stream_key ? event.stream_key : undefined,
    // Kept raw: it is the end of a body, and only the whole body is cleaned (resolveShortBodies).
    body_from: typeof event.body_from === "string" && event.body_from ? event.body_from : undefined,
    body_append: typeof event.body_append === "string" ? event.body_append : undefined,
    transient:
      typeof event.transient === "boolean" ? event.transient : undefined,
    files: Array.isArray(event.files)
      ? event.files.filter(
          (file: unknown): file is string => typeof file === "string",
        )
      : undefined,
    file_changes: Array.isArray(event.file_changes)
      ? event.file_changes
          .map(normalizeFileChange)
          .filter(
            (
              change: CodexConversationFileChange | null,
            ): change is CodexConversationFileChange => Boolean(change),
          )
      : undefined,
    explanation: sanitizeGoalInternalContext(event.explanation),
    plan: Array.isArray(event.plan)
      ? event.plan
          .map(normalizePlanStep)
          .filter((step: CodexPlanStep | null): step is CodexPlanStep =>
            Boolean(step),
          )
      : undefined,
    choice: normalizeConversationChoice(event.choice),
    source: typeof event.source === "string" ? event.source : undefined,
    origin: typeof event.origin === "string" && event.origin ? event.origin : undefined,
    work_id: typeof event.work_id === "string" ? event.work_id : undefined,
    feed_card_id: typeof event.feed_card_id === "string" ? event.feed_card_id : undefined,
    work_session_id:
      typeof event.work_session_id === "string"
        ? event.work_session_id
        : undefined,
    session_name:
      typeof event.session_name === "string" ? event.session_name : undefined,
    unread: typeof event.unread === "boolean" ? event.unread : undefined,
    work_review_state: normalizeWorkReviewState(event.work_review_state),
    work_session_state: normalizeWorkSessionState(event.work_session_state),
    work_result_current:
      typeof event.work_result_current === "boolean"
        ? event.work_result_current
        : undefined,
    work_phase:
      typeof event.work_phase === "string" ? event.work_phase : undefined,
    work_attention:
      typeof event.work_attention === "string"
        ? event.work_attention
        : undefined,
    work_event_kind:
      typeof event.work_event_kind === "string"
        ? event.work_event_kind
        : undefined,
    work_details_json:
      typeof event.work_details_json === "string"
        ? event.work_details_json
        : undefined,
    work_actions: parseResultActions(event.work_actions),
    plugin_account_id: typeof event.plugin_account_id === "string" && event.plugin_account_id ? event.plugin_account_id : undefined,
    grant_permission: typeof event.grant_permission === "string" && event.grant_permission ? event.grant_permission : undefined,
    ...(event.aside === true ? { aside: true } : {}),
    reply_to: typeof event.reply_to?.message_id === "string" && event.reply_to.message_id
      ? {
          message_id: event.reply_to.message_id, from: event.reply_to.from === "you" ? "you" : "brain", words: typeof event.reply_to.words === "string" ? event.reply_to.words : "",
          ...(typeof event.reply_to.ask_id === "string" && event.reply_to.ask_id ? { ask_id: event.reply_to.ask_id } : {}),
          ...(typeof event.reply_to.work_id === "string" && event.reply_to.work_id ? { work_id: event.reply_to.work_id, title: typeof event.reply_to.title === "string" ? event.reply_to.title : "" } : {}),
        }
      : undefined,
    reactions: normalizeReactions(event.reactions),
    comic_json: typeof event.comic_json === "string" && event.comic_json ? event.comic_json : undefined,
    // Normalized again later (a snapshot's reconciliation): the record is then already `answered`.
    answered: event.source === "request_answered" ? parseAnsweredRequest(event.request ?? event.answered) ?? undefined : undefined,
    work_wait_for:
      typeof event.work_wait_for === "string"
        ? event.work_wait_for
        : undefined,
    subagent: normalizeSubagent(event.subagent),
    tool: normalizeTool(event.tool),
  };
  if (
    (normalized.kind === "user_message" ||
      normalized.kind === "assistant_message") &&
    !normalized.body &&
    !normalized.attachments &&
    // A short-form body is made whole once the delta meets the events held (resolveShortBodies).
    !normalized.body_from
  ) {
    return null;
  }
  return normalized;
}

const TOOL_KINDS = new Set<ConversationToolKind>(["command", "read", "list", "search", "edit", "fetch", "web_search", "agent", "wait", "plan", "image", "browser", "other"]);
const TOOL_STATUSES = new Set<ConversationTool["status"]>(["running", "done", "failed", "refused", "interrupted"]);

function normalizeTool(value: unknown): ConversationTool | undefined {
  if (!value || typeof value !== "object") return undefined;
  const raw = value as Record<string, unknown>;
  if (!TOOL_KINDS.has(raw.kind as ConversationToolKind)) return undefined;
  const text = (key: string) => (typeof raw[key] === "string" && (raw[key] as string).trim() ? (raw[key] as string) : undefined);
  return {
    kind: raw.kind as ConversationToolKind,
    name: text("name"),
    server: text("server"),
    target: text("target"),
    more: finiteCount(raw.more) || undefined,
    scope: text("scope"),
    intent: text("intent"),
    status: TOOL_STATUSES.has(raw.status as ConversationTool["status"]) ? (raw.status as ConversationTool["status"]) : "done",
    result: text("result"),
    added: finiteCount(raw.added),
    removed: finiteCount(raw.removed),
    duration_ms: finiteCount(raw.duration_ms),
  };
}

export function conversationToolsEqual(left: ConversationTool | undefined, right: ConversationTool | undefined) {
  if (left === right) return true;
  if (!left || !right) return false;
  return left.kind === right.kind && left.name === right.name && left.server === right.server && left.target === right.target &&
    left.more === right.more && left.scope === right.scope && left.intent === right.intent && left.status === right.status &&
    left.result === right.result && left.added === right.added && left.removed === right.removed && left.duration_ms === right.duration_ms;
}

function normalizeSubagent(value: unknown): ConversationSubagent | undefined {
  if (!value || typeof value !== "object") {
    return undefined;
  }
  const raw = value as Record<string, unknown>;
  const steps = Array.isArray(raw.steps)
    ? (raw.steps
        .map(normalizeCodexConversationEvent)
        .filter(Boolean) as CodexConversationEvent[])
    : [];
  return {
    agent_id: typeof raw.agent_id === "string" ? raw.agent_id : "",
    type: typeof raw.type === "string" ? raw.type : undefined,
    description:
      typeof raw.description === "string" ? raw.description : undefined,
    finished: raw.finished === true,
    started_at:
      typeof raw.started_at === "string" ? raw.started_at : undefined,
    ended_at: typeof raw.ended_at === "string" ? raw.ended_at : undefined,
    steps,
  };
}

export function conversationSubagentsEqual(
  left: ConversationSubagent | undefined,
  right: ConversationSubagent | undefined,
) {
  return left === right || JSON.stringify(left) === JSON.stringify(right);
}

function finiteCount(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value) && value >= 0
    ? value
    : undefined;
}

function normalizeWorkReviewState(value: unknown): WorkReviewState | undefined {
  return value === "queued" ||
    value === "reserved" ||
    value === "reviewing" ||
    value === "resolved"
    ? value
    : undefined;
}

function normalizeWorkSessionState(
  value: unknown,
): WorkSessionState | undefined {
  switch (value) {
    case "open":
    case "closing":
    case "finalized":
    case "close_failed":
    case "not_required":
      return value;
    default:
      return undefined;
  }
}

const CODEX_GOAL_INTERNAL_CONTEXT_RE =
  /<codex_internal_context\b[^>]*\bsource\s*=\s*["']goal["'][^>]*>.*?<\/codex_internal_context\s*>|<codex_internal_context\b[^>]*\bsource\s*=\s*["']goal["'][^>]*\/\s*>/gis;

/**
 * A delta's upserts with their short-form bodies made whole against the events the chat held before it: a growing
 * partial reply, or the final reply taking over its partial row, comes as the held body's id and the text after it.
 * null when a body is built on an event the chat does not hold (it must ask for the snapshot again).
 */
export function resolveShortBodies(
  held: readonly CodexConversationEvent[],
  upserts: readonly CodexConversationEvent[],
): CodexConversationEvent[] | null {
  if (!upserts.some((event) => event.body_from)) return upserts as CodexConversationEvent[];
  const byId = new Map(held.map((event) => [event.id, event]));
  const out: CodexConversationEvent[] = [];
  for (const event of upserts) {
    if (!event.body_from) {
      out.push(event);
      continue;
    }
    const base = byId.get(event.body_from);
    if (!base) return null;
    const { body_from: _from, body_append: append, ...rest } = event;
    const body = sanitizeGoalInternalContext((base.body ?? "") + (append ?? ""));
    if (event.body_from === event.id) {
      // A row that only grew comes as its id, kind and new text: the rest is the row the chat holds.
      const named = Object.fromEntries(Object.entries(rest).filter(([, value]) => value !== undefined));
      out.push({ ...base, ...named, body } as CodexConversationEvent);
      continue;
    }
    out.push({ ...rest, body });
  }
  return out;
}

function sanitizeGoalInternalContext(value: unknown): string | undefined {
  if (typeof value !== "string") {
    return undefined;
  }
  const sanitized = value
    .replace(CODEX_GOAL_INTERNAL_CONTEXT_RE, "\n")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
  return sanitized || undefined;
}

function isGoalInternalContextEvent(event: Record<string, unknown>) {
  const source =
    typeof event.source === "string" ? event.source.trim().toLowerCase() : "";
  const title =
    typeof event.title === "string" ? event.title.trim().toLowerCase() : "";
  const toolName =
    typeof event.tool_name === "string"
      ? event.tool_name.trim().toLowerCase()
      : "";
  return (
    source === "goal" ||
    source === "codex_internal_context" ||
    source === "codex_internal_context:goal" ||
    title === "codex_internal_context" ||
    toolName === "codex_internal_context"
  );
}

function normalizeFileChange(
  value: unknown,
): CodexConversationFileChange | null {
  const change =
    value && typeof value === "object"
      ? (value as Record<string, unknown>)
      : null;
  if (!change || typeof change.path !== "string" || !change.path.trim()) {
    return null;
  }
  const operation = normalizeFileOperation(change.operation);
  if (!operation) {
    return null;
  }
  const additions = normalizeLineCount(change.additions);
  const deletions = normalizeLineCount(change.deletions);
  return {
    path: change.path.trim(),
    move_path:
      typeof change.move_path === "string" && change.move_path.trim()
        ? change.move_path.trim()
        : undefined,
    operation,
    additions,
    deletions,
  };
}

function normalizeFileOperation(
  value: unknown,
): CodexConversationFileOperation | undefined {
  switch (value) {
    case "add":
    case "delete":
    case "update":
      return value;
    default:
      return undefined;
  }
}

function normalizeLineCount(value: unknown): number | undefined {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0
    ? value
    : undefined;
}

function normalizePlanStep(value: any): CodexPlanStep | null {
  const step = value && typeof value === "object" ? value : {};
  const text = sanitizeGoalInternalContext(step.step);
  if (!text) {
    return null;
  }
  const status =
    step.status === "completed" ||
    step.status === "in_progress" ||
    step.status === "pending"
      ? step.status
      : "pending";
  return {
    step: text,
    status,
  };
}

function normalizeKind(value: unknown): CodexConversationEventKind | null {
  switch (value) {
    case "user_message":
    case "assistant_message":
    case "commentary":
    case "update":
    case "command":
    case "tool":
    case "web_search":
    case "patch":
    case "plan":
    case "status":
      return value;
    // An answered request's row: a status whose `source` is "request_answered", carrying the record.
    case "request_answered":
      return "status";
    // The OpenCode, Pi and DSH adapters still emit these kinds; they map onto
    // the canonical projection vocabulary at this single wire boundary, so
    // Interface tool/reasoning cards render without a per-provider UI fork.
    case "tool_call":
      return "tool";
    case "reasoning":
      return "commentary";
    default:
      return null;
  }
}

export function conversationChoicesEqual(
  left: ConversationChoice | undefined,
  right: ConversationChoice | undefined,
) {
  return left === right || JSON.stringify(left) === JSON.stringify(right);
}

function normalizeConversationChoice(value: unknown): ConversationChoice | undefined {
  if (!value || typeof value !== "object") {
    return undefined;
  }
  const raw = value as Record<string, unknown>;
  const state = raw.state;
  if (state !== "pending" && state !== "answered" && state !== "declined" && state !== "unanswered") {
    return undefined;
  }
  if (!Array.isArray(raw.questions) || raw.questions.length === 0) {
    return undefined;
  }
  const questions: ConversationChoiceQuestion[] = [];
  for (const item of raw.questions) {
    const question = item && typeof item === "object" ? (item as Record<string, unknown>) : null;
    if (!question || typeof question.question !== "string" || !Array.isArray(question.options)) {
      return undefined;
    }
    const options: ConversationChoiceOption[] = [];
    for (const optionItem of question.options) {
      const option =
        optionItem && typeof optionItem === "object" ? (optionItem as Record<string, unknown>) : null;
      if (!option || typeof option.label !== "string") {
        return undefined;
      }
      options.push({
        label: option.label,
        description: typeof option.description === "string" ? option.description : undefined,
        preview: typeof option.preview === "string" ? option.preview : undefined,
      });
    }
    questions.push({
      question: question.question,
      header: typeof question.header === "string" ? question.header : undefined,
      multi_select: question.multi_select === true,
      options,
    });
  }
  return {
    kind: typeof raw.kind === "string" ? raw.kind : "",
    state,
    questions,
    answers: Array.isArray(raw.answers)
      ? raw.answers.map((answer) => (typeof answer === "string" ? answer : ""))
      : undefined,
  };
}
