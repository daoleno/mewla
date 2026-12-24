import { cleanup, computed, openUrl, signal, Storage, Text, untracked, View } from "nsh";
import { oneLine } from "../../core/timeline/oneLine";
import { cardWaitWords } from "../../core/timeline/cardWait";
import { animateLayout } from "../kit/moves";
import { SELECTION } from "./TimelineRows";
import type { JSX, Signal, ViewRef } from "nsh";
import { clock } from "../calendar/clock";
import { sealedOfAnswered } from "../../core/timeline/answered";
import { promptBaseKey, type AnsweredTimelineItem } from "../../core/timeline/types";
import { Button, Input } from "nsh/base";
import { Draft } from "../../core/conversation/draft";
import { writeIntoDraft } from "./Composer";
import type { ConversationChoice } from "../../core/conversation/conversation";
import { answerChoice, answerPrompt, decideApproval } from "../../core/conversation/turn";
import { PRESS, PRESSED } from "../kit/press";
import {
  buildChoiceAnswers, choiceDraftAnswerText, choiceQuestionAnswered, choiceReviewStep, emptyChoiceDraft, isAnswerRefusedError, isChoiceGoneError, isPromptGoneError,
  keptChoiceDraft, latestPendingChoice, nextChoiceStep, questionAllowsOther, restoreChoiceDraft, setChoiceOtherText, toggleChoiceOption, toggleChoiceOther,
  unansweredChoiceQuestions,
  type ChoiceAnswer,
} from "../../core/timeline/claudeChoiceModel";
import type { CodexConversationEvent } from "../../core/conversation/conversation";
import type { TrayRequest } from "../../core/tray/model";
import type { TerminalActionPromptOption } from "../../core/session/terminalActionPrompt";
import {
  footSealed, looksLikeCommand, newestRowAt, openCardKey, optionParts, promptParts, requestCardOf, requestCardsOf, sealAction, stackedSourceFits, type RequestCard as Card, type RequestThread, type SealedRequest,
} from "../../core/timeline/requestCards";
import { AgentIcon } from "../icons/AgentIcon";
import { Icon } from "../kit/Icon";
import { brainChoice, brainHost, sealedRequests, sealRequest, tray } from "../tray/state";
import { connection, current, currentTransport, workers } from "../session";
import { BusyLabel, delayed, linkState } from "../kit/wait";
import { LinkedText, type TextLinks } from "./LinkedText";
import { choiceList, ChoiceMark, ChoiceRow } from "../kit/ChoiceRow";
import { haptic } from "../shell/haptics";
import { density, requestCardSize, threadType } from "../kit/density";
import { holdsText } from "../shell/held";

/**
 * A thread's request cards (soft-final SPEC §1.1, §1.2, §11 Request card): the open requests of
 * Brain's thread or of one Session, from the same model as the tray, so a row and its card are one
 * object; a Session's own pending question (its transcript) fills a terminal question's options.
 */
export function threadRequests(thread: RequestThread, events?: () => readonly CodexConversationEvent[] | undefined) {
  return computed(() => {
    const workerId = thread.brain ? "" : thread.workerId;
    const pending = events && workerId ? latestPendingChoice(events()) : null;
    return requestCardsOf({
      requests: tray().needs,
      workers: workers(),
      brainHost: brainHost(),
      brainChoice: brainChoice(),
      transcriptChoice: pending?.call_id ? { workerId, callId: pending.call_id, choice: pending.choice } : null,
    }, thread);
  });
}

/**
 * Requests the person put aside ("Later", SPEC §11 Request card): they leave the thread's foot and its jump count,
 * nothing else. The tray keeps their row and the count still has them; a tray row brings its card back, and so
 * does opening the Session that asks (owner 2026-11-13, shot 11: the card "hangs here blocking me").
 */
const aside = signal<ReadonlySet<string>>(new Set());

export function putRequestAside(key: string): void {
  if (!aside().has(key)) aside.set(new Set([...aside(), key]));
}

export function bringRequestBack(key: string): void {
  if (!aside().has(key)) return;
  const next = new Set(aside());
  next.delete(key);
  aside.set(next);
}

/** Opening a Session brings back what it asks that was put aside. */
export function bringSessionRequestsBack(workerId: string): void {
  const next = [...aside()].filter((key) => key.split(":")[1] !== workerId);
  if (next.length !== aside().size) aside.set(new Set(next));
}

/** The cards a thread's foot shows: its open requests less those put aside. */
export function requestsInView(cards: () => readonly Card[]) {
  return computed(() => cards().filter((card) => !aside().has(card.key)));
}

/**
 * What was just answered that this thread's foot shows as quiet lines: not what the thread holds as its own answered
 * row (kept by the computer), not what Brain answered, and nothing older than the thread's newest row (footSealed).
 */
export function threadSealed(thread: RequestThread, durable?: () => ReadonlySet<string>, newest?: () => number | undefined) {
  return computed(() => footSealed(sealedRequests(), thread, durable?.(), newest?.()));
}

/** The card keys a thread's own answered rows (WIRE §2) seal. */
export function durableAnswered(items: () => readonly { type: string }[]) {
  return computed(() => new Set(items().flatMap((item) => (item.type === "answered" ? (item as AnsweredTimelineItem).keys : []))));
}

/** When a thread's newest row happened: an answer older than it has left the foot for history. */
export function threadNewest(items: () => readonly { timestamp?: string }[]) {
  return computed(() => newestRowAt(items()));
}

/** What the person did with a card, for the thread to say ("That question has already passed."). */
export type RequestNotice = (text: string) => void;

const PASSED = "This request has already passed.";
/** A typed answer whose question closed first: it waits in the message box, never lost (owner 11-24). */
const KEPT = "The question closed. Your answer is in the message box.";

/** A choice card's answers as a message: one line per question, its header (or the question) and the answer. */
export function choiceAnswerMessage(questions: readonly { header?: string; question: string }[], answers: readonly string[]): string {
  const lines = questions.map((question, i) => ({ asked: question.header || question.question, answer: answers[i] ?? "" })).filter((line) => line.answer);
  return lines.length === 1 && questions.length === 1 ? lines[0]!.answer : lines.map((line) => `${line.asked}: ${line.answer}`).join("\n");
}

function sealedOf(card: Card, verb: string, answer: string, mono?: boolean): SealedRequest {
  return { key: card.key, verb, answer, mono, title: card.title, source: card.source, brain: card.inBrain, workerId: card.sourceWorkerId };
}

/** The top line: a red dot and the kind, the source at the right (it opens the Session, or Brain's terminal). */
function TopLine(props: { card: () => Card; onSource?: (card: Card) => void; end?: () => JSX.Element }) {
  const card = props.card;
  return (
    <View class="min-h-[24px] flex-row items-center gap-2">
      <View class="size-2 rounded-full bg-seal" />
      <Text class="flex-1 text-caption font-semibold line-clamp-1">{card().label}</Text>
      <If when={props.onSource && card().sourceWorkerId}><Button style={PRESS} activeStyle={PRESSED} testID="request-source" accessibilityLabel={card().terminal ? "Open Brain's terminal" : `Open ${card().source}`} onPress={() => props.onSource?.(untracked(card))}
          class="-my-2.5 min-h-[44px] max-w-[60%] flex-row items-center gap-1 active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">
          <If when={card().agent && !card().terminal}><AgentIcon kind={card().agent!} flavor={card().flavor ?? "shell"} size={14} /></If>
          <Text class="shrink text-caption text-muted-foreground line-clamp-1">{card().terminal ? "Terminal" : card().source}</Text>
          <Icon name="chevron-right" size={14} tone="faint" />
        </Button></If>
      {props.end?.()}
    </View>
  );
}

/** An option row's words (SPEC §11 Request card, "A row"): the label 17/24 up to two lines, the rest one soft 15/20 line. */
function OptionWords(props: { label: string; description?: string; brainAsks?: boolean }) {
  const parts = () => optionParts(props.label, props.description);
  return (
    <View class="min-w-0 flex-1 gap-0.5">
      {/* The recommendation is a 13 soft tag at the right of the label's first line, not a line of its own. */}
      <View class="flex-row items-start gap-2">
        <Text class="min-w-0 flex-1 text-body line-clamp-2">{parts().label}</Text>
        <If when={parts().recommended}><View class="pt-[3px]"><Text testID="option-pick" class="text-caption text-muted-foreground">{props.brainAsks ? "Brain's pick" : "Recommended"}</Text></View></If>
      </View>
      <If when={parts().detail}><Text class="text-sub text-muted-foreground line-clamp-1">{parts().detail}</Text></If>
    </View>
  );
}

/** A question: one step per question (54 pt rows with a ring), then the review and Submit. Made once per card key. */
function ChoiceBody(props: { links?: TextLinks; card: Card; choice: ConversationChoice; connected: () => boolean; submit: (answers: ChoiceAnswer[]) => Promise<void>; onDone: (answer: string) => void; onGone: (message: string) => void; onOpen: () => void; openLabel: string }) {
  const S = requestCardSize();
  const choice = props.choice;
  const draft = signal(emptyChoiceDraft(choice));
  // What is picked and typed is kept on this device for this card, so a reload or a crash does not lose it (owner
  // 11-24: the card came back empty after a reload); answered or sealed, it is cleared.
  const serverId = untracked(current)?.id;
  // Kept by the question, not its showing: picks survive a daemon restart, which stamps the open question anew.
  const kept = serverId ? new Draft(Storage, `choice:${serverId}:${promptBaseKey(props.card.key)}`) : null;
  void kept?.load().then((saved) => {
    const restored = restoreChoiceDraft(choice, saved);
    if (restored && !keptChoiceDraft(untracked(draft))) draft.set(restored);
  });
  cleanup(() => kept?.flush());
  const setDraft = (next: ReturnType<typeof emptyChoiceDraft>) => {
    draft.set(next);
    kept?.save(keptChoiceDraft(next));
  };
  const list = choiceList();
  const step = signal(0);
  const sending = signal(false);
  const failure = signal("");
  // Refused while still open (the Terminal does not show it as Mewla can read it): the card says so and offers the
  // Session, where it is answered, so nobody is left on a Submit that cannot go through (owner 12-08).
  const refused = signal(false);
  const review = choiceReviewStep(choice);
  const pick = (q: number, o: number) => {
    setDraft(toggleChoiceOption(choice, draft(), q, o));
    if (!choice.questions[q]!.multi_select) step.set(nextChoiceStep(choice, q));
  };
  const submit = async () => {
    const answers = buildChoiceAnswers(choice, draft());
    if (!answers || sending()) return;
    sending.set(true);
    failure.set("");
    refused.set(false);
    try {
      await props.submit(answers);
      kept?.save("");
      haptic.impact("light");
      props.onDone(choice.questions.map((question, i) => choiceDraftAnswerText(question, draft()[i]!)).filter(Boolean).join(" · "));
    } catch (error) {
      if (isChoiceGoneError(error) || isPromptGoneError(error)) {
        kept?.save("");
        return props.onGone(choiceAnswerMessage(choice.questions, choice.questions.map((question, i) => choiceDraftAnswerText(question, draft()[i]!))));
      }
      refused.set(isAnswerRefusedError(error));
      failure.set(error instanceof Error && error.message ? error.message : "Couldn't send. Try again.");
    } finally {
      sending.set(false);
    }
  };
  const Question = (q: { index: number }) => {
    const question = choice.questions[q.index]!;
    const answer = () => draft()[q.index]!;
    holdsText(() => answer().other);
    return (
      <View class="gap-2">
        <If when={question.header}>{(header) => <Text class="text-caption font-semibold text-muted-foreground">{header()}</Text>}</If>
        <If when={props.links} else={<Text class="text-body font-semibold">{question.question}</Text>}>{(links) => <LinkedText testID="request-question" text={question.question} links={links()} class="text-body font-semibold" />}</If>
        <If when={question.multi_select}><Text class="text-sub text-muted-foreground">Choose any</Text></If>
        <View class="-mx-4">
          {question.options.map((option, o) => (
            <ChoiceRow list={list} testID={`choice-option-${o}`} disabled={!props.connected()} onPress={() => pick(q.index, o)} class={S.option}>
              <OptionWords label={option.label} description={option.description} brainAsks={props.card.source === "Brain"} />
              <ChoiceMark selected={answer().selected.includes(o)} pick={optionParts(option.label, option.description).recommended} />
            </ChoiceRow>
          ))}
          <If when={questionAllowsOther(question)}><If when={answer().otherActive} else={<ChoiceRow list={list} testID="choice-other-open" disabled={!props.connected()} onPress={() => setDraft(toggleChoiceOther(choice, draft(), q.index))} class={S.option}>
                <Text class="text-body text-muted-foreground">Other…</Text>
              </ChoiceRow>}><View class="border-t border-border px-4 py-2">
                <Input testID="choice-other" value={answer().other} placeholder="Your answer" autoFocus
                  onChange={({ value }) => setDraft(setChoiceOtherText(draft(), q.index, value))}
                  class="min-h-[44px] rounded-(--radius-control) bg-muted px-3 text-body" />
              </View></If></If>
        </View>
      </View>
    );
  };
  const Review = () => (
    <View class="gap-2">
      <Text class="text-body font-semibold">Review your answers</Text>
      <View class="-mx-4">
        {choice.questions.map((question, i) => (
          <ChoiceRow list={list} onPress={() => step.set(i)} class={S.option}>
            <View class="min-w-0 flex-1">
              <Text class="text-caption text-muted-foreground">{question.header || question.question}</Text>
              <Text class="text-body">{choiceDraftAnswerText(question, draft()[i]!) || "No answer yet"}</Text>
            </View>
          </ChoiceRow>
        ))}
      </View>
    </View>
  );
  const many = choice.questions.length > 1 || choice.questions.some((q) => q.multi_select);
  // A listed row is the answer and goes on by itself; typing in Other has no such moment, so the step it is on shows its
  // way on (Review, or Next) the same as a many-question card does, never only Later (owner 12-15, one single-select).
  const typing = () => step() < review && Boolean(draft()[step()]?.otherActive);
  return (
    <View class="gap-3">
      <If when={step() === review} else={<>{choice.questions.map((_, i) => (<If when={step() === i}><Question index={i} /></If>))}</>}><Review /></If>
      <If when={failure()}><Text testID="request-failed" class="text-sub">{failure()}</Text></If>
      <If when={refused()}>
        <Button style={PRESS} activeStyle={PRESSED} testID="choice-open-terminal" onPress={props.onOpen}
          class={`${S.button} items-center justify-center self-start bg-muted px-4 active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring`}>
          <Text class={`${S.label} font-semibold`}>{props.openLabel}</Text>
        </Button>
      </If>
      <If when={many || typing() || step() === review}><View class="flex-row items-center justify-between">
          <Button style={PRESS} activeStyle={PRESSED} testID="choice-back" onPress={() => step.set(Math.max(0, step() - 1))} disabled={step() === 0} class="min-h-[44px] justify-center px-1 disabled:opacity-40 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">
            <Text class="text-body text-muted-foreground">Back</Text>
          </Button>
          <If when={step() === review} else={<Button style={PRESS} activeStyle={PRESSED} testID="choice-next" onPress={() => step.set(nextChoiceStep(choice, step()))} disabled={!choiceQuestionAnswered(choice.questions[step()]!, draft()[step()]!)}
              class="min-h-[44px] justify-center px-1 disabled:opacity-40 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">
              <Text class="text-body font-semibold">{step() + 1 < review ? "Next" : "Review"}</Text>
            </Button>}><Button style={PRESS} activeStyle={PRESSED} testID="choice-submit" onPress={() => void submit()} disabled={sending() || !props.connected() || unansweredChoiceQuestions(choice, draft()).length > 0}
              class={`${S.button} items-center justify-center bg-primary px-4 active:opacity-70 ${sending() ? "" : "disabled:opacity-40"} hover:opacity-90 focus-visible:ring-2 focus-visible:ring-ring`}>
              <BusyLabel busy={sending()} label="Submit" tone="canvas" testID="request-ring"><Text class="text-body font-semibold text-primary-foreground">Submit</Text></BusyLabel>
            </Button></If>
        </View></If>
    </View>
  );
}

/**
 * An approval or a terminal menu: the command, then Deny and Approve (a plain yes/no) or the menu's rows. The two
 * buttons always read Deny and Approve, whatever the agent calls them ("Allow", "Yes"): one act, one name (SPEC §11).
 */
function ActionBody(props: { card: Card; connected: () => boolean; onDone: (option: TerminalActionPromptOption) => void; onGone: () => void }) {
  const S = requestCardSize();
  const body = props.card.body as Extract<Card["body"], { kind: "action" }>;
  const prompt = body.prompt;
  const sending = signal("");
  const failed = signal(false);
  const ringFor = (() => {
    const on = delayed(() => Boolean(sending()));
    return () => (on() ? sending() : "");
  })();
  const choose = async (option: TerminalActionPromptOption) => {
    const transport = currentTransport();
    if (sending() || !transport) return;
    sending.set(option.id);
    failed.set(false);
    try {
      if (option.approvalOptionId && prompt.approvalId) await decideApproval(transport, body.workerId, prompt.approvalId, option.approvalOptionId);
      else if (option.number !== undefined && prompt.promptId) await answerPrompt(transport, body.workerId, prompt.promptId, { number: option.number });
      // Answered and acknowledged: the one light tick (SPEC §16.3 Haptics).
      haptic.impact("light");
      props.onDone(option);
    } catch (error) {
      if (isPromptGoneError(error)) return props.onGone();
      failed.set(true);
    } finally {
      sending.set("");
    }
  };
  const asked = () => promptParts(prompt.requestText ?? "", prompt.commandText);
  // A permission's command is folded: the card says in words what is asked, and the command is one tap away.
  const folds = props.card.label === "Approve" && !body.plan;
  const unfolded = signal(false);
  const open = () => !folds || unfolded();
  const question = () => {
    if (props.card.says) return props.card.says;
    if (body.plan) return "";
    const text = (asked().question || props.card.title).trim();
    if (!folds) return text === asked().command ? "" : text;
    // The computer says no sentence (an older one): never the command in its place.
    return text && text !== asked().command && !looksLikeCommand(text) ? text : "Asks for your OK.";
  };
  const allow = prompt.options.find((option) => option.primary);
  const deny = prompt.options.find((option) => option.destructive);
  const yesNo = prompt.options.length === 2 && allow && deny && allow !== deny;
  const type = threadType();
  const list = choiceList();
  return (
    <View class="gap-3">
      {/* The question at 17/600, the command in mono, what else the agent said in soft (SPEC §11 Request card). */}
      {/* A hook approval asks nothing but its command: then the command stands alone, not said twice. */}
      <If when={question()}><Text testID="request-question" class={`${type.question} font-semibold`}>{question()}</Text></If>
      {/* A plan is read before it is approved: all of it, line by line. */}
      <If when={body.plan}><View selectable><Text testID="request-plan" class={`${type.question} ${SELECTION}`}>{body.plan}</Text></View></If>
      <If when={!body.plan && asked().command && open()}><View selectable><Text testID="request-command" class={`font-mono ${type.mono} ${SELECTION}`}>{asked().command}</Text></View></If>
      <If when={folds && asked().command}><Button activeStyle={PRESSED} testID="request-show-command" onPress={() => unfolded.set(!untracked(unfolded))} class="self-start active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring"><Text class="text-sub text-muted-foreground">{unfolded() ? "Hide command" : "Show command"}</Text></Button></If>
      {/* The sentence already says what the agent's own description does. */}
      <If when={!body.plan && open() && asked().notes && !props.card.says?.includes(asked().notes)}><Text class={`${type.line} text-muted-foreground line-clamp-3`}>{asked().notes}</Text></If>
      <If when={yesNo} else={<View class="-mx-4">
          {prompt.options.map((option) => (
            <ChoiceRow list={list} testID={`prompt-option-${option.id}`} disabled={Boolean(sending()) || !props.connected()} busy={sending() === option.id} onPress={() => void choose(option)} class={S.option}>
              <OptionWords label={option.label} description={option.description} brainAsks={props.card.source === "Brain"} />
              {/* The pressed row's ring takes its circle's place after `wait.quiet`. */}
              <ChoiceMark busy={ringFor() === option.id} pick={optionParts(option.label, option.description).recommended} label={option.label} />
            </ChoiceRow>
          ))}
        </View>}><View class="flex-row gap-2">
          {/* Not optimistic (SPEC §16.2 pattern 8): the press, then the ring in the pressed button; the other is disabled. */}
          <Button activeStyle={PRESSED} testID={`prompt-option-${deny!.id}`} disabled={Boolean(sending()) || !props.connected()} onPress={() => void choose(deny!)}
            style={{ ...PRESS, flex: 2 }} class={`${S.button} items-center justify-center bg-muted active:opacity-70 ${sending() === deny!.id ? "" : "disabled:opacity-40"} hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring`}>
            <BusyLabel busy={sending() === deny!.id} label="Deny" testID="request-ring"><Text class={`${S.label} font-semibold line-clamp-1`}>Deny</Text></BusyLabel>
          </Button>
          <Button activeStyle={PRESSED} testID={`prompt-option-${allow!.id}`} disabled={Boolean(sending()) || !props.connected()} onPress={() => void choose(allow!)}
            style={{ ...PRESS, flex: 3 }} class={`${S.button} items-center justify-center bg-seal active:opacity-70 ${sending() === allow!.id ? "" : "disabled:opacity-40"} hover:opacity-90 focus-visible:ring-2 focus-visible:ring-ring`}>
            <BusyLabel busy={sending() === allow!.id} label="Approve" tone="onSeal" testID="request-ring">
              <Icon name="check" size={S.check} tone="onSeal" />
              <Text class={`${S.label} font-semibold text-seal-foreground line-clamp-1`}>Approve</Text>
            </BusyLabel>
          </Button>
        </View></If>
      {/* One meta line, the same height either way: the answer did not arrive, or the computer is away. */}
      <If when={failed()} else={<If when={!props.connected()}><Text testID="request-offline" class="text-sub text-muted-foreground">{cardWaitWords(linkState(), current()?.name)}</Text></If>}><Text testID="request-failed" class="text-sub">{`Didn't reach ${current()?.name || "your computer"}`}</Text></If>
    </View>
  );
}

/**
 * An agent's sign-in screen (Claude Code, Codex never signed in on this computer): its page, which the person opens
 * where they are; the one-time code to enter there (Codex), or the field for the code the page gives (Claude); and
 * its keys (Cancel). The code typed here is a credential: it goes to the computer once and is sealed as "Code sent".
 */
function SignInBody(props: { card: Card; connected: () => boolean; onDone: (verb: string, answer: string) => void; onGone: () => void }) {
  const S = requestCardSize();
  const body = props.card.body as Extract<Card["body"], { kind: "signin" }>;
  const code = signal("");
  holdsText(code);
  const list = choiceList();
  const sending = signal("");
  const failed = signal(false);
  const send = async (id: string, answer: { number?: number; text?: string }, sealed: [string, string]) => {
    const transport = currentTransport();
    if (sending() || !transport) return;
    sending.set(id);
    failed.set(false);
    try {
      await answerPrompt(transport, body.workerId, body.promptId, answer);
      haptic.impact("light");
      props.onDone(...sealed);
    } catch (error) {
      if (isPromptGoneError(error)) return props.onGone();
      failed.set(true);
    } finally {
      sending.set("");
    }
  };
  return (
    <View class="gap-3">
      <Button style={PRESS} activeStyle={PRESSED} testID="signin-open" onPress={() => void openUrl(body.link).catch(() => {})}
        class={`${S.button} flex-row items-center justify-center gap-2 bg-seal px-4 active:opacity-70 hover:opacity-90 focus-visible:ring-2 focus-visible:ring-ring`}>
        <Icon name="open-external" size={18} tone="onSeal" />
        <Text class="text-body font-semibold text-seal-foreground line-clamp-1">Open sign-in page</Text>
      </Button>
      <If when={body.code}>
        <View class="gap-1">
          <Text class="text-caption text-muted-foreground">One-time code</Text>
          <View selectable><Text testID="signin-code" class={`font-mono text-title font-semibold ${SELECTION}`}>{body.code}</Text></View>
        </View>
      </If>
      <If when={body.input}>
        <View class="gap-2">
          <Input testID="signin-input" value={code()} placeholder={body.input} autoCorrect={false} autoCapitalize="none"
            onChange={({ value }) => code.set(value)}
            class="min-h-[44px] rounded-(--radius-control) bg-muted px-3 text-body" />
          <Button style={PRESS} activeStyle={PRESSED} testID="signin-send" disabled={!code().trim() || Boolean(sending()) || !props.connected()}
            onPress={() => void send("text", { text: code().trim() }, ["Answered", "Code sent"])}
            class={`${S.button} items-center justify-center bg-primary px-4 active:opacity-70 ${sending() === "text" ? "" : "disabled:opacity-40"} hover:opacity-90 focus-visible:ring-2 focus-visible:ring-ring`}>
            <BusyLabel busy={sending() === "text"} label="Send" tone="canvas" testID="request-ring"><Text class="text-body font-semibold text-primary-foreground">Send</Text></BusyLabel>
          </Button>
        </View>
      </If>
      <If when={body.options.length > 0}>
        <View class="-mx-4">
          {body.options.map((option) => (
            <ChoiceRow list={list} testID={`prompt-option-${option.id}`} disabled={Boolean(sending()) || !props.connected()} busy={sending() === option.id} onPress={() => void send(option.id, { number: option.number }, ["You chose", option.label])} class={S.option}>
              <OptionWords label={option.label} />
              <ChoiceMark busy={sending() === option.id} label={option.label} />
            </ChoiceRow>
          ))}
        </View>
      </If>
      <If when={failed()} else={<If when={!props.connected()}><Text testID="request-offline" class="text-sub text-muted-foreground">{cardWaitWords(linkState(), current()?.name)}</Text></If>}><Text testID="request-failed" class="text-sub">{`Didn't reach ${current()?.name || "your computer"}`}</Text></If>
    </View>
  );
}

/** What the cards are made from beside their requests: the Sessions, Brain's own prompt and its pending question. */
const cardInputs = () => ({ workers: workers(), brainHost: brainHost(), brainChoice: brainChoice() });

/** The card of one request, to answer it in its Needs you row; null for one with no card. */
export function cardOfRequest(request: TrayRequest): Card | null {
  return requestCardOf(request, { requests: [request], ...cardInputs() });
}

/**
 * One open request: the card the person answers here, in its thread's foot or, with `row`, in its Needs you row (no
 * card of its own there: the row's group is; `row.end` closes it, `row.onSealed` is told what was answered).
 */
export function OpenCard(props: { row?: { end: () => JSX.Element; onSealed: (sealed: SealedRequest) => void }; links?: TextLinks; card: Card; connected: () => boolean; onSource?: (card: Card) => void; onOpenTerminal: (workerId: string) => void; openLabel: string; notice: RequestNotice; draft?: () => Draft | null; anchor?: (node: ViewRef) => void; onLater?: () => void }) {
  const S = requestCardSize();
  const card = props.card;
  // Answered: the card closes into its line (SPEC §16.3 "A card into its line", craft S05), not a cut.
  const seal = (sealed: SealedRequest) => {
    animateLayout();
    props.row?.onSealed(sealed);
    sealRequest(sealed);
  };
  const gone = () => {
    const command = card.body.kind === "action" ? promptParts(card.body.prompt.requestText ?? "", card.body.prompt.commandText).command : "";
    seal(sealedOf(card, "Not answered", command || card.title, Boolean(command)));
    props.notice(PASSED);
  };
  // What the person typed for a question that closed first goes to the thread's message box, ready to send;
  // the line says it was not sent, with the answer (a thread with no message box keeps it on that line).
  const goneWithAnswer = (message: string) => {
    const draft = props.draft?.();
    if (!message) return gone();
    if (draft) writeIntoDraft(draft, message);
    seal(sealedOf(card, "Not sent", message));
    props.notice(draft ? KEPT : PASSED);
  };
  const submit = (answers: ChoiceAnswer[]) => {
    const transport = currentTransport();
    if (!transport || card.body.kind !== "choice") return Promise.reject(new Error("Your computer is offline."));
    const route = card.body.route;
    return route.via === "choice" ? answerChoice(transport, route.workerId, route.callId, answers) : answerPrompt(transport, route.workerId, route.promptId, { answers });
  };
  return (
    <View testID="request-card" ref={props.anchor} class={props.row ? S.inRow : S.card}>
      <TopLine card={() => card} onSource={props.onSource} end={props.row?.end} />
      <If when={card.body.kind === "choice" ? card.body : undefined} else={<If when={card.body.kind === "action"} else={<If when={card.body.kind === "signin"} else={<View class="gap-3">
          {/* What it waits for, whole, then one quiet button: in Brain's thread "Open", the Session (its chat when it
              has one, owner 11-13 19:4x); in the Session's own chat, its terminal, the last resort. */}
          <If when={props.links} else={<View selectable><Text testID="request-detail" class={`text-body font-semibold ${SELECTION}`}>{(card.body as { detail: string }).detail}</Text></View>}>{(links) => <View selectable><LinkedText testID="request-detail" text={(card.body as { detail: string }).detail} links={links()} class="text-body font-semibold" /></View>}</If>
          <Button style={PRESS} activeStyle={PRESSED} testID="request-open-terminal" onPress={() => props.onOpenTerminal((card.body as { workerId: string }).workerId)}
            class={`${S.button} items-center justify-center self-start bg-muted px-4 active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring`}>
            <Text class={`${S.label} font-semibold`}>{props.openLabel}</Text>
          </Button>
        </View>}><SignInBody card={card} connected={props.connected} onGone={gone} onDone={(verb, answer) => seal(sealedOf(card, verb, answer))} /></If>}><ActionBody card={card} connected={props.connected} onGone={gone}
          onDone={(option) => {
            const words = sealAction(card, option.label, Boolean(option.destructive));
            seal(sealedOf(card, words.verb, words.answer, words.mono));
          }} /></If>}>{(body) => <ChoiceBody links={props.links} card={card} choice={body().choice} connected={props.connected} submit={submit}
          onDone={(answer) => seal(sealedOf(card, "You chose", answer))} onGone={goneWithAnswer}
          onOpen={() => props.onOpenTerminal(body().route.workerId)} openLabel={props.openLabel} />}</If>
      {/* Put aside: it leaves the thread's foot, the tray keeps it. */}
      <If when={props.onLater}><Button style={PRESS} activeStyle={PRESSED} testID="request-later" onPress={() => props.onLater?.()} class={`${S.later} items-center justify-center self-end px-2 active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring`}>
          <Text class={`${S.laterText} text-muted-foreground`}>Later</Text>
        </Button></If>
    </View>
  );
}

/**
 * A stacked request under the open one: 52 pt, the dot, the ask, then the source with its 16 pt logo. Tap opens it.
 * Cut in one place only (craft V02): the ask's first sentence (`oneLine`, never "trial. …"), and the source's name whole or
 * not at all, its logo stays.
 */
function StackedRow(props: { card: () => Card; onPress: () => void }) {
  const c = props.card;
  const row = signal<number | null>(null);
  const named = () => stackedSourceFits(row(), oneLine(c().ask ?? c().title), c().source);
  return (
    <Button style={PRESS} activeStyle={PRESSED} testID="request-stacked" accessibilityLabel={`${c().ask ?? c().title}, ${c().source}`} onPress={props.onPress} onLayout={({ bounds }) => row.set(bounds.size.width)}
      class="min-h-[52px] flex-row items-center gap-2.5 rounded-2xl bg-card px-4 active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">
      <View class="size-2 rounded-full bg-seal" />
      <Text testID="request-stacked-ask" class="min-w-0 flex-1 text-sub font-semibold line-clamp-1">{oneLine(c().ask ?? c().title)}</Text>
      <View class="shrink-0 flex-row items-center gap-1.5">
        <If when={c().agent} else={<If when={c().source === "Brain"}><Icon name="brain" size={16} tone="soft" /></If>}><AgentIcon kind={c().agent!} flavor={c().flavor} size={16} /></If>
        <If when={named()}><Text testID="request-stacked-source" class="text-sub text-muted-foreground line-clamp-1">{c().source}</Text></If>
      </View>
    </Button>
  );
}

/** Verbs of a request that did not reach the agent: no check, which means yes. */
const UNDONE = new Set(["Not answered", "Not sent"]);

/** The answered line's 20 pt mark: a check for yes, an x-circle for Denied, a dash-circle for Not answered or Not sent. */
export function sealedIcon(verb: string): "check-circle-fill" | "close-circle-fill" | "remove-circle" {
  return UNDONE.has(verb) ? "remove-circle" : verb === "Denied" ? "close-circle-fill" : "check-circle-fill";
}

/** The Mac's answered mark (mac.css `.sealed`): the outline check, or an outline x for Denied, a dash for Not answered. */
function macSealedIcon(verb: string): "check-circle" | "close-circle" | "remove-circle" {
  return UNDONE.has(verb) ? "remove-circle" : verb === "Denied" ? "close-circle" : "check-circle";
}

/** An answered request's quiet line: a check, what was done, the answer. Tap shows the question again. */
function SealedLine(props: { sealed: () => SealedRequest; open: () => boolean; onToggle: () => void }) {
  const s = props.sealed;
  const type = threadType();
  // Mewla for Mac (mac.css `.sealed`): one line, an outline mark, the verb soft, the answer in ink (a command in mono).
  if (density() !== "phone") return (
    <Button style={PRESS} activeStyle={PRESSED} testID="request-sealed" accessibilityLabel={`${s().verb}: ${s().answer}`} onPress={props.onToggle} class="gap-1 py-1 active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">
      <View class="flex-row items-center gap-2">
        <Icon name={macSealedIcon(s().verb)} size={18} tone="soft" />
        <Text class={`${type.line} text-muted-foreground`}>{s().verb}</Text>
        <Text class={`min-w-0 flex-1 line-clamp-1 ${s().mono ? `font-mono ${type.mono}` : type.line} text-foreground`}>{s().answer}</Text>
      </View>
      <If when={props.open()}><Text class={`pl-[26px] ${type.line} text-muted-foreground`}>{`${s().title} · ${s().source}`}</Text></If>
    </Button>
  );
  return (
    <Button style={PRESS} activeStyle={PRESSED} testID="request-sealed" accessibilityLabel={`${s().verb}: ${s().answer}`} onPress={props.onToggle} class="gap-1 py-1.5 active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">
      {/* The mock's answered line: a 20 pt check, then the caption over the answer (a command in mono). */}
      <View class="flex-row items-start gap-2.5">
        {/* The check means yes: "Denied" takes an x-circle, and "Not answered", which nobody did, a dash-circle (SPEC §1.1). */}
        <View class="pt-0.5"><Icon name={sealedIcon(s().verb)} size={20} tone="soft" /></View>
        <View class="min-w-0 flex-1">
          <Text class={`${type.time} text-muted-foreground`}>{s().verb}</Text>
          <Text class={s().mono ? `font-mono ${type.mono} text-foreground` : `${type.line} font-semibold text-foreground`}>{s().answer}</Text>
        </View>
      </View>
      <If when={props.open()}><Text class={`pl-[30px] ${type.line} text-muted-foreground`}>{`${s().title} · ${s().source}`}</Text></If>
    </Button>
  );
}

/** An answered request's line where it was asked (WIRE §2): kept by the computer, so it survives a restart. */
export function AnsweredRow(props: { item: () => AnsweredTimelineItem }) {
  // Open is this row's (by id): a recycled cell showing another answered row shows it closed.
  const openId = signal<string | null>(null);
  const open = () => openId() === props.item().id;
  const sealed = () => sealedOfAnswered(props.item().record, (ms) => clock().format.time(ms, clock().zones.device));
  return (
    <View testID="request-answered" class="px-4">
      <SealedLine sealed={sealed} open={open} onToggle={() => openId.set(open() ? null : untracked(props.item).id)} />
    </View>
  );
}

/**
 * The requests at the foot of a thread (never docked above the composer, SPEC §1.4): the quiet lines
 * of what was answered here, then the open request and the others stacked under it. `picked` is
 * the card the person (or a tray row) chose to open; answering opens the next.
 */
export function RequestStack(props: {
  thread: RequestThread;
  /** What a path or URL in a card's words opens (`chatTextLinks` of the thread's files); absent: plain words. */
  links?: TextLinks;
  cards: () => readonly Card[];
  picked: Signal<string>;
  onSource?: (card: Card) => void;
  onOpenTerminal: (workerId: string) => void;
  /** The blocked card's one button: "Open" where it opens the Session, "Open terminal" in the Session's own chat. */
  openLabel?: string;
  notice: RequestNotice;
  /** The thread's message box draft: a typed answer whose question closed first goes there. */
  draft?: () => Draft | null;
  /** Keys the thread holds as answered rows: their sealed lines are in the thread, not the foot. */
  durable?: () => ReadonlySet<string>;
  /** When the thread's newest row happened: an answer before it is history, not the foot's. */
  newest?: () => number | undefined;
  /** The open card's view: the thread centres it (SPEC §3.1 cold start, a tray row). */
  anchor?: (node: ViewRef) => void;
}) {
  const connected = () => connection() === "connected";
  const cards = requestsInView(props.cards);
  // The open card is made once per key (its draft survives every update of the request list).
  const openKey = computed(() => openCardKey(cards(), props.picked()));
  const openCard = () => cards().find((card) => card.key === untracked(openKey));
  const later = (key: string) => {
    putRequestAside(key);
    if (untracked(props.picked) === key) props.picked.set("");
  };
  const sealed = threadSealed(props.thread, props.durable, props.newest);
  const shown = signal<ReadonlySet<string>>(new Set());
  const toggle = (key: string) => {
    const next = new Set(shown());
    if (next.has(key)) next.delete(key);
    else next.add(key);
    shown.set(next);
  };
  return (
    <View testID="request-stack" class="gap-2 px-4 pb-2">
      {/* Rows are kept by key while the list is made again (every update, each second): a row made anew flashed
          on the web and lost a tap under the finger (lead 11-13, RESULT-web-flicker; Tray a80b9b26). */}
      <Each of={sealed()} key={(s) => s.key}>{(s) => <SealedLine sealed={s} open={() => shown().has(s().key)} onToggle={() => toggle(untracked(s).key)} />}</Each>
      <Each of={openKey() ? [openKey()!] : []} key={(key) => key}>{(key) => <OpenCard links={props.links} card={untracked(openCard)!} connected={connected} onSource={props.onSource} onOpenTerminal={props.onOpenTerminal} openLabel={props.openLabel ?? "Open terminal"} notice={props.notice} draft={props.draft} anchor={props.anchor} onLater={() => later(untracked(key))} />}</Each>
      <Each of={cards().filter((card) => card.key !== openKey())} key={(card) => card.key}>{(card) => <StackedRow card={card} onPress={() => props.picked.set(untracked(card).key)} />}</Each>
    </View>
  );
}
