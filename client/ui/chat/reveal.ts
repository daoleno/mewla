import { cleanup, effect, signal, untracked } from "nsh";
import { revealCaughtUp, revealedText, startReveal, stepReveal, updateReveal, type Reveal } from "../../core/timeline/reveal";
import { typesOut } from "../../core/timeline/rowId";

// The reveals of replies still typing out, by row id: a reply scrolled away and back (its cell recycled) goes on
// where it was. Gone once a finished reply is all out.
const held = new Map<string, Reveal>();
const MAX_HELD = 32;

const seconds = () => Date.now() / 1000;

/**
 * A reply row's text as it appears: a streaming reply's arriving words let out a few each frame (core/timeline/reveal),
 * a reply seen finished all at once. `streaming` stays true until every word is out, so the final text, which takes the
 * live row's place, is drawn as the same text gaining its finished form only once the typing reaches its end.
 * Only a Claude reply's row (Brain Chat's live text, a `reply:<stream_key>` row) types out; every other agent's
 * streaming reply shows as it comes, as before.
 */
export function createRevealedReply(reply: () => { id: string; body?: string; streaming?: boolean }) {
  const now = signal<{ text: string; streaming: boolean } | null>(null);
  let rowId = "";
  let frame: number | undefined;

  const show = (state: Reveal) => now.set({ text: revealedText(state), streaming: !(state.done && revealCaughtUp(state)) });
  const stop = () => {
    if (frame !== undefined) cancelAnimationFrame(frame);
    frame = undefined;
  };
  const tick = () => {
    frame = undefined;
    const state = held.get(rowId);
    if (!state) return;
    const next = stepReveal(state, seconds());
    held.set(rowId, next);
    if (next !== state) show(next);
    if (!revealCaughtUp(next)) frame = requestAnimationFrame(tick);
    else if (next.done) held.delete(rowId);
  };

  effect(() => {
    const item = reply();
    const id = item.id;
    const body = item.body ?? "";
    const streaming = Boolean(item.streaming);
    untracked(() => {
      if (id !== rowId) {
        stop();
        rowId = id;
      }
      if (!typesOut(id)) {
        now.set(null);
        return;
      }
      let state = held.get(id);
      if (!state && !streaming) {
        now.set(null);
        return;
      }
      state = state ? updateReveal(state, body, seconds(), streaming) : startReveal(body, seconds(), true);
      held.delete(id);
      held.set(id, state);
      if (held.size > MAX_HELD) held.delete(held.keys().next().value!);
      show(state);
      if (state.done && revealCaughtUp(state)) {
        held.delete(id);
        return;
      }
      if (frame === undefined) frame = requestAnimationFrame(tick);
    });
  });
  cleanup(stop);

  return {
    body: () => now()?.text ?? reply().body ?? "",
    streaming: () => now()?.streaming ?? Boolean(reply().streaming),
    /** The row is typing out (or just typed out) through the reveal. */
    paced: () => now() !== null,
  };
}
