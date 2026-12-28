import { signal, untracked } from "nsh";
import type { MessageReply } from "../../../core/timeline/types";
import { onTransport } from "../../session";

/** The person's emoji on the pieces of Brain's thread, by piece. */
const mine = signal<ReadonlyMap<string, string>>(new Map());
onTransport(() => () => mine.set(new Map()));

const keyOf = (piece: MessageReply) => `${piece.messageId}\n${piece.work?.id ?? ""}\n${piece.words}`;

export const emojiOn = (piece: MessageReply): string => mine().get(keyOf(piece)) ?? "";

export function react(piece: MessageReply, emoji: string): void {
  const next = new Map(untracked(mine));
  if (emoji) next.set(keyOf(piece), emoji);
  else next.delete(keyOf(piece));
  mine.set(next);
}
