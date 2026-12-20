import { colorScheme, computed, effect, signal, Text, untracked, View, type JSX } from "nsh";
import { cardBlockClosed, cardErrorMessage, cardId, cardTitle, type CardAnswer, type CardThread } from "../../../core/genui/card";
import type { BuiltCard } from "../../../core/genui/api";
import { Shimmer } from "../../kit/Shimmer";
import { GenuiCardView } from "./contract";
import { builtCard, cardHeights, cardsOn, cardsRunHere, cardStopped, keepCardState, keepCardStopped, readCardState } from "./state";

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
}

// Errors this run reported: a card whose report the thread does not show yet is not reported twice.
const reportedHere = new Set<string>();

/**
 * An agent's card (core/genui/card.ts): built by the computer, run in an engine of its own (contract.ts), drawn in the
 * reply as a card of the thread's. While its block streams, its title shimmers where it will be; a card that does not
 * build or throws shows its title and that its error went to the agent, never its code. With cards off on this
 * computer, its block shows as code (`asCode`).
 */
export function CardBlock(props: { code: string; streaming: () => boolean; host: CardHost; asCode: (code: string) => JSX.Element }) {
  const source = props.code.trim();
  const id = cardId(source);
  const title = cardTitle(source);
  const closed = computed(() => !props.streaming() || cardBlockClosed(props.host.text(), props.code));
  const card = signal<BuiltCard | null>(null);
  const kept = signal<Record<string, unknown> | null>(null);
  // Whether a browser had to stop this card before (cardStopped); null until read: the card does not start till then.
  const stopped = signal<boolean | null>(null);
  const failure = signal<{ kind: "compile" | "refused" | "runtime"; message: string; host?: boolean } | null>(null);
  const ready = signal(false);
  const height = signal(cardHeights.get(id) ?? 0);
  let asked = false;
  effect(() => {
    if (!cardsOn() || cardsRunHere() !== true || !closed() || asked) return;
    asked = true;
    untracked(() => {
      void cardStopped(id).then((was) => {
        stopped.set(was);
        if (was) failure.set({ kind: "runtime", message: "the card stopped responding", host: true });
      });
      void builtCard(source)
        .then((built) => {
          card.set(built);
          if (!built.ok) failure.set({ kind: built.kind, message: built.error });
        })
        .catch(() => failure.set({ kind: "compile", message: "" }));
      void readCardState(id).then((state) => kept.set(state));
    });
  });
  // A failure reaches the agent once, from the newest reply, while the person is in the thread that can send.
  effect(() => {
    const failed = failure();
    if (!failed || !failed.message || failed.host || !props.host.report || !props.host.newest()) return;
    if (props.host.thread().reported.has(id) || reportedHere.has(id)) return;
    reportedHere.add(id);
    untracked(() => props.host.report?.(cardErrorMessage({ card: id, title, kind: failed.kind, message: failed.message })));
  });
  const answered = computed(() => {
    const answer = props.host.thread().answers.get(id);
    return answer ? { label: answer.label, context: answer.context } : null;
  });
  const bundle = () => {
    const built = card();
    return built?.ok && kept() && stopped() === false && !failure() ? built.bundle : "";
  };
  const name = title || "Card";
  return (
    <If when={cardsOn()} else={props.asCode(props.code)}>
      <View testID="genui-card" class="my-1 overflow-hidden rounded-2xl bg-card" role="group">
        <If when={cardsRunHere() === false}>
          <View testID="genui-card-elsewhere" class="gap-1 p-4">
            <Text class="text-sub font-semibold text-foreground">{name}</Text>
            <Text class="text-caption text-muted-foreground">Open in the Mewla app to use</Text>
          </View>
        </If>
        <If when={cardsRunHere() === true}>
          <If when={failure()} else={
            <>
              <If when={!ready()}>
                <View testID="genui-card-waiting" class="gap-2 p-4" style={{ minHeight: Math.max(64, height()) }}>
                  <Shimmer text={() => title || "Building a card…"} class="text-sub font-semibold" />
                </View>
              </If>
              <If when={bundle()}>
                <GenuiCardView testID="genui-card-view" source={bundle()} scheme={colorScheme() === "dark" ? "dark" : "light"}
                  params={{ state: kept() ?? {}, answered: untracked(answered) }} answered={answered()}
                  style={{ alignSelf: "stretch", minHeight: 1, opacity: ready() ? 1 : 0, position: ready() ? "relative" : "absolute", left: 0, right: 0 }}
                  onReady={() => ready.set(true)}
                  onSize={(e) => {
                    cardHeights.set(id, e.height);
                    height.set(e.height);
                    ready.set(true);
                  }}
                  onState={(e) => keepCardState(id, e.state)}
                  onSend={(e) => props.host.send?.({ card: id, label: String(e.label ?? "").slice(0, 200) || "Done", context: e.context && typeof e.context === "object" ? e.context : {} })}
                  onError={(e) => {
                  if (e.stopped === true) keepCardStopped(id);
                  failure.set({ kind: "runtime", message: e.message, host: e.host === true });
                }} />
              </If>
            </>
          }>
            <View testID="genui-card-failed" class="gap-1 p-4">
              <Text class="text-sub font-semibold text-foreground">{name}</Text>
              <Text class="text-caption text-muted-foreground">{props.host.report && props.host.newest() && !failure()?.host ? "Couldn't show this card · its error went to the agent" : "Couldn't show this card"}</Text>
            </View>
          </If>
        </If>
      </View>
    </If>
  );
}
