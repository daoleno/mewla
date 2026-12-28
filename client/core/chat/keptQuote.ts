import { DRAFT_MAX_AGE_MS } from "../conversation/draft";
import type { KeyValueStore } from "../platform";
import { SERVER_SCOPED_KEYS } from "../servers";
import type { MessageReply } from "../timeline/types";

/**
 * What the message being written to one computer's Brain answers, kept beside the draft: it is there after the app was
 * closed, as the draft is, and for as long. It is one chat's: a new chat's Brain never said those words.
 */
export async function keptQuote(storage: KeyValueStore, serverId: string, thread: string, now = Date.now()): Promise<MessageReply | null> {
  try {
    const kept = JSON.parse((await storage.getItem(SERVER_SCOPED_KEYS.brainQuote + serverId)) ?? "null") as { t?: number; thread?: string; reply?: MessageReply } | null;
    if (kept?.thread !== thread || !kept.reply?.messageId || typeof kept.t !== "number" || now - kept.t > DRAFT_MAX_AGE_MS) return null;
    return kept.reply;
  } catch {
    return null;
  }
}

export function keepQuote(storage: KeyValueStore, serverId: string, thread: string, reply: MessageReply | null, now = Date.now()): void {
  const key = SERVER_SCOPED_KEYS.brainQuote + serverId;
  void (reply ? storage.setItem(key, JSON.stringify({ t: now, thread, reply })) : storage.removeItem(key)).catch(() => {});
}
