import { computed, signal, Text, untracked, View } from "nsh";
import { Button, Input } from "nsh/base";
import { answerAsk, ASK_DONE, askAt, askBlocks, askOrdinal, dismissAsk, parseAsk, saysMoreThanAsks, type BrainAsk } from "../../core/timeline/asks";
import { cardWaitWords } from "../../core/timeline/cardWait";
import { choiceList, ChoiceMark, ChoiceRow } from "../kit/ChoiceRow";
import { density, requestCardSize, threadType } from "../kit/density";
import { Icon } from "../kit/Icon";
import { animateLayout } from "../kit/moves";
import { PRESS, PRESSED } from "../kit/press";
import { BusyLabel, delayed, linkState } from "../kit/wait";
import { connection, current, currentTransport } from "../session";
import { haptic } from "../shell/haptics";
import { SELECTION } from "./TimelineRows";

/** What Brain's thread gives the asks in a reply. */
export interface AskHost {
  /** The asks the computer keeps (`brain_snapshot.asks`). */
  asks: () => readonly BrainAsk[];
  /** The title of the Work an ask belongs to, and its page. */
  workTitle?: (workId: string) => string;
  onWork?: (workId: string) => void;
}

/** The reply an ask block is in: its whole text and the computer's id of it. */
export interface AskReply {
  text: () => string;
  messageId: () => string;
  /** Still arriving, or so new that the computer may not have read its asks yet. */
  fresh: () => boolean;
}

type Shown =
  | { kind: "card"; ask?: BrainAsk }
  /** Brain closing what the person's own press had closed: the card's line and their message say it already. */
  | { kind: "none" }
  /** How it ended, or that a later reply asks it again. */
  | { kind: "line"; mark: "done" | "passed" | "later"; question: string; answer: string };

/**
 * What Brain asks, where it asks it (core/timeline/asks.ts): the question with its answers as rows, or something to do
 * with Done. A press is the answer, sent to Brain as the person's message. Settled, whoever settled it, the card is one
 * quiet line: the question over the answer. The person's own words go in the message box, or in Other.
 */
export function AskCard(props: { code: string; reply: AskReply; host: AskHost }) {
  const at = untracked(() => askOrdinal(props.reply.text(), props.code));
  const block = computed(() => {
    const source = at >= 0 ? askBlocks(props.reply.text())[at] : undefined;
    return parseAsk(source?.info ?? "", source?.source ?? props.code);
  });
  const kept = computed(() => askAt(props.host.asks(), props.reply.messageId(), at));
  // Answered here a moment ago: its line shows before the computer's next snapshot says so.
  const said = signal<string | null>(null);
  const shown = computed((): Shown => {
    const words = block();
    const found = kept();
    if (words.settled && found?.ask.state === "answered" && saysMoreThanAsks(props.reply.text())) return { kind: "none" };
    if (words.settled) return { kind: "line", mark: "done", question: found?.ask.question ?? "", answer: words.answer || found?.ask.answer || "Settled" };
    const question = found?.newest ? found.ask.question : words.question;
    if (said() !== null) return { kind: "line", mark: said() ? "done" : "passed", question, answer: said() || "Not needed" };
    if (!found) return props.reply.fresh() ? { kind: "card" } : { kind: "line", mark: "later", question, answer: "" };
    if (found.ask.state === "open") return found.newest ? { kind: "card", ask: found.ask } : { kind: "line", mark: "later", question, answer: "" };
    if (found.ask.state === "dismissed") return { kind: "line", mark: "passed", question, answer: "Not needed" };
    return { kind: "line", mark: "done", question, answer: found.ask.answer || "Settled" };
  });
  const line = () => { const now = shown(); return now.kind === "line" ? now : undefined; };
  return (
    <If when={shown().kind !== "none"}>
      <View class="py-1.5">
        <If when={line()} else={<OpenAsk block={block} ask={() => kept()?.ask} host={props.host} onSaid={(answer) => { animateLayout(); said.set(answer); }} />}>
          {(settled) => <AskLine line={settled} />}
        </If>
      </View>
    </If>
  );
}

function AskLine(props: { line: () => Extract<Shown, { kind: "line" }> }) {
  const type = threadType();
  const line = props.line;
  const phone = density() === "phone";
  return (
    <View testID="ask-line" class="flex-row items-start gap-2.5 py-1">
      <View class="pt-0.5"><Icon name={line().mark === "done" ? (phone ? "check-circle-fill" : "check-circle") : line().mark === "passed" ? "remove-circle" : "arrow-down"} size={phone ? 20 : 18} tone="soft" /></View>
      <View class="min-w-0 flex-1">
        <If when={line().question}><Text class={`${line().answer ? type.time : type.line} text-muted-foreground line-clamp-2`}>{line().question}</Text></If>
        <If when={line().answer}><Text class={`${type.line} font-semibold text-foreground`}>{line().answer}</Text></If>
      </View>
    </View>
  );
}

function OpenAsk(props: { block: () => ReturnType<typeof parseAsk>; ask: () => BrainAsk | undefined; host: AskHost; onSaid: (answer: string) => void }) {
  const S = requestCardSize();
  const type = threadType();
  const list = choiceList();
  // The computer's words once it keeps the ask (an ask asked again may have changed); until then the block's.
  const question = () => props.ask()?.question || props.block().question;
  const choices = () => (props.ask() ? props.ask()!.choices ?? [] : props.block().choices);
  const recommended = () => (props.ask() ? props.ask()!.recommended : props.block().recommended);
  const todo = () => (props.ask() ? Boolean(props.ask()!.todo) : props.block().todo);
  const work = () => { const id = props.ask()?.work_id; return id ? { id, title: props.host.workTitle?.(id) ?? "" } : undefined; };
  const sending = signal("");
  const failure = signal("");
  const other = signal<string | null>(null);
  const ready = () => Boolean(props.ask()) && connection() === "connected";
  const ringFor = (() => {
    const on = delayed(() => Boolean(sending()));
    return () => (on() ? sending() : "");
  })();
  const act = async (key: string, run: (transport: NonNullable<ReturnType<typeof currentTransport>>, id: string) => Promise<void>, answer: string) => {
    const transport = untracked(currentTransport);
    const ask = untracked(props.ask);
    if (!transport || !ask || untracked(sending)) return;
    sending.set(key);
    failure.set("");
    try {
      await run(transport, ask.id);
      haptic.impact("light");
      props.onSaid(answer);
    } catch (error) {
      failure.set(error instanceof Error && error.message ? error.message : "Couldn't send. Try again.");
    } finally {
      sending.set("");
    }
  };
  const answer = (key: string, text: string) => void act(key, (transport, id) => answerAsk(transport, id, text), text);
  const dismiss = () => void act("dismiss", dismissAsk, "");
  const sendOther = () => { const text = (untracked(other) ?? "").trim(); if (text) answer("other", text); };
  const dead = () => Boolean(sending()) || !ready();
  return (
    <View testID="ask-card" class={S.card}>
      <View class="gap-1">
        <If when={work()?.title}><Button style={PRESS} activeStyle={PRESSED} testID="ask-work" accessibilityLabel={`Open ${work()?.title}`} disabled={!props.host.onWork} onPress={() => props.host.onWork?.(untracked(work)!.id)}
            hitSlop={{ top: 10, bottom: 6 }} class="flex-row items-center gap-1 self-start active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">
            <Text class="shrink text-caption text-muted-foreground line-clamp-1">{work()?.title}</Text>
            <Icon name="chevron-right" size={14} tone="faint" />
          </Button></If>
        <View class="flex-row items-start gap-2">
          <View class="h-6 justify-center"><View class="size-2 rounded-full bg-seal" /></View>
          <View selectable class="min-w-0 flex-1"><Text testID="ask-question" class={`${type.question} font-semibold ${SELECTION}`}>{question()}</Text></View>
        </View>
      </View>
      <If when={!todo()} else={
        <Button style={PRESS} activeStyle={PRESSED} testID="ask-done" disabled={dead()} onPress={() => answer("done", ASK_DONE)}
          class={`${S.button} items-center justify-center bg-primary px-4 active:opacity-70 ${sending() === "done" ? "" : "disabled:opacity-40"} hover:opacity-90 focus-visible:ring-2 focus-visible:ring-ring`}>
          <BusyLabel busy={sending() === "done"} label={ASK_DONE} tone="canvas" testID="ask-ring"><Text class={`${S.label} font-semibold text-primary-foreground`}>{ASK_DONE}</Text></BusyLabel>
        </Button>
      }>
        <View class="-mx-4">
          <Each of={choices()} key={(choice) => choice}>{(choice, index) => (
            <ChoiceRow list={list} testID={`ask-choice-${index()}`} disabled={dead()} busy={sending() === choice()} onPress={() => answer(untracked(choice), untracked(choice))} class={S.option}>
              <View class="min-w-0 flex-1 flex-row items-start gap-2">
                <Text class="min-w-0 flex-1 text-body">{choice()}</Text>
                <If when={choice() === recommended()}><View class="pt-[3px]"><Text testID="option-pick" class="text-caption text-muted-foreground">Brain's pick</Text></View></If>
              </View>
              <ChoiceMark busy={ringFor() === choice()} pick={choice() === recommended()} label={choice()} />
            </ChoiceRow>
          )}</Each>
          <If when={other() !== null} else={<ChoiceRow list={list} testID="ask-other-open" disabled={dead()} onPress={() => other.set("")} class={S.option}>
              <Text class="text-body text-muted-foreground">Other…</Text>
            </ChoiceRow>}>
            <View class="flex-row items-center gap-2 border-t border-border px-4 py-2">
              <Input testID="ask-other" value={other() ?? ""} placeholder="Your answer" autoFocus onChange={({ value }) => other.set(value)} onSubmit={sendOther}
                class={`${S.field} flex-1 rounded-(--radius-control) bg-muted px-3`} />
              <Button style={PRESS} activeStyle={PRESSED} testID="ask-other-send" disabled={dead() || !(other() ?? "").trim()} onPress={sendOther}
                class={`${S.button} items-center justify-center bg-primary px-4 active:opacity-70 ${sending() === "other" ? "" : "disabled:opacity-40"} hover:opacity-90 focus-visible:ring-2 focus-visible:ring-ring`}>
                <BusyLabel busy={sending() === "other"} label="Send" tone="canvas" testID="ask-ring"><Text class={`${S.label} font-semibold text-primary-foreground`}>Send</Text></BusyLabel>
              </Button>
            </View>
          </If>
        </View>
      </If>
      <View class="flex-row items-center justify-between gap-2">
        <Text testID="ask-note" class="min-w-0 flex-1 text-sub text-muted-foreground">{failure() || (connection() === "connected" ? "" : cardWaitWords(linkState(), current()?.name))}</Text>
        {/* It leaves Needs you for good; Brain does not ask it again. */}
        <Button style={PRESS} activeStyle={PRESSED} testID="ask-dismiss" disabled={dead()} onPress={dismiss} class={`${S.later} items-center justify-center px-2 active:opacity-70 disabled:opacity-40 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring`}>
          <Text class={`${S.laterText} text-muted-foreground`}>Not needed</Text>
        </Button>
      </View>
    </View>
  );
}
