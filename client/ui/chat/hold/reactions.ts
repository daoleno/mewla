import { signal, Storage } from "nsh";
import { Reactions } from "../../../core/chat/reactions";
import type { MessageReply, PieceReaction } from "../../../core/timeline/types";
import { onTransport } from "../../session";

/** The current computer's emoji on their way to it (core/chat/reactions.ts), and a count that moves as they change. */
let mine: Reactions | null = null;
const moved = signal(0);
onTransport((transport, server) => {
  const next = new Reactions(server.id, transport, Storage, () => moved.update((n) => n + 1));
  mine = next;
  return () => {
    next.close();
    if (mine === next) mine = null;
  };
});

export const emojiOn = (piece: MessageReply, kept: PieceReaction | undefined): string => {
  moved();
  return mine?.on(piece, kept) ?? kept?.emoji ?? "";
};

export const react = (piece: MessageReply, text: string, emoji: string): void => mine?.react(piece, text, emoji);
