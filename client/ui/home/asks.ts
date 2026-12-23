import { computed, untracked } from "nsh";
import { asksOfSnapshot } from "../../core/timeline/asks";
import type { BrainCurrentWork } from "../../core/work/types";
import type { AskHost } from "../chat/AskCard";
import { brain } from "../session";
import { openWorkDetail } from "../shell/nav";

/** What Brain asks in its replies, as the current computer keeps it. */
export const asks = computed(() => asksOfSnapshot(brain()));

/** Where Brain's thread, now or in Find's view, draws them. */
export const askHost: AskHost = {
  asks,
  workTitle: (id) => (brain()?.current_work as BrainCurrentWork[] | undefined)?.find((work) => work.work_id === id)?.title ?? "",
  onWork: (id) => openWorkDetail(id),
};

/** Where an open ask stands: the newest message that asks it, and that message's thread. */
export function askPlace(id: string): { messageId: string; threadId: string } | null {
  const ask = untracked(asks).find((item) => item.id === id);
  const place = ask?.places.at(-1);
  return ask && place ? { messageId: place.message_id, threadId: ask.thread_id || untracked(brain)?.chat_thread_id || "" } : null;
}
