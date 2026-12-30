/**
 * The timeline's item types, which the Expo app declared beside its views and
 * stores. Copied as type text; core has no views.
 */
import type { CodexPlanStep } from "../conversation/conversation";
import type { PendingUserMessageLifecycle } from "../conversation/pendingUserMessages";
import type { ActivityTimelineItem } from "./activityTypes";
import type { BrainWorkResultEvent } from "./brainWorkEvent";
import type { ComicTimelineItem } from "../comics/comic";
import type { GrantRequestTimelineItem } from "./grantRequestModel";
import type { PluginNoticeTimelineItem } from "./pluginNoticeModel";
import type { BrainCurrentWork } from "../work/types";
import type { AnsweredRequest } from "./answered";

// components/terminal/InterfaceTimelineItemView.tsx
export type TimelineItem =
  | (MessageTimelineItem & { role: "user" })
  | (MessageTimelineItem & { role: "assistant" })
  | ActivityTimelineItem
  | PlanTimelineItem
  | BrainWorkEventTimelineItem
  | PluginNoticeTimelineItem
  | GrantRequestTimelineItem
  | ComicTimelineItem
  | AnsweredTimelineItem
  | AgentScreenTimelineItem;

/** An answered request's sealed line, where it was asked (WIRE §2); `keys` are its card keys. */
export type AnsweredTimelineItem = {
  type: "answered";
  id: string;
  timestamp?: string;
  record: AnsweredRequest;
  keys: readonly string[];
};

// components/terminal/InterfaceTimelineMessage.tsx
export type DisplayAttachment = {
  name: string;
  path: string;
  localUri?: string;
  mimeType?: string;
};

export interface MessageTimelineItem {
  type: "message";
  id: string;
  role: "user" | "assistant";
  timestamp?: string;
  body: string;
  attachments: DisplayAttachment[];
  pending?: boolean;
  pendingLifecycle?: PendingUserMessageLifecycle;
  pendingAccessibilityLabel?: string;
  /** Why a message was not sent, when the person can act on it (a question open in the Session); else none. */
  pendingFailureReason?: string;
  onRetryPending?: () => void;
  onDiscardPending?: () => void;
  streaming?: boolean;

  /** The computer's id of this message, where the row's own id is another (a reply that streamed). */
  messageId?: string;
  /** Process-local presentation alias; provider id/body remain canonical. */
  turnFocusAnchorId?: string;
  /** A delegated Worker's brief: its task alone, which the chat shows instead of `body` (`delegatedBrief.ts`). */
  delegatedTask?: string;
  /** The Work the person attached to their message (Brain chat's Work chip): its title shows above the words. */
  work?: AboutWork;
  /** What the person's message answers: a piece of Brain's reply, a result, or a message of their own. */
  reply?: MessageReply;
  /** The person's emoji on its pieces, as the computer keeps them. */
  reactions?: PieceReaction[];
}

/** An emoji on one piece of a message: the piece by its Work and first words (`pieceWords`). `emoji` is "" once taken back; `at`: when it was last changed, by the computer's clock. */
export type PieceReaction = { emoji: string; words: string; work?: string; at?: number };

/** A Work a message is about: its id and the title its row reads. `card`: a card of the feed instead, with its headline. */
export type AboutWork = { id: string; title: string; card?: true };

/**
 * The one piece of the thread a message answers or an emoji is on (owner 12-28, the held piece's Reply): the message it
 * stands in, its first words (core/timeline/pieces.ts) and, when it is about one, its Work.
 */
export type MessageReply = { messageId: string; from: "brain" | "you"; words: string; work?: AboutWork; /** The ask whose question the words are: the person's answer quotes it, and a tap goes to it. */ askId?: string; /** The whole piece on its way to the computer (`pieceBody`), which reads which ask stands in it; not in the thread. */ text?: string };

/** Whether a quote is a question the person answered (an ask, or a Work's own), not a piece they replied to. */
export const quotesQuestion = (reply: MessageReply): boolean => Boolean(reply.askId) || reply.messageId.startsWith("work-question:");

// components/terminal/InterfaceTimelinePlanTypes.ts
export interface PlanTimelineItem {
  type: "plan";
  id: string;
  timestamp?: string;
  explanation?: string;
  steps: CodexPlanStep[];
}

// components/terminal/InterfaceTimelineDateDivider.tsx
export type DateDividerItem = {
  type: "date-divider";
  id: string;
  label: string;
};

// components/brain/BrainWorkEventCard.tsx
export type BrainWorkEventTimelineItem = {
  type: "brain-work-event";
  id: string;
  timestamp: string;
  event: BrainWorkResultEvent;
  events: BrainWorkResultEvent[];
  sourceCount?: number;
  currentWork?: BrainCurrentWork;
  onPress?: () => void;
  /** What `onPress` opens: its Session (listed on the computer) rather than its Work. */
  canOpenSession?: boolean;
  /** Brain only: the cat sits on this slip because its Work needs you. */
  catPerched?: boolean;
};

/** An agent's screen in the turn that used it (screenRows.ts): the live picture, or the turn's last one. */
export type AgentScreenTimelineItem = {
  type: "agent-screen";
  id: string;
  timestamp?: string;
  /** From when to when pictures are this turn's (core/screen/still.ts). */
  since: number;
  until?: number;
  /** Brain's thread: the Work whose Worker's screen it is. None: the Session's own. */
  work?: string;
};

// Brain's Work: one source (core/work/types).
export type { BrainCurrentWork } from "../work/types";

// store/workers.tsx
export type WorkerPromptKind = 'permission' | 'plan' | 'choice' | 'startup' | 'approval' | 'signin';

/** One row of a prompt's numbered menu; `number` is the digit that picks it. */
export interface WorkerPromptOption {
  number: number;
  label: string;
  description?: string;
  selected?: boolean;
}

/** One question (tab) of a choice prompt. */
export interface WorkerPromptQuestion {
  header?: string;
  question: string;
  multi_select?: boolean;
  allows_other?: boolean;
  answered?: boolean;
  options: WorkerPromptOption[];
}

/**
 * A blocking prompt the daemon read from the Session's terminal. Menu kinds
 * (permission, plan, startup, approval) carry `options` and are answered by
 * option number; a `choice` prompt carries `questions`.
 */
export interface WorkerPrompt {
  id: string;
  kind: WorkerPromptKind;
  provider: string;
  title: string;
  request?: string;
  options?: WorkerPromptOption[];
  questions?: WorkerPromptQuestion[];
  call_id?: string;
  /** A Claude permission's tool ("Bash", "Read") and its one line (the command, else the file), when the daemon can name the call (WIRE §7). */
  tool?: string;
  summary?: string;
  /** A sign-in screen's page to open (`signin`). */
  link?: string;
  /** A one-time code to enter on `link`'s page (Codex). */
  code?: string;
  /** What a sign-in screen takes as text, answered with `text` (Claude: the code `link`'s page shows). */
  input?: string;
  /**
   * When this showing of the prompt appeared (WIRE §2). `id` is drawn from what the prompt shows, so an agent that asks
   * the same thing again shows the same id; this tells the showings apart, and an answer's record carries the same time.
   */
  asked_at?: string;
}

/**
 * The key of a Session's prompt as a card and a tray row: one per showing (`asked_at`), so the answer to a question is
 * never taken for the same question asked again. A daemon from before showings were stamped gives the bare key.
 */
export function promptRequestKey(workerId: string, prompt: Pick<WorkerPrompt, "id" | "asked_at">): string {
  return `prompt:${workerId}:${prompt.id}${showingSuffix(prompt.asked_at)}`;
}

/** The key without its showing: what stays the same while one question is on screen, across a daemon restart too. */
export function promptBaseKey(key: string): string {
  const at = key.startsWith("prompt:") ? key.lastIndexOf("@") : -1;
  return at > 0 ? key.slice(0, at) : key;
}

export function showingSuffix(askedAt: string | undefined): string {
  if (!askedAt) return "";
  const ms = Date.parse(askedAt);
  return `@${Number.isFinite(ms) ? ms : askedAt}`;
}
