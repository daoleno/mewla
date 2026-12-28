import type { KeyValueStore } from "../platform";
import { SERVER_SCOPED_KEYS } from "../servers";
import type { MessageReply, PieceReaction } from "../timeline/types";
import type { Transport } from "../transport";

/** Where a computer's emoji that have not reached it wait. */
export const REACTIONS_KEY = SERVER_SCOPED_KEYS.brainReactions;
interface Waiting {
  piece: MessageReply;
  /** The whole piece: whether its words ask something is the computer's to judge. */
  text: string;
  /** "" takes it back. */
  emoji: string;
  sent?: boolean;
  /** When the computer took it (`PieceReaction.at`); one from before 0.5.30 does not say. */
  at?: number;
}

/** What the computer keeps on a piece; none when it has no word of it. */
export function keptEmoji(reactions: readonly PieceReaction[] | undefined, piece: MessageReply): PieceReaction | undefined {
  return reactions?.find((on) => on.words === piece.words && (on.work ?? "") === (piece.work?.id ?? ""));
}

/**
 * The person's emoji on the pieces of one computer's Brain chat, on their way there (`brain_react`). The badge shows at
 * once; a pick made while the computer is away waits in storage and goes when it is back, only the last one of each
 * piece. The computer keeps them, so every device shows the same (`PieceReaction` on the message).
 */
export class Reactions {
  private waiting = new Map<string, Waiting>();
  private sending = false;
  private stopped = false;
  private readonly stop: () => void;
  private readonly loaded: Promise<void>;

  constructor(private readonly serverId: string, private readonly transport: Transport, private readonly storage: KeyValueStore, private readonly changed: () => void) {
    this.stop = transport.on("connected", () => void this.flush(), { whileAway: true });
    this.loaded = this.load();
  }

  close(): void {
    this.stopped = true;
    this.stop();
  }

  /**
   * What stands on a piece: the pick from here until the thread brings the computer's own word of it (a message still on
   * its way to Brain is not in the thread yet, and brings none), from then on what the computer keeps, which another
   * device may have changed or taken back since.
   */
  on(piece: MessageReply, kept: PieceReaction | undefined): string {
    const key = keyOf(piece);
    const entry = this.waiting.get(key);
    // Taken with no time: nothing ever stood there (or a computer from 0.5.29), so any dated word came after.
    const known = entry?.sent && (entry.at ? (kept?.at ?? 0) >= entry.at : Boolean(kept?.at) || entry.emoji === (kept?.emoji ?? ""));
    if (known) this.waiting.delete(key);
    return entry && !known ? entry.emoji : kept?.emoji ?? "";
  }

  react(piece: MessageReply, text: string, emoji: string): void {
    const key = keyOf(piece);
    this.waiting.delete(key);
    this.waiting.set(key, { piece, text, emoji });
    this.save();
    this.changed();
    void this.flush();
  }

  private async flush(): Promise<void> {
    await this.loaded;
    if (this.sending || this.stopped) return;
    this.sending = true;
    try {
      for (;;) {
        const next = [...this.waiting].find(([, entry]) => !entry.sent);
        if (!next || this.stopped || this.transport.state !== "connected") return;
        const [key, entry] = next;
        const { piece } = entry;
        try {
          const { at } = await this.transport.request<{ at?: number }>("brain_react", { emoji: entry.emoji, text: entry.text, work_id: piece.work?.id, reply_to: { message_id: piece.messageId, from: piece.from, words: piece.words } }, { reply: "brain_react", errors: ["error"] });
          entry.at = at;
          entry.sent = true;
        } catch (error) {
          // No answer: it goes again with the next connection (the same emoji twice is one). Refused: the badge goes.
          if (!(error as { code?: string }).code) return;
          if (this.waiting.get(key) === entry) this.drop(key);
          continue;
        }
        this.save();
        // The thread may have brought it, and what came after, before this answer.
        this.changed();
      }
    } finally {
      this.sending = false;
    }
  }

  private drop(key: string): void {
    this.waiting.delete(key);
    this.save();
    this.changed();
  }

  private async load(): Promise<void> {
    try {
      const kept = JSON.parse((await this.storage.getItem(REACTIONS_KEY + this.serverId)) ?? "[]") as Waiting[];
      for (const entry of Array.isArray(kept) ? kept : []) {
        if (entry?.piece?.messageId && typeof entry.emoji === "string" && !this.waiting.has(keyOf(entry.piece))) this.waiting.set(keyOf(entry.piece), entry);
      }
      if (this.waiting.size && !this.stopped) this.changed();
    } catch {
      // Nothing readable waits.
    }
  }

  private save(): void {
    const left = [...this.waiting.values()].filter((entry) => !entry.sent);
    const key = REACTIONS_KEY + this.serverId;
    void (left.length ? this.storage.setItem(key, JSON.stringify(left)) : this.storage.removeItem(key)).catch(() => {});
  }
}

const keyOf = (piece: MessageReply) => `${piece.messageId}\n${piece.work?.id ?? ""}\n${piece.words}`;
