import { cleanup, computed, effect, keyboardFrame, platform, signal, Text, untracked, View, type JSX, type ViewRef } from "nsh";
import { Button, Input } from "nsh/base";
import { answerAsk, ASK_DONE, askAt, askBlocks, askOrdinal, dismissAsk, parseAsk, questionParts, questionTitle, recommendedFirst, saysMoreThanAsks, type BrainAsk } from "../../core/timeline/asks";
import { KINDS } from "../../core/phone/data";
import { cardWaitWords } from "../../core/timeline/cardWait";
import { choiceList, ChoiceMark, ChoiceRow } from "../kit/ChoiceRow";
import { density, requestCardSize, threadType } from "../kit/density";
import { Icon } from "../kit/Icon";
import { animateLayout } from "../kit/moves";
import { PRESS, PRESSED } from "../kit/press";
import { BusyLabel, delayed, linkState } from "../kit/wait";
import { openPhoneKind, phoneDataHere, phoneKindHere } from "../phone/data";
import { connection, current, currentTransport } from "../session";
import { haptic } from "../shell/haptics";
import { askDraft } from "./askDraft";
import { LinkedText, type TextLinks } from "./LinkedText";
import { holdsText } from "../shell/held";

/** What Brain's thread gives the asks in a reply. */
export interface AskHost {
  /** The asks the computer keeps (`brain_snapshot.asks`). */
  asks: () => readonly BrainAsk[];
  /** The title of the Work an ask belongs to, and its page. */
  workTitle?: (workId: string) => string;
  onWork?: (workId: string) => void;
  /** What a path or an address in a question opens. */
  links: TextLinks;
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

/** An open ask's card on screen, for the thread to go to it and mark it ("Show in chat"). */
export interface AskViews {
  place: (askId: string, node: ViewRef) => void;
  /** The ask the person was just brought to: its card is marked. */
  marked: () => string;
}

/**
 * What Brain asks, where it asks it (core/timeline/asks.ts): the question with its answers as rows, or something to do
 * with Done, and the person's own words under Other. A press is the answer, sent to Brain as the person's message.
 * Settled, whoever settled it, the card is one quiet line: the question over the answer. Its row in Needs you opens to
 * the same question (`QuestionBody`), and an answer in either closes both.
 */
export function AskCard(props: { code: string; reply: AskReply; host: AskHost; views?: AskViews }) {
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
    // Until the computer says it is answered; from then on its word, which the person may change.
    if (said() !== null && found?.ask.state !== "answered") return { kind: "line", mark: said() ? "done" : "passed", question, answer: said() || "Not needed" };
    if (!found) return props.reply.fresh() ? { kind: "card" } : { kind: "line", mark: "later", question, answer: "" };
    if (found.ask.state === "open") return found.newest ? { kind: "card", ask: found.ask } : { kind: "line", mark: "later", question, answer: "" };
    if (found.ask.state === "dismissed") return { kind: "line", mark: "passed", question, answer: "Not needed" };
    return { kind: "line", mark: "done", question, answer: found.ask.answer || "Settled" };
  });
  const line = () => { const now = shown(); return now.kind === "line" ? now : undefined; };
  return (
    <If when={shown().kind !== "none"}>
      <View class="py-1.5">
        <If when={line()} else={<OpenAsk block={block} ask={() => kept()?.ask} host={props.host} views={props.views} onSaid={(answer) => { animateLayout(); said.set(answer); }} />}>
          {(settled) => <AskLine line={settled} />}
        </If>
      </View>
    </If>
  );
}

/** A question that is over: a mark, the question soft, the answer in ink. */
export function AskLine(props: { line: () => { mark: "done" | "passed" | "later"; question: string; answer: string } }) {
  const type = threadType();
  const line = props.line;
  const phone = density() === "phone";
  return (
    <View testID="ask-line" class="flex-row items-start gap-2.5 py-1">
      <View class="pt-0.5"><Icon name={line().mark === "done" ? (phone ? "check-circle-fill" : "check-circle") : line().mark === "passed" ? "remove-circle" : "arrow-down"} size={phone ? 20 : 18} tone="soft" /></View>
      <View class="min-w-0 flex-1">
        <If when={line().question}><Text class={`${line().answer ? type.time : type.line} text-muted-foreground line-clamp-2`}>{questionTitle(line().question)}</Text></If>
        <If when={line().answer}><Text class={`${type.line} font-semibold text-foreground`}>{line().answer}</Text></If>
      </View>
    </View>
  );
}

function OpenAsk(props: { block: () => ReturnType<typeof parseAsk>; ask: () => BrainAsk | undefined; host: AskHost; views?: AskViews; onSaid: (answer: string) => void }) {
  const S = requestCardSize();
  // The computer's words once it keeps the ask (an ask asked again may have changed); until then the block's.
  const words = (): Question => {
    const ask = props.ask();
    return ask ? askQuestion(ask) : { id: "", ...props.block() };
  };
  const work = () => { const id = props.ask()?.work_id; return id ? { id, title: props.host.workTitle?.(id) ?? "" } : undefined; };
  let node: ViewRef | null = null;
  const place = () => { const id = props.ask()?.id; if (id && node) props.views?.place(id, node); };
  effect(place);
  const marked = () => Boolean(props.ask()) && props.views?.marked() === props.ask()!.id;
  return (
    <View testID="ask-card" ref={(ref) => { node = ref; untracked(place); }} class={S.card}>
      <QuestionBody question={words} links={props.host.links} answer={(transport, id, text) => answerAsk(transport, id, text)} dismiss={dismissAsk} onSaid={props.onSaid}
        head={() => <If when={work()?.title}><QuestionSource name={() => work()!.title} onOpen={props.host.onWork ? () => props.host.onWork!(untracked(work)!.id) : undefined} /></If>} />
      {/* Brought here from Needs you: a ring in ink round the card, over its rows, until the person moves on (chat/Timeline.tsx). */}
      <If when={marked()}><View testID="ask-marked" class="absolute inset-0 rounded-(--radius-group) border-2 border-foreground" style={{ pointerEvents: "none" }} /></If>
    </View>
  );
}

/** Whose question it is, over it: the Work's name (its page is a tap away) or Brain. */
export function QuestionSource(props: { name: () => string; onOpen?: () => void }) {
  return (
    <Button style={PRESS} activeStyle={PRESSED} testID="ask-work" accessibilityLabel={props.onOpen ? `Open ${props.name()}` : props.name()} disabled={!props.onOpen} onPress={() => props.onOpen?.()}
      hitSlop={{ top: 10, bottom: 6 }} class="min-w-0 shrink flex-row items-center gap-1 self-start active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">
      <Text class="shrink text-caption text-muted-foreground line-clamp-1">{props.name()}</Text>
      <If when={props.onOpen}><Icon name="chevron-right" size={14} tone="faint" /></If>
    </Button>
  );
}

/** A question the person can answer, wherever it shows. */
export interface Question {
  /** Its id with the computer; "" until the computer keeps it, and it cannot be answered. */
  id: string;
  question: string;
  choices: readonly string[];
  recommended?: string;
  /** Something only the person can do: Done is its answer. */
  todo: boolean;
  /** A kind of phone data to connect: its button opens it on the phone, and the computer answers once it is connected. */
  connect?: string;
}

export const askQuestion = (ask: BrainAsk): Question => ({ id: ask.id, question: ask.question, choices: ask.choices ?? [], recommended: ask.recommended, todo: Boolean(ask.todo), ...(ask.connect && Object.hasOwn(KINDS, ask.connect) ? { connect: ask.connect } : {}) });

/** The button of a kind that is off: on this phone it opens the kind, where the person connects it; elsewhere it says where. */
function ConnectKind(props: { kind: string; class: string; label: string }) {
  const name = () => KINDS[props.kind]?.name ?? "";
  return (
    <If when={phoneKindHere(props.kind)} else={<If when={phoneDataHere() !== null}><Text testID="ask-connect-elsewhere" class="text-sub text-muted-foreground">{platform.os === "android" ? "Not on this phone" : `Open Mewla on your Android phone to connect ${name()}`}</Text></If>}>
      <Button style={PRESS} activeStyle={PRESSED} testID="ask-connect" onPress={() => openPhoneKind(props.kind)}
        class={`${props.class} items-center justify-center bg-primary px-4 active:opacity-70 hover:opacity-90 focus-visible:ring-2 focus-visible:ring-ring`}>
        <Text class={`${props.label} font-semibold text-primary-foreground`}>{`Connect ${name()}`}</Text>
      </Button>
    </If>
  );
}

/** Its lines stay lines: in Markdown a line break alone joins two. A dot keeps to its line: before a long address Android left it alone on one. */
const broken = (text: string) => text.replace(/^([·•])\s+/gm, "$1\u00a0").replace(/\n/g, "  \n");

type Send = NonNullable<ReturnType<typeof currentTransport>>;

/**
 * The question and its answers: one component for the card in Chat and the row in Needs you. The question whole (its
 * lines, its links, selectable), the answers as rows with Brain's pick first, or Done, then the person's own words. What
 * they typed is theirs until an answer went through (`askDraft`).
 */
export function QuestionBody(props: {
  question: () => Question;
  links: TextLinks;
  /** Two short choices in Work. Pressing the full question opens the card. */
  quick?: { source: () => string; expand: () => void };
  /** Over the question: whose it is. */
  head?: () => JSX.Element;
  answer: (transport: Send, id: string, text: string) => Promise<void>;
  /** Takes it off the person's list; none for a question that cannot be set aside. */
  dismiss?: (transport: Send, id: string) => Promise<void>;
  /** The answer went through; "" when it was not needed. */
  onSaid: (answer: string) => void;
  /** The quiet way to where it was asked. */
  onShow?: () => void;
}) {
  const S = requestCardSize();
  const type = threadType();
  const list = choiceList();
  const q = props.question;
  const parts = computed(() => questionParts(q().question));
  const choices = () => recommendedFirst(q().choices, q().recommended);
  const sending = signal("");
  const failure = signal("");
  const own = computed(() => (q().id ? askDraft(q().id) : null));
  const typed = () => own()?.text() ?? null;
  holdsText(() => typed() ?? "");
  // Nothing to press but their own words: the field is there at once.
  const fieldOnly = () => !q().todo && choices().length === 0;
  // The keyboard comes for the field the person opened, not for one that kept their words.
  let opened = false;
  const ready = () => Boolean(q().id) && connection() === "connected";
  const ringFor = (() => {
    const on = delayed(() => Boolean(sending()));
    return () => (on() ? sending() : "");
  })();
  const act = async (key: string, run: (transport: Send, id: string) => Promise<void>, answer: string) => {
    const transport = untracked(currentTransport);
    const id = untracked(q).id;
    if (!transport || !id || untracked(sending)) return;
    const draft = untracked(own);
    const owner = untracked(current)?.id;
    sending.set(key);
    failure.set("");
    try {
      await run(transport, id);
      if (owner !== untracked(current)?.id) return;
      haptic.impact("light");
      draft?.set(null);
      props.onSaid(answer);
    } catch (error) {
      failure.set(error instanceof Error && error.message ? error.message : "Couldn't send. Try again.");
    } finally {
      sending.set("");
    }
  };
  const answer = (key: string, text: string) => void act(key, (transport, id) => props.answer(transport, id, text), text);
  const sendOther = () => { const text = (untracked(typed) ?? "").trim(); if (text) answer("other", text); };
  const dead = () => Boolean(sending()) || !ready();
  // The field stays over the keyboard: where the question scrolls, it is brought into what the keyboard leaves.
  let field: ViewRef | null = null;
  const focused = signal(false);
  effect(() => {
    if (!focused() || keyboardFrame().height <= 0) return;
    const timer = setTimeout(() => field?.reveal({ vertical: "nearest" }), 50);
    cleanup(() => clearTimeout(timer));
  });
  const note = () => failure() || (connection() === "connected" ? "" : cardWaitWords(linkState(), current()?.name));
  if (props.quick) {
    const quick = props.quick;
    return (
      <View testID="tray-quick" class="px-3 pb-3">
        <Button style={PRESS} activeStyle={PRESSED} testID="tray-request" accessibilityLabel={`${q().question}, ${quick.source()}`} disabled={Boolean(sending())}
          onPress={quick.expand} class="min-h-[50px] flex-row items-center gap-3 px-1 py-2 active:opacity-70 focus-visible:ring-2 focus-visible:ring-ring">
          <Icon name="document" size={20} tone="seal" />
          <Text testID="tray-request-title" class="min-w-0 flex-1 text-body font-semibold">{q().question}</Text>
          <Icon name="chevron-right" size={16} tone="faint" />
        </Button>
        <View class="flex-row gap-2">
          <Each of={choices()} key={(choice) => choice}>{(choice, index) => (
            <Button style={PRESS} activeStyle={PRESSED} testID={`tray-choice-${index()}`} disabled={dead()}
              onPress={() => answer(untracked(choice), untracked(choice))}
              class="min-h-[44px] min-w-0 flex-1 items-center justify-center rounded-(--radius-control) bg-sheet px-2 py-2 active:opacity-70 disabled:opacity-50 focus-visible:ring-2 focus-visible:ring-ring">
              <BusyLabel busy={sending() === choice()} label={choice()} tone="ink">
                <Text class="text-center text-sub font-semibold">{choice()}</Text>
              </BusyLabel>
              <If when={choice() === q().recommended}><Text class="text-caption text-muted-foreground">Brain's pick</Text></If>
            </Button>
          )}</Each>
        </View>
        <If when={note()}><Text class="mt-1 text-sub text-muted-foreground">{note()}</Text></If>
      </View>
    );
  }
  return (
    <>
      <View class="gap-1">
        {props.head?.()}
        <View class="flex-row items-start gap-2">
          <View class="h-6 justify-center"><View class="size-2 rounded-full bg-seal" /></View>
          <View class="min-w-0 flex-1 gap-1">
            <LinkedText testID="ask-question" text={broken(parts().lead)} links={props.links} class={`${type.question} font-semibold`} />
            <If when={parts().rest}><LinkedText testID="ask-question-rest" text={broken(parts().rest)} links={props.links} class={type.question} /></If>
          </View>
        </View>
      </View>
      <If when={q().connect}>{(kind) => <ConnectKind kind={kind()} class={S.button} label={S.label} />}</If>
      <If when={q().todo && !q().connect}>
        <Button style={PRESS} activeStyle={PRESSED} testID="ask-done" disabled={dead()} onPress={() => answer("done", ASK_DONE)}
          class={`${S.button} items-center justify-center bg-primary px-4 active:opacity-70 ${sending() === "done" ? "" : "disabled:opacity-40"} hover:opacity-90 focus-visible:ring-2 focus-visible:ring-ring`}>
          <BusyLabel busy={sending() === "done"} label={ASK_DONE} tone="canvas" testID="ask-ring"><Text class={`${S.label} font-semibold text-primary-foreground`}>{ASK_DONE}</Text></BusyLabel>
        </Button>
      </If>
      <If when={!q().connect}><View class="-mx-4">
        <Each of={choices()} key={(choice) => choice}>{(choice, index) => (
          <ChoiceRow list={list} testID={`ask-choice-${index()}`} disabled={dead()} busy={sending() === choice()} onPress={() => answer(untracked(choice), untracked(choice))} class={S.option}>
            <View class="min-w-0 flex-1 flex-row items-start gap-2">
              <Text class={`min-w-0 flex-1 ${type.question}`}>{choice()}</Text>
              <If when={choice() === q().recommended}><View class="pt-[3px]"><Text testID="option-pick" class="text-caption text-muted-foreground">Brain's pick</Text></View></If>
            </View>
            <ChoiceMark busy={ringFor() === choice()} pick={choice() === q().recommended} label={choice()} />
          </ChoiceRow>
        )}</Each>
        <If when={typed() !== null || fieldOnly()} else={<ChoiceRow list={list} testID="ask-other-open" disabled={dead()} onPress={() => { opened = true; untracked(own)?.set(""); }} class={S.option}>
            <Text class={`${type.question} text-muted-foreground`}>Other…</Text>
          </ChoiceRow>}>
          <View ref={(ref) => (field = ref)} class="flex-row items-end gap-2 border-t border-border px-4 py-2">
            <Input testID="ask-other" multiline value={typed() ?? ""} placeholder="Your answer" autoFocus={opened} submitBehavior={platform.os === "ios" || platform.os === "android" ? undefined : "submit"}
              onChange={({ value }) => untracked(own)?.set(value)} onSubmit={sendOther} onFocus={() => focused.set(true)} onBlur={() => focused.set(false)}
              class={`${S.field} max-h-[128px] flex-1 rounded-(--radius-control) bg-muted px-3 py-2.5`} />
            <Button style={PRESS} activeStyle={PRESSED} testID="ask-other-send" disabled={dead() || !(typed() ?? "").trim()} onPress={sendOther}
              class={`${S.button} items-center justify-center bg-primary px-4 active:opacity-70 ${sending() === "other" ? "" : "disabled:opacity-40"} hover:opacity-90 focus-visible:ring-2 focus-visible:ring-ring`}>
              <BusyLabel busy={sending() === "other"} label="Send" tone="canvas" testID="ask-ring"><Text class={`${S.label} font-semibold text-primary-foreground`}>Send</Text></BusyLabel>
            </Button>
          </View>
        </If>
      </View></If>
      <If when={note()}><Text testID="ask-note" class={`text-sub ${failure() ? "" : "text-muted-foreground"}`}>{note()}</Text></If>
      <If when={props.onShow || props.dismiss}><View class="flex-row items-center justify-between gap-2">
          <If when={props.onShow} else={<View />}><Button style={PRESS} activeStyle={PRESSED} testID="ask-show" onPress={() => props.onShow?.()} class={`${S.later} -ml-2 items-center justify-center px-2 active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring`}>
              <Text class={`${S.laterText} text-muted-foreground`}>Show in chat</Text>
            </Button></If>
          {/* It leaves Needs you for good; Brain does not ask it again. */}
          <If when={props.dismiss}><Button style={PRESS} activeStyle={PRESSED} testID="ask-dismiss" disabled={dead()} onPress={() => void act("dismiss", props.dismiss!, "")} class={`${S.later} -mr-2 items-center justify-center px-2 active:opacity-70 disabled:opacity-40 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring`}>
              <Text class={`${S.laterText} text-muted-foreground`}>Not needed</Text>
            </Button></If>
        </View></If>
    </>
  );
}
