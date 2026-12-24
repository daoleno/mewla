import { computed, signal, untracked } from "nsh";
import { asksOfSnapshot } from "../../core/timeline/asks";
import type { BrainCurrentWork } from "../../core/work/types";
import { workName } from "../../core/work/surface";
import type { AskHost } from "../chat/AskCard";
import { brainFiles } from "../chat/links";
import { chatTextLinks } from "../chat/LinkedText";

import { brain } from "../session";
import { openWorkDetail } from "../shell/nav";

/** What Brain asks in its replies, as the current computer keeps it. */
export const asks = computed(() => asksOfSnapshot(brain()));

/** Why a link in a question did not open, for Brain's page to say (Home). */
export const askNotice = signal("");

/** Where Brain's thread, now or in Find's view, draws them. */
export const askHost: AskHost = {
  asks,
  workTitle: (id) => {
    const work = (brain()?.current_work as BrainCurrentWork[] | undefined)?.find((item) => item.work_id === id);
    return work ? workName(work) : "";
  },
  onWork: (id) => openWorkDetail(id),
  links: chatTextLinks(brainFiles((text) => askNotice.set(text))),
};

/** Where an open ask stands: the newest message that asks it, and that message's thread. */
export function askPlace(id: string): { messageId: string; threadId: string } | null {
  const ask = untracked(asks).find((item) => item.id === id);
  const place = ask?.places.at(-1);
  return ask && place ? { messageId: place.message_id, threadId: ask.thread_id || untracked(brain)?.chat_thread_id || "" } : null;
}
