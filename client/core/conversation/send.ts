import type { Frame, Transport } from "../transport";
import type { MessageReply } from "../timeline/types";

/** A file staged in the upload store, sent next to the text as a typed field. */
export type SendAttachment = {
  name: string;
  path: string;
  content_type?: string;
};

export type StructuredCommandFailure = {
  requestId: string;
  code: string;
  message: string;
};

export type StructuredCommandOutcome =
  | { kind: "sent" }
  | { kind: "pending"; code?: string; message?: string }
  | { kind: "failed"; failure: StructuredCommandFailure }
  | { kind: "connection_closed" };

export type StructuredCommandReceipt = {
  requestId: string;
  outcome: Promise<StructuredCommandOutcome>;
};

export interface SendInput {
  requestId: string;
  workerId: string;
  text: string;
  attachments?: SendAttachment[];
  conversationScopeKey?: string;
  /** Brain only: the Work the person attached; Brain reads the message framed with it (daemon brain/work_input.go). */
  workId?: string;
  /** Brain only: the piece of its thread the message answers. A computer from before it reads the message as it is. */
  reply?: MessageReply;
  /** Brain only: the card of the feed the person attached (daemon feed/view.go `Discuss`). */
  feedCardId?: string;
}

/**
 * Sends one `send_input` and reports only what the daemon said about it: sent,
 * pending (`input_uncertain` when it can't tell), failed, or the connection
 * closed first. Never throws: a send while offline is `connection_closed`, and
 * the outbox sends it again on the next connection under the same id.
 */
export function sendInput(transport: Transport, input: SendInput): StructuredCommandReceipt {
  const { requestId } = input;
  const outcome = new Promise<StructuredCommandOutcome>((resolve) => {
    const stops: Array<() => void> = [];
    const settle = (value: StructuredCommandOutcome) => {
      stops.forEach((stop) => stop());
      resolve(value);
    };
    const mine = (frame: Frame) => frame.request_id === requestId;
    stops.push(transport.on("input_sent", (frame) => mine(frame) && settle({ kind: "sent" })));
    stops.push(
      transport.on("input_pending", (frame) =>
        mine(frame) && settle({ kind: "pending", code: optional(frame.code), message: optional(frame.message) })),
    );
    stops.push(
      transport.on("input_failed", (frame) =>
        mine(frame) &&
        settle({ kind: "failed", failure: { requestId, code: String(frame.code ?? "input_failed"), message: String(frame.message ?? "") } })),
    );
    stops.push(transport.on("disconnected", () => settle({ kind: "connection_closed" }), { whileAway: true }));
    try {
      transport.send({
        type: "send_input",
        request_id: requestId,
        worker_id: input.workerId,
        text: input.text,
        ...(input.attachments?.length ? { attachments: input.attachments } : {}),
        ...(input.conversationScopeKey ? { conversation_scope_key: input.conversationScopeKey } : {}),
        ...(input.workId ? { work_id: input.workId } : {}),
        ...(input.reply ? { reply_to: { message_id: input.reply.messageId, from: input.reply.from, words: input.reply.words, ...(input.reply.askId ? { ask_id: input.reply.askId } : {}), ...(input.reply.text ? { text: input.reply.text } : {}) } } : {}),
        ...(input.feedCardId ? { feed_card_id: input.feedCardId } : {}),
      });
    } catch {
      settle({ kind: "connection_closed" });
    }
  });
  return { requestId, outcome };
}

function optional(value: unknown): string | undefined {
  return typeof value === "string" && value ? value : undefined;
}
