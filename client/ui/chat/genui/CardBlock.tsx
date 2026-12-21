import { colorScheme, computed, effect, signal, Text, untracked, View, type JSX } from "nsh";
import { cardBlocks, cardErrorMessage, cardId, cardOrdinal, cardTitle, isCardAnswer, type CardAnswer, type CardThread } from "../../../core/genui/card";
import { Shimmer } from "../../kit/Shimmer";
import { GenuiCardView } from "./contract";
import { askPicture, askVersion, cardSlot, cardsOn, cardsRunHere, cardStopped, keepCardState, keepCardStopped, readCardState } from "./state";

/** What a chat gives the cards in a reply. */
export interface CardHost {
  /** The reply's whole text: a card shows once its block closes, before the reply ends. */
  text: () => string;
  /** What the thread holds of its cards: their presses and reported errors. */
  thread: () => CardThread;
  /** Sends a press to the agent as the person's message; none in a thread that only reads. */
  send?: (answer: CardAnswer) => void;
  /** Tells the agent its card would not show; none in a thread that only reads. */
  report?: (message: string) => void;
  /** Whether this reply is the thread's newest: only its cards report their errors (an old thread never does). */
  newest: () => boolean;
  /** The reply's row, the same from its first streamed words to its final text: with the card's place among the
   * reply's cards, the card's identity while it is being written. */
  slot?: () => string;
}

// Errors this run reported: a card whose report the thread does not show yet is not reported twice.
const reportedHere = new Set<string>();

/**
 * An agent's card (core/genui/card.ts): built by the computer, run in an engine of its own (contract.ts), drawn in the
 * reply. A card written as an answer (Markdown, parts and scripts: daemon/genui answer.go) is drawn as it is written,
 * a version of what came so far a few times a second, in the reply's own flow; the state the person set on one version
 * carries into the next (state.ts `CardSlot`). A module card shows its title shimmering until its block closes, on a
 * card of its own. A card that does not build or throws shows its title and that its error went to the agent, never its
 * code. With cards off on this computer, its block shows as code (`asCode`).
 */
export function CardBlock(props: { code: string; streaming: () => boolean; host: CardHost; asCode: (code: string) => JSX.Element }) {
  const at = untracked(() => cardOrdinal(props.host.text(), props.code));
  const slotKey = `${untracked(() => props.host.slot?.()) ?? ""}#${at >= 0 ? at : cardId(props.code)}`;
  const slot = cardSlot(slotKey);
  // The block as the reply's text has it now (it grows while the agent writes), not only as this row was drawn.
  const block = computed(() => (at >= 0 ? cardBlocks(props.host.text())[at] : undefined) ?? { code: props.code, closed: true });
  const source = computed(() => block().code.trim());
  const closed = computed(() => !props.streaming() || block().closed);
  const answer = computed(() => isCardAnswer(source()));
  const id = computed(() => cardId(source()));
  const title = computed(() => cardTitle(source()));
  // Whether a browser had to stop this card before (cardStopped); null until read: the card does not start till then.
  const stopped = signal<boolean | null>(null);
  const failure = signal<{ kind: "compile" | "refused" | "runtime"; message: string; host?: boolean } | null>(null);
  const known = signal(slot.kept !== null);
  const ready = signal(slot.version() !== null);
  const height = signal(slot.height);
  let checked = false;
  let finished = "";
  effect(() => {
    if (!cardsOn() || cardsRunHere() !== true) return;
    const text = source();
    const whole = closed();
    untracked(() => {
      if (!checked) {
        checked = true;
        void cardStopped(id()).then((was) => {
          stopped.set(was);
          if (was) failure.set({ kind: "runtime", message: "the card stopped responding", host: true });
        });
      }
      if (!whole) {
        // Being written: nothing kept yet; versions of what came so far (answers only: a module builds whole).
        if (slot.kept === null) {
          slot.kept = {};
          known.set(true);
        }
        if (answer()) askVersion(slot, text, true);
        return;
      }
      if (finished === text) return;
      finished = text;
      const start = () =>
        askVersion(slot, text, false, (built) => {
          if (!built.ok) failure.set({ kind: built.kind, message: built.error });
        });
      if (slot.kept === null) {
        void readCardState(id()).then((state) => {
          if (slot.kept === null) slot.kept = state;
          known.set(true);
          start();
        });
      } else {
        // Finished while the person watched it written: what they set on it is this card's from now on.
        keepCardState(id(), slot.kept);
        start();
      }
    });
  });
  // A failure reaches the agent once, from the newest reply, while the person is in the thread that can send.
  effect(() => {
    const failed = failure();
    if (!failed || !failed.message || failed.host || !props.host.report || !props.host.newest()) return;
    const card = id();
    if (props.host.thread().reported.has(card) || reportedHere.has(card)) return;
    reportedHere.add(card);
    untracked(() => props.host.report?.(cardErrorMessage({ card, title: title(), kind: failed.kind, message: failed.message })));
  });
  const answered = computed(() => {
    const given = props.host.thread().answers.get(id());
    return given ? { label: given.label, context: given.context } : null;
  });
  const bundle = () => {
    const version = slot.version();
    return version && known() && stopped() === false && !failure() ? version.bundle : "";
  };
  // What a version starts from: the state the person left on the last one, read when it changes, not as they move.
  const params = computed(() => {
    slot.version();
    return untracked(() => ({ state: { ...(slot.kept ?? {}) }, answered: answered(), images: slot.pictures() }));
  });
  const flowing = () => slot.version()?.answer ?? answer();
  const name = () => title() || "Card";
  return (
    <If when={cardsOn()} else={props.asCode(props.code)}>
      <View testID="genui-card" class={flowing() ? "my-1" : "my-1 overflow-hidden rounded-2xl bg-card"} role="group">
        <If when={cardsRunHere() === false}>
          <View testID="genui-card-elsewhere" class={flowing() ? "gap-1 py-2" : "gap-1 p-4"}>
            <Text class="text-sub font-semibold text-foreground">{name()}</Text>
            <Text class="text-caption text-muted-foreground">Open in the Mewla app to use</Text>
          </View>
        </If>
        <If when={cardsRunHere() === true}>
          <If when={failure()} else={
            <>
              <If when={!ready()}>
                <View testID="genui-card-waiting" class={flowing() ? "gap-2 py-2" : "gap-2 p-4"} style={{ minHeight: Math.max(flowing() ? 28 : 64, height()) }}>
                  <Shimmer text={() => title() || (flowing() ? "Writing…" : "Building a card…")} class="text-sub font-semibold" />
                </View>
              </If>
              <If when={bundle()}>
                <GenuiCardView testID="genui-card-view" scheme={colorScheme() === "dark" ? "dark" : "light"}
                  params={params()} answered={answered()} pictures={slot.pictures()} slot={slotKey} source={bundle()}
                  style={{ alignSelf: "stretch", minHeight: 1, opacity: ready() ? 1 : 0, position: ready() ? "relative" : "absolute", left: 0, right: 0 }}
                  onReady={() => ready.set(true)}
                  onSize={(e) => {
                    slot.height = e.height;
                    height.set(e.height);
                    ready.set(true);
                  }}
                  onState={(e) => {
                    if (!e.state || typeof e.state !== "object") return;
                    slot.kept = e.state;
                    if (closed()) keepCardState(id(), e.state);
                  }}
                  onImage={(e) => typeof e.query === "string" && askPicture(slot, e.query)}
                  onSend={(e) => props.host.send?.({ card: id(), label: String(e.label ?? "").slice(0, 200) || "Done", context: e.context && typeof e.context === "object" ? e.context : {} })}
                  onError={(e) => {
                    // A version written halfway may throw where the finished card would not: only the finished one's error counts.
                    if (!closed() && !e.stopped) return;
                    if (e.stopped === true) keepCardStopped(id());
                    failure.set({ kind: "runtime", message: e.message, host: e.host === true });
                  }} />
              </If>
            </>
          }>
            <View testID="genui-card-failed" class={flowing() ? "gap-1 py-2" : "gap-1 p-4"}>
              <Text class="text-sub font-semibold text-foreground">{name()}</Text>
              <Text class="text-caption text-muted-foreground">{props.host.report && props.host.newest() && !failure()?.host ? "Couldn't show this card · its error went to the agent" : "Couldn't show this card"}</Text>
            </View>
          </If>
        </If>
      </View>
    </If>
  );
}
