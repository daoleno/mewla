import type { CodexConversationEvent } from "../conversation/conversation";

/**
 * The id of the thread row an event is drawn as. A reply text block is one row from its first streamed words to its
 * final text (the same stream_key), so its row is named by that key, not by the event id, which changes when the
 * final event takes the live one's place.
 */
export function timelineRowId(event: CodexConversationEvent): string {
  return event.kind === "assistant_message" && event.stream_key ? `${REPLY_ROW_PREFIX}${event.stream_key}` : event.id || `${event.kind}:${event.seq}`;
}

/** What starts the row id of a reply text block with a stream key: a Claude reply's (the one Brain Chat's live text grows). */
export const REPLY_ROW_PREFIX = "reply:";

/**
 * Whether a row's streaming text is typed out at the reply's pace (core/timeline/reveal.ts): only a Claude reply's text
 * block, which Brain Chat's live text grows in runs. Codex, Grok and Pi replies (no stream key) show as they come.
 */
export function typesOut(rowId: string): boolean {
  return rowId.startsWith(REPLY_ROW_PREFIX);
}
