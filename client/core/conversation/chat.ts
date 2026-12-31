import type { Transport } from "../transport";
import { chatCacheKey } from "./draft";
import type { MessageOutbox, OutboxEntry, OutboxEvent } from "./outbox";
import { UNCERTAIN_SEND_ERROR, undeliveredSendError } from "./pendingUserMessages";
import { readingPlaceOf } from "../timeline/readingPlace";
import type { AboutWork, MessageReply } from "../timeline/types";
import { subscribeConversation, type ConversationResume, type ConversationTarget, FIRST_EVENTS } from "./subscription";
import {
  initialInterfaceChatThreadState,
  interfaceChatThreadReducer,
  interfaceConversationStreamErrorMessage,
  rememberInterfaceConversation,
  type InterfaceChatThreadAction,
  type InterfaceChatThreadState,
  type ComposerAttachment,
  type PendingUserMessageInput,
} from "./thread";
import type { SendAttachment } from "./send";

export { chatCacheKey };

/** A chat's first snapshot later than `slowMs` after it opened is reported (chat_slow). Tests shorten it. */
export const chatTiming = { slowMs: 2_000 };

/** What the daemon is told about each file: where it keeps it (the phone's own URI stays here). */
function sendAttachments(files: readonly ComposerAttachment[]): SendAttachment[] {
  return files.map((file) => ({ name: file.name, path: file.path, ...(file.mimeType ? { content_type: file.mimeType } : {}) }));
}

export interface ChatOptions {
  serverId: string;
  transport: Transport;
  target: ConversationTarget;
  outbox: MessageOutbox;
  /**
   * The scope its timeline keeps its reading place under (readingPlace.ts). A chat opened where it was read
   * back to asks for the whole thread at once: the newest events first, then the older ones above, would
   * move the rows it opens on.
   */
  readingScope?: string;
}

/**
 * One open chat (Brain's thread or a Session): the transcript the daemon streams,
 * and the person's messages it has not echoed yet. It follows the
 * conversation whenever the transport is connected and again after every
 * reconnect or stream gap; sends go only through the outbox, under ids the
 * daemon dedupes on. Nothing here throws into the caller. `close()` when the
 * computer, the thread or the screen goes away.
 */
export class Chat {
  readonly cacheKey: string;
  private state: InterfaceChatThreadState;
  private readonly listeners = new Set<(state: InterfaceChatThreadState) => void>();
  private readonly rowByRequest = new Map<string, string>();
  private readonly stops: Array<() => void> = [];
  private unsubscribe: (() => void) | null = null;
  private generation = 0;
  /** The daemon's generation of the stream this chat last applied (resume on the next socket). */
  private serverGeneration: string | undefined;
  private resyncToken = 0;
  private closed = false;
  /** How its first snapshot came (chat_slow): when it opened, first and last asked for it, how many times. */
  private readonly openedAt = Date.now();
  private firstFollowAt = 0;
  private lastFollowAt = 0;
  private follows = 0;
  private timed = false;

  constructor(private readonly options: ChatOptions) {
    const { serverId, target, transport, outbox } = options;
    this.cacheKey = chatCacheKey(serverId, target.targetId, target.conversationScopeKey);
    this.state = initialInterfaceChatThreadState(this.cacheKey);
    // Back on a socket, the chat goes on from where it was (resume) rather than taking the whole thread again.
    this.stops.push(transport.on("connected", () => this.follow(true)));
    this.stops.push(transport.on("disconnected", () => this.stopFollowing()));
    // The connection moved onto another socket (Transport's make-before-break): the computer follows per socket.
    this.stops.push(transport.on("moved", () => this.follow(true)));
    this.stops.push(outbox.subscribe((event) => this.onOutbox(event)));
    this.follow();
    this.showQueued();
    void outbox.hydrate().then(() => this.showQueued());
  }

  get current(): InterfaceChatThreadState {
    return this.state;
  }

  onChange(listener: (state: InterfaceChatThreadState) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  /** Queues the message: the row shows at once, delivery (now or after a reconnect) is the outbox's. */
  send(text: string, attachments: ComposerAttachment[] = [], work?: AboutWork, reply?: MessageReply): void {
    const body = text.trim();
    if ((!body && attachments.length === 0) || this.closed) return;
    const { outbox, serverId, target } = this.options;
    const requestId = outbox.mintId();
    const rowId = this.addPending({ body, sentText: text, attachments, lifecycle: "pending", dispatchRequestId: requestId, ...(work ? { work } : {}), ...(reply ? { reply } : {}) });
    this.rowByRequest.set(requestId, rowId);
    outbox.enqueue({ id: requestId, serverId, workerId: target.targetId, conversationScopeKey: target.conversationScopeKey, text, attachments: sendAttachments(attachments), ...(work ? { work } : {}), ...(reply ? { reply } : {}) });
  }

  /** "Send again" or "Delete" on a message that could not be delivered. */
  actOnFailed(rowId: string, action: "retry" | "discard"): void {
    const message = this.state.pendingUserMessages.find((m) => m.id === rowId && m.lifecycle === "failed");
    if (!message) return;
    const { outbox, serverId, target } = this.options;
    // A message the computer holds is never the phone's to send (a new Session's first): no retry makes it twice.
    if (outbox.get(message.dispatchRequestId)?.state === "held") return;
    if (action === "discard") {
      outbox.discard(message.dispatchRequestId);
      this.rowByRequest.delete(message.dispatchRequestId);
      this.dispatch({ type: "discard_pending_user_message", id: message.id });
      return;
    }
    if (outbox.resend(message.dispatchRequestId)) return;
    const requestId = outbox.mintId();
    this.rowByRequest.set(requestId, message.id);
    this.dispatch({ type: "begin_pending_user_message_attempt", id: message.id, requestId });
    outbox.enqueue({ id: requestId, serverId, workerId: target.targetId, conversationScopeKey: target.conversationScopeKey, text: message.sentText, attachments: sendAttachments(message.attachments), ...(message.work ? { work: message.work } : {}), ...(message.reply ? { reply: message.reply } : {}) });
  }

  /** The computer says the agent stopped without reading what it was handed: a message it took and no transcript holds was not sent. */
  notRead(): void {
    for (const message of this.state.pendingUserMessages) {
      if (message.lifecycle !== "pending" || this.options.outbox.get(message.dispatchRequestId)) continue;
      this.dispatch({
        type: "settle_pending_user_message",
        id: message.id,
        settlement: { kind: "reject", requestId: message.dispatchRequestId, code: "not_read", message: undeliveredSendError("not_read") },
      });
    }
  }

  /** Reads the conversation again ("Try again" on a chat that did not load); a no-op while disconnected. */
  reload(): void {
    this.follow();
  }

  close(): void {
    if (this.closed) return;
    this.closed = true;
    this.stopFollowing();
    this.stops.splice(0).forEach((stop) => stop());
    this.listeners.clear();
  }

  private follow(resuming = false): void {
    if (this.closed || this.options.transport.state !== "connected") return;
    this.stopFollowing();
    const resume = resuming ? this.resumePoint() : undefined;
    const generation = ++this.generation;
    this.follows += 1;
    this.lastFollowAt = Date.now();
    this.firstFollowAt ||= this.lastFollowAt;
    this.dispatch({ type: "stream_start", generation });
    this.unsubscribe = subscribeConversation(this.options.transport, this.options.target, {
      onSnapshot: (payload) => {
        this.timeFirstSnapshot();
        this.dispatch({ type: "snapshot", payload, generation });
        this.applied(payload.revision, payload.generation, generation);
      },
      onDelta: (delta) => {
        this.dispatch({ type: "delta", delta, generation });
        this.applied(delta.revision, delta.generation, generation);
      },
      onSyncStatus: (status) => {
        this.dispatch({ type: "sync_status", status, generation });
        this.applied(status.revision, status.generation, generation);
      },
      onResumed: (payload) => {
        this.dispatch({ type: "resumed", payload, generation });
        this.applied(payload.revision, payload.generation, generation);
      },
      onSuggestion: (suggestion) => this.dispatch({ type: "suggestion", suggestion, generation }),
      onError: (error) => this.dispatch({ type: "stream_error", error: interfaceConversationStreamErrorMessage(error), generation }),
    }, { firstEvents: this.opensAtItsEnd() ? FIRST_EVENTS : undefined, resume });
  }

  /** Where this chat is in the daemon's stream, when it holds the conversation and is not waiting for a snapshot. */
  private resumePoint(): ConversationResume | undefined {
    const { conversation, awaitingSnapshot, streamCursor } = this.state;
    if (!this.serverGeneration || !conversation || awaitingSnapshot || streamCursor.revision <= 0) return undefined;
    return { generation: this.serverGeneration, revision: streamCursor.revision };
  }

  /** Remembers the daemon's generation once the frame of that revision is the one this chat holds. */
  private applied(revision: number, serverGeneration: string | undefined, generation: number): void {
    const cursor = this.state.streamCursor;
    if (cursor.generation === generation && cursor.revision === revision && revision > 0) this.serverGeneration = serverGeneration;
  }

  /**
   * A chat whose first snapshot took over `chatTiming.slowMs` says where the time went, in the computer's log (0.4.28 gate:
   * 2 of 17 web reloads drew the Session chat ~5 s late, a Windows user saw a 6 s skeleton; nothing said why):
   * the wait for a connection, then for the computer's answer, and how often it was asked for.
   */
  private timeFirstSnapshot(): void {
    if (this.timed) return;
    this.timed = true;
    const now = Date.now();
    const total = now - this.openedAt;
    if (total < chatTiming.slowMs) return;
    const page = typeof performance !== "undefined" && typeof performance.now === "function" ? ` page=${Math.round(performance.now())}ms` : "";
    const body = `total=${total}ms connect=${this.firstFollowAt - this.openedAt}ms answer=${now - this.lastFollowAt}ms asks=${this.follows}${page}`;
    try {
      this.options.transport.send({ type: "client_diagnostic", name: "chat_slow", request_id: `chat-${this.options.target.targetId}`.slice(0, 80), body });
    } catch {
      // Offline: nothing to tell it with.
    }
  }

  /** Holds nothing yet and opens at its newest row: the newest events are what it shows first. */
  private opensAtItsEnd(): boolean {
    if (this.state.conversation?.events.length) return false;
    return !(this.options.readingScope && readingPlaceOf(this.options.readingScope));
  }

  private stopFollowing(): void {
    this.unsubscribe?.();
    this.unsubscribe = null;
  }

  private dispatch(action: InterfaceChatThreadAction): void {
    if (this.closed) return;
    const next = interfaceChatThreadReducer(this.state, action);
    if (next === this.state) return;
    const previous = this.state;
    this.state = next;
    if (next.pendingUserMessages !== previous.pendingUserMessages) this.settleDelivered(previous, next);
    if (next.conversation !== previous.conversation) rememberInterfaceConversation(this.cacheKey, next.conversation);
    this.listeners.forEach((listener) => listener(next));
    // A revision gap: the reducer asks for the stream again from a fresh snapshot.
    if (next.resyncToken !== this.resyncToken) {
      this.resyncToken = next.resyncToken;
      this.follow();
    }
  }

  /** Rows the conversation took (their receipt or echo came): the queue lets go of what it could not prove. */
  private settleDelivered(previous: InterfaceChatThreadState, next: InterfaceChatThreadState): void {
    const kept = new Set(next.pendingUserMessages.map((message) => message.id));
    for (const message of previous.pendingUserMessages) {
      if (!kept.has(message.id)) this.options.outbox.delivered(message.dispatchRequestId);
    }
  }

  private addPending(message: PendingUserMessageInput): string {
    const id = `pending:${Date.now().toString(36)}:${Math.random().toString(36).slice(2, 8)}`;
    this.dispatch({ type: "add_pending_user_message", message: { ...message, id, createdAt: new Date().toISOString() } });
    // A row the queue brought back may meet its echo at once, in the thread it opens on.
    if (!this.state.pendingUserMessages.some((m) => m.id === id)) this.options.outbox.delivered(message.dispatchRequestId);
    return id;
  }

  private mine(entry: OutboxEntry): boolean {
    const { serverId, target } = this.options;
    return entry.serverId === serverId && entry.workerId === target.targetId && (entry.conversationScopeKey ?? "") === (target.conversationScopeKey ?? "");
  }

  private rowFor(requestId: string): string | undefined {
    return this.rowByRequest.get(requestId) ?? this.state.pendingUserMessages.find((m) => m.dispatchRequestId === requestId)?.id;
  }

  /** Messages queued before this chat opened (or before the app restarted, or by the Expo app) get their row back. */
  private showQueued(): void {
    const { outbox, serverId, target } = this.options;
    for (const entry of outbox.entriesFor(serverId, target.targetId, target.conversationScopeKey)) {
      if (this.rowFor(entry.id)) continue;
      const failed = entry.state === "undeliverable";
      // Sent before this chat opened: it is matched to its echo by when it was sent. Without that the thread's first
      // message was taken for it, and one still waiting (its computer away) was gone after a reload (12-24).
      const rowId = this.addPending({
        body: entry.text.trim(),
        sentText: entry.text.trim(),
        attachments: (entry.attachments ?? []).map((file) => ({ name: file.name, path: file.path, mimeType: file.content_type })),
        lifecycle: failed ? "failed" : "pending",
        dispatchRequestId: entry.id,
        sentAt: entry.createdAt,
        ...(entry.work ? { work: entry.work } : {}),
        ...(entry.reply ? { reply: entry.reply } : {}),
        ...(failed ? { failureCode: entry.failureCode, failureMessage: undeliveredSendError(entry.failureCode) } : {}),
      });
      this.rowByRequest.set(entry.id, rowId);
    }
  }

  private onOutbox(event: OutboxEvent): void {
    if (event.kind === "changed") {
      if (event.serverId === this.options.serverId) this.showQueued();
      return;
    }
    const entry = event.entry;
    if (!this.mine(entry)) return;
    if (event.kind === "reidentified") {
      const rowId = this.rowFor(event.previousId);
      if (!rowId) return;
      this.rowByRequest.delete(event.previousId);
      this.rowByRequest.set(entry.id, rowId);
      this.dispatch({ type: "begin_pending_user_message_attempt", id: rowId, requestId: entry.id });
      return;
    }
    const rowId = this.rowFor(entry.id);
    if (!rowId) return;
    if (event.kind === "withdrawn") {
      this.rowByRequest.delete(entry.id);
      this.dispatch({ type: "withdraw_pending_user_message", id: rowId });
      return;
    }
    if (event.kind === "accepted") {
      this.dispatch({ type: "settle_pending_user_message", id: rowId, settlement: { kind: "acknowledge", requestId: entry.id } });
    } else if (event.kind === "uncertain") {
      this.dispatch({
        type: "settle_pending_user_message",
        id: rowId,
        settlement: { kind: "uncertain", requestId: entry.id, code: "input_uncertain", message: UNCERTAIN_SEND_ERROR },
      });
    } else if (event.kind === "undeliverable") {
      this.dispatch({
        type: "settle_pending_user_message",
        id: rowId,
        settlement: { kind: "reject", requestId: entry.id, code: entry.failureCode ?? "undeliverable", message: undeliveredSendError(entry.failureCode) },
      });
    }
  }
}
