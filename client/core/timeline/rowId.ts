import type { CodexConversationEvent } from "../conversation/conversation";

/**
 * The id of the thread row an event is drawn as. A reply text block is one row from its first streamed words to its
 * final text (the same stream_key), so its row is named by that key, not by the event id, which changes when the
 * final event takes the live one's place.
 */
export function timelineRowId(event: CodexConversationEvent): string {
  return event.kind === "assistant_message" && event.stream_key ? `reply:${event.stream_key}` : event.id || `${event.kind}:${event.seq}`;
}
