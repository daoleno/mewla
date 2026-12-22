import type { CodexConversationEvent } from "../conversation/conversation";

/**
 * A comic made of a moment in Chat (daemon/comics): one row of Brain's thread that changes as it is thought of and
 * drawn. The computer holds it; the row carries all the app draws, so nothing is asked for again.
 */

/** thinking: its script is being written; drawing: it is ordered; ready: it is here; broke: trying again may work. */
export type ComicTakeState = "thinking" | "drawing" | "ready" | "broke";

/** One ending. `picture` and `marked` (with the cat under it) are files on the computer. */
export interface ComicTake {
  state: ComicTakeState;
  title: string;
  captions: string[];
  picture: string;
  marked: string;
  say: string;
  /** The change being made, in the person's words; empty when none is. */
  asked: string;
  undo: boolean;
  /** Why the last change did not happen. */
  note: string;
  /** That change is kept on the computer and can be tried again. */
  again: boolean;
}

export interface Comic {
  id: string;
  /** The cat it stars. */
  pet: string;
  /** refused: the agent will not make one of this moment, and `say` says so. */
  state: "thinking" | "ready" | "refused" | "broke";
  say: string;
  /** The endings thought of and crossed out. */
  crossed: string[];
  /** What was left out of the drawing because it is private. */
  left: string[];
  takes: ComicTake[];
  /** Another ending can be asked for. */
  more: boolean;
}

export type ComicTimelineItem = { type: "comic"; id: string; timestamp?: string; comic: Comic };

export const COMIC_SOURCE = "comic";

const text = (value: unknown): string => (typeof value === "string" ? value : "");
const texts = (value: unknown): string[] => (Array.isArray(value) ? value.filter((v): v is string => typeof v === "string") : []);

function takeOf(value: unknown): ComicTake | null {
  const raw = (value ?? {}) as Record<string, unknown>;
  const state = text(raw.state);
  if (state !== "thinking" && state !== "drawing" && state !== "ready" && state !== "broke") return null;
  if (state === "ready" && !text(raw.picture)) return null;
  return {
    state, title: text(raw.title), captions: texts(raw.captions), picture: text(raw.picture), marked: text(raw.marked) || text(raw.picture),
    say: text(raw.say), asked: text(raw.asked), undo: raw.undo === true, note: text(raw.note), again: raw.again === true,
  };
}

/** The comic an event carries; null for one this app cannot read (it is then a plain status line). */
export function comicOf(json: string | undefined): Comic | null {
  let raw: Record<string, unknown>;
  try {
    raw = JSON.parse(json ?? "") as Record<string, unknown>;
  } catch {
    return null;
  }
  const state = text(raw?.state);
  if (!raw || !text(raw.id) || (state !== "thinking" && state !== "ready" && state !== "refused" && state !== "broke")) return null;
  const takes = (Array.isArray(raw.takes) ? raw.takes : []).map(takeOf);
  if (takes.some((take) => take === null) || (state === "ready" && takes.length === 0)) return null;
  return { id: text(raw.id), pet: text(raw.pet), state, say: text(raw.say), crossed: texts(raw.crossed), left: texts(raw.left), takes: takes as ComicTake[], more: raw.more === true };
}

export function comicTimelineItem(event: CodexConversationEvent): ComicTimelineItem | null {
  if (event.kind !== "status" || event.source !== COMIC_SOURCE) return null;
  const comic = comicOf(event.comic_json);
  return comic && { type: "comic", id: event.id || `comic:${event.seq}`, timestamp: event.timestamp, comic };
}

/** A take in words, for a screen reader and as a shared picture's alt. */
export function comicAlt(take: Pick<ComicTake, "title" | "captions">): string {
  return ["Comic", take.title, ...take.captions].filter(Boolean).join(". ");
}

/** The pages of its row: every ending, then, while comics are on (`live`), an empty one that draws another when the person goes there. */
export function comicPages(comic: Comic, live = true): number {
  return Math.max(1, comic.takes.length + (live && comicAsksMore(comic) ? 1 : 0));
}

/** The empty page is there once the last ending settled. */
export function comicAsksMore(comic: Comic): boolean {
  const last = comic.takes[comic.takes.length - 1];
  return comic.more && last !== undefined && (last.state === "ready" || last.state === "broke");
}
