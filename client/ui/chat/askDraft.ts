import { signal, Storage, untracked, type Signal } from "nsh";
import { Draft } from "../../core/conversation/draft";
import { current } from "../session";

/**
 * The person's own words for a question, from the moment they start one until it is answered: one for the question
 * wherever it shows (its card in Chat, its row in Needs you), kept on this device, so closing the row, looking at a link
 * in the browser or a failed send loses none of it. `null`: no answer of their own begun.
 */
export interface AskDraft {
  text: Signal<string | null>;
  set: (next: string | null) => void;
}

const drafts = new Map<string, AskDraft>();

export function askDraft(id: string): AskDraft {
  const key = `ask:${untracked(current)?.id ?? ""}:${id}`;
  const held = drafts.get(key);
  if (held) return held;
  const kept = new Draft(Storage, key);
  const text = signal<string | null>(null);
  let touched = false;
  const draft: AskDraft = {
    text,
    set: (next) => {
      touched = true;
      text.set(next);
      kept.save(next ?? "");
    },
  };
  void kept.load().then((saved) => {
    if (saved && !touched) text.set(saved);
  });
  drafts.set(key, draft);
  return draft;
}
