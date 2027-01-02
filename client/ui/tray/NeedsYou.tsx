import { cleanup, computed, effect, signal, Text, untracked, View, type JSX, type ViewRef } from "nsh";
import { Button } from "nsh/base";
import { workAction } from "../../core/work/brainWork";
import { asksQuestion, workName } from "../../core/work/surface";
import type { BrainCurrentWork } from "../../core/work/types";
import { answerAsk, dismissAsk } from "../../core/timeline/asks";
import type { SealedRequest } from "../../core/timeline/requestCards";
import { needCount, requestNamed, type TrayRequest, type TrayTile } from "../../core/tray/model";
import { stillAsked, stillLeaving, withHeld, type LeavingRequest } from "../../core/tray/leaving";
import { requestPaneKey } from "../../core/tray/pane";
import { AskLine, askQuestion, QuestionBody, QuestionSource, type Question } from "../chat/AskCard";
import { askDraft } from "../chat/askDraft";
import { writeIntoDraft } from "../chat/Composer";
import type { TextLinks } from "../chat/LinkedText";
import { cardOfRequest, OpenCard } from "../chat/RequestCard";
import { WorkerScreenButton } from "../chat/TimelineRows";
import { asks } from "../home/asks";
import { DensityContext, density, requestCardSize } from "../kit/density";
import { Icon } from "../kit/Icon";
import { animateLayout } from "../kit/moves";
import { PRESS, PRESSED } from "../kit/press";
import { BusyLabel } from "../kit/wait";
import { brain, brainDraft, connection, current, workersHydrated } from "../session";
import { MacPane, RowHair, RowTile } from "./rowParts";
import { SelectedWell } from "./SelectedWell";
import { sealedRequests, tray, wantedRequest } from "./state";
import type { TrayOpeners } from "./Tray";

/** How long an answered row says so before it leaves. */
const SAID_MS = 1600;
/** Settled elsewhere while it was open here: long enough to read what happened. */
const SETTLED_MS = 3200;
/** An answered question the computer still lists after this long is asked again. */
const HELD_MAX = 10_000;
/** A row's new size is laid out by then. */
const REVEAL_MS = 60;
/** Connected for this long without the question a notification named: it is over. */
const WANTED_MS = 3000;

/** A row the person opens to answer in it: every question whose card fits there. */
export function answersInRow(request: TrayRequest): boolean {
  if (request.opens) return false;
  return Boolean(request.askId || request.kind === "work" || cardOfRequest(request));
}

// Only plain questions whose complete text fits on the page. A command,
// approval, sign-in, plan or permission always keeps its own confirmation UI.
function quickChoices(request: TrayRequest): boolean {
  const item = request.askId ? asks().find((a) => a.id === request.askId && a.state === "open" && !a.todo && !a.connect)
    : request.kind === "work" ? workOf(request.workId) : undefined;
  return Boolean(item?.question && item.question.length <= 100 && !item.question.includes("\n")
    && item.choices?.length === 2 && item.choices[0] !== item.choices[1] && item.choices.every((choice) => choice.trim() && choice.length <= 24));
}

const workOf = (id: string | undefined) => (brain()?.current_work as BrainCurrentWork[] | undefined)?.find((work) => work.work_id === id);

/**
 * Needs you (owner 12-24): a question is answered in its own row. A tap opens it there, one at a time: the same card as
 * in Chat, whole. Answered, the row says so for a moment and leaves; the next one is right under it. Nothing here goes
 * to the chat to be answered; "Show in chat" is there for the context.
 */
export function NeedsYou(props: {
  /** The requests the list shows (its order, its project filter). */
  needs: () => readonly TrayRequest[];
  open: TrayOpeners;
  links: TextLinks;
  label: (count: number) => JSX.Element;
  group: (children: JSX.Element) => JSX.Element;
  selected: (key: string) => boolean;
  /** The request whose one-tap answer is on its way. */
  busy: () => string;
  onApprove: (request: TrayRequest) => Promise<boolean>;
  /** A request that is not answered in its row: what it opens. */
  onOpen: (request: TrayRequest) => void;
  onShowAsk: (askId: string) => void;
  onShowCard: (requestKey: string) => void;
  /** Says a line at the top of the list (a question that passed). */
  say: (text: string) => void;
  /** A notification's question is under another project's chip: the filter goes. */
  onUnfiltered: () => void;
}) {
  const openKey = signal("");
  const leaving = signal<readonly LeavingRequest[]>([]);
  // The question whose answer is on its way from here: the computer's list can drop it before its reply is read, which is
  // no one else's answer.
  const answering = signal("");
  // The open question as it was last asked: settled elsewhere, its row stays to say so.
  let opened: TrayRequest | undefined;
  let drawn: readonly string[] = [];
  const all = () => tray().needs;
  const waiting = computed(() => stillAsked(props.needs(), leaving()));
  const rows = computed(() => {
    const held = stillLeaving(leaving(), all()).map((gone) => gone.request);
    const now = all().find((request) => request.key === openKey());
    if (now) opened = now;
    else if (openKey() && opened?.key === openKey() && !held.some((request) => request.key === openKey())) held.push(opened);
    const out = withHeld(waiting(), held, drawn);
    drawn = out.map((request) => request.key);
    return out;
  });
  const timers = new Set<ReturnType<typeof setTimeout>>();
  const later = (ms: number, run: () => void) => {
    const timer = setTimeout(() => {
      timers.delete(timer);
      run();
    }, ms);
    timers.add(timer);
  };
  cleanup(() => timers.forEach(clearTimeout));
  // Each row's place. A tall question that closes leaves the list scrolled past it: its answer, then the question that
  // takes its place, come into view.
  const places = new Map<string, ViewRef>();
  const show = (key: string | undefined) => later(REVEAL_MS, () => key && places.get(key)?.reveal({ vertical: "nearest" }));
  const leave = (request: TrayRequest, mark: LeavingRequest["mark"], answer: string, ms = SAID_MS) => {
    const gone: LeavingRequest = { request, mark, answer };
    const others = () => untracked(leaving).filter((item) => item.request.key !== request.key);
    animateLayout();
    leaving.set([...others(), gone]);
    if (untracked(answering) === request.key) answering.set("");
    const wasOpen = untracked(openKey) === request.key;
    if (wasOpen) {
      openKey.set("");
      show(request.key);
    }
    later(ms, () => {
      if (!untracked(leaving).includes(gone)) return;
      const at = untracked(rows).findIndex((item) => item.key === request.key);
      animateLayout();
      leaving.set([...others(), { ...gone, over: true }]);
      const left = untracked(rows);
      // Another one opened meanwhile keeps its place.
      if (wasOpen && !untracked(openKey)) show((left[at] ?? left[left.length - 1])?.key);
      later(HELD_MAX, () => leaving.set(untracked(leaving).filter((item) => item.request !== request)));
    });
  };
  // Another computer's questions are not this one's.
  let server = untracked(current)?.id;
  effect(() => {
    if (current()?.id === server) return;
    server = current()?.id;
    untracked(() => {
      openKey.set("");
      answering.set("");
      leaving.set([]);
      opened = undefined;
    });
  });
  // Settled elsewhere (in the chat, on another device, by Brain) while it is open here: the row says how it ended.
  effect(() => {
    const key = openKey();
    if (!key || answering() === key || !brain() || connection() !== "connected" || all().some((request) => request.key === key)) return;
    untracked(() => {
      const request = opened;
      if (request?.key !== key) return openKey.set("");
      const ended = endOf(request);
      const id = questionId(request);
      const words = id ? (untracked(askDraft(id).text) ?? "").trim() : "";
      if (id && words) {
        // What they had typed is not lost with the question: it waits in Brain's message box.
        writeIntoDraft(untracked(brainDraft), words);
        askDraft(id).set(null);
        props.say("The question closed. Your answer is in the message box.");
      }
      leave(request, ended.mark, ended.answer, SETTLED_MS);
    });
  });
  // A notification named a question: it opens once the computer lists it (a cold start reads the computer first).
  let waitedFor = "";
  effect(() => {
    const wanted = wantedRequest();
    if (!wanted) return void (waitedFor = "");
    const request = requestNamed(all(), wanted);
    const read = connection() === "connected" && workersHydrated() && Boolean(brain());
    untracked(() => {
      if (request) {
        wantedRequest.set("");
        if (!props.needs().some((item) => item.key === request.key)) props.onUnfiltered();
        // A Session that waits in its own words is answered in its chat.
        if (answersInRow(request) && request.kind !== "attention") openKey.set(request.key);
        else props.onOpen(request);
      } else if (read && waitedFor !== wanted) {
        waitedFor = wanted;
        later(WANTED_MS, () => {
          if (untracked(wantedRequest) !== wanted) return;
          wantedRequest.set("");
          // Over meanwhile: a Session's notification still leads to its Session.
          const session = /^session:(.+)$/.exec(wanted)?.[1];
          if (session) props.open.session(session);
        });
      }
    });
  });
  const sending = async (key: string, run: Promise<void>) => {
    answering.set(key);
    try {
      await run;
    } catch (error) {
      if (untracked(answering) === key) answering.set("");
      throw error;
    }
  };
  const press = (request: TrayRequest) => {
    if (!answersInRow(request)) return props.onOpen(request);
    animateLayout();
    openKey.set(untracked(openKey) === request.key ? "" : request.key);
  };
  const approve = async (request: TrayRequest) => {
    if (await props.onApprove(request)) leave(request, "done", "Approved");
  };
  const mac = MacPane();
  const body = () => props.group(
    <Each of={rows()} key={(request) => request.key}>
      {(request, index) => {
        const gone = () => leaving().find((item) => item.request.key === request().key);
        const isOpen = () => openKey() === request().key;
        const quick = () => !isOpen() && !mac && quickChoices(request());
        const last = () => index() === rows().length - 1;
        const key = untracked(request).key;
        cleanup(() => places.delete(key));
        return (<View ref={(ref) => (ref ? places.set(key, ref) : places.delete(key))}>
          <If when={gone()} else={<If when={isOpen() || quick()} else={<RequestRow request={request} selected={props.selected(requestPaneKey(request()) ?? "")} last={last()} busy={props.busy() === request().key}
              onApprove={() => void approve(untracked(request))} onOpen={() => press(untracked(request))} />}>
              <Each of={[quick() ? "quick" : "open"]} key={(kind) => kind}>{(kind) => {
                const compact = untracked(kind) === "quick";
                const content = <OpenRequest request={request} links={props.links} open={props.open} say={props.say} onClose={() => press(untracked(request))} sending={(run) => sending(key, run)}
                  quick={compact} onLeave={(mark, answer) => leave(untracked(request), mark, answer)} onShowAsk={props.onShowAsk} onShowCard={props.onShowCard} />;
                if (compact) return <View>{content}<If when={!last()}><RowHair left={() => 16} /></If></View>;
                return <OpenRow last={last}>{content}</OpenRow>;
              }}</Each>
            </If>}>
            {(item) => <View testID="tray-answered" class={mac ? "px-2 py-1" : "min-h-[56px] justify-center px-4 py-2"}>
              <AskLine line={() => ({ mark: item().mark, question: request().question ?? request().title, answer: item().answer })} />
              <If when={!mac && !last()}><RowHair left={() => 16} /></If>
            </View>}
          </If>
        </View>);
      }}
    </Each>,
  );
  return (
    <If when={rows().length}><View testID="tray-needs">
        {props.label(needCount(waiting()))}
        {body()}
      </View></If>
  );
}

/** The id its typed words are kept by: Brain's ask, or a Work's question. */
function questionId(request: TrayRequest): string {
  return request.askId ?? (request.kind === "work" ? `work:${request.workId}` : "");
}

/** How a question that is no longer asked ended, as far as the computer says. */
function endOf(request: TrayRequest): { mark: LeavingRequest["mark"]; answer: string } {
  if (request.askId) {
    const ask = untracked(asks).find((item) => item.id === request.askId);
    return ask?.state === "dismissed" ? { mark: "passed", answer: "Not needed" } : { mark: "done", answer: ask?.answer || "Settled" };
  }
  if (request.kind === "work") {
    const reply = untracked(() => workOf(request.workId))?.user_action;
    return { mark: "done", answer: (reply?.kind === "reply" && reply.text) || "Settled" };
  }
  const sealed = untracked(sealedRequests).find((item) => item.key === request.key);
  return sealed ? sealedWords(sealed) : { mark: "passed", answer: "Already closed" };
}

/** A card's answered line in a row's words: "Approved", "Denied", the choice, "Not answered". */
function sealedWords(sealed: SealedRequest): { mark: LeavingRequest["mark"]; answer: string } {
  if (sealed.verb === "Not answered" || sealed.verb === "Not sent") return { mark: "passed", answer: sealed.verb };
  return { mark: "done", answer: sealed.verb === "Approved" || sealed.verb === "Denied" ? sealed.verb : sealed.answer };
}

/** The opened row: brought into view whole, or from its top when it is taller than the list. */
function OpenRow(props: { last: () => boolean; children: JSX.Element }) {
  const mac = MacPane();
  let node: ViewRef | null = null;
  const timer = setTimeout(() => node?.reveal({ vertical: "nearest" }), REVEAL_MS);
  cleanup(() => clearTimeout(timer));
  return (
    <DensityContext.Provider value={mac ? "window" : density()}>
      <View testID="tray-open-request" ref={(ref) => (node = ref)} class={mac ? "my-1 overflow-hidden rounded-xl bg-card" : ""}>
        {props.children}
        <If when={!mac && !props.last()}><RowHair left={() => 0} /></If>
      </View>
    </DensityContext.Provider>
  );
}

/** The chevron that closes the opened row. */
function CloseRow(props: { onPress: () => void }) {
  return (
    <Button style={PRESS} activeStyle={PRESSED} testID="tray-close-request" accessibilityLabel="Close" onPress={props.onPress} hitSlop={8} class="-my-1 -mr-1 size-7 shrink-0 items-center justify-center rounded-full active:opacity-70 hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring">
      <Icon name="chevron-up" size={18} tone="soft" />
    </Button>
  );
}

/** What the opened row holds: Brain's ask and a Work's question as the ask's card in Chat, the others as their request card. */
function OpenRequest(props: {
  quick?: boolean; request: () => TrayRequest; links: TextLinks; open: TrayOpeners; say: (text: string) => void; onClose: () => void;
  /** An answer on its way: the row waits for its own reply. */
  sending: (run: Promise<void>) => Promise<void>;
  onLeave: (mark: LeavingRequest["mark"], answer: string) => void; onShowAsk: (askId: string) => void; onShowCard: (key: string) => void;
}) {
  const S = requestCardSize();
  // Kept per key by its row: what kind it is does not change under it.
  const first = untracked(props.request);
  const quick = props.quick ? { source: () => props.request().source, expand: props.onClose } : undefined;
  const said = (answer: string) => props.onLeave(answer ? "done" : "passed", answer || "Not needed");
  const close = () => <CloseRow onPress={props.onClose} />;
  if (first.askId) {
    let last: Question = { id: first.askId, question: first.title, choices: [], todo: true };
    const question = () => {
      const ask = asks().find((item) => item.id === first.askId);
      return ask?.state === "open" ? (last = askQuestion(ask)) : last;
    };
    const workId = () => asks().find((item) => item.id === first.askId)?.work_id;
    return (
      <View class={quick ? "" : S.inRow}>
        <QuestionBody quick={quick} question={question} links={props.links} answer={(transport, id, text) => props.sending(answerAsk(transport, id, text))} dismiss={(transport, id) => props.sending(dismissAsk(transport, id))} onSaid={said} onShow={() => props.onShowAsk(first.askId!)}
          head={() => <RowHead source={() => props.request().source} onOpen={workOf(workId()) ? () => props.open.work(untracked(workId)!) : undefined} end={close} />} />
      </View>
    );
  }
  if (first.kind === "work") {
    let last: Question = { id: `work:${first.workId}`, question: first.title, choices: [], todo: false };
    const question = () => {
      const work = workOf(first.workId);
      return work && asksQuestion(work) ? (last = { id: `work:${work.work_id}`, question: work.question!, choices: work.choices ?? [], recommended: work.recommended, todo: false }) : last;
    };
    const worker = () => workOf(first.workId)?.attempt_session_id;
    return (
      <View class={quick ? "" : S.inRow}>
        <QuestionBody quick={quick} question={question} links={props.links} onSaid={said}
          answer={(transport, _id, text) => props.sending(workAction(transport, first.workId!, "reply", { text }).then((result) => {
            if (result.admission === "uncertain") props.say("Sent, but Brain may not have it. Check the chat before you send it again.");
          }))}
          head={() => <RowHead source={() => (workOf(first.workId) ? workName(workOf(first.workId)!) : props.request().source)} onOpen={() => props.open.work(first.workId!)} end={() => <>
            <WorkerScreenButton worker={worker} />
            {close()}
          </>} />} />
      </View>
    );
  }
  const card = untracked(() => cardOfRequest(first));
  if (!card) return <View />;
  const brains = card.source === "Brain";
  return (
    <View>
      <OpenCard card={card} links={brains || first.where === "brain" ? props.links : undefined} connected={() => connection() === "connected"} notice={props.say} draft={first.where === "brain" ? brainDraft : undefined}
        row={{ end: close, onSealed: (sealed) => { const words = sealedWords(sealed); props.onLeave(words.mark, words.answer); } }}
        onSource={(source) => props.open.session(source.sourceWorkerId!)} onOpenTerminal={(workerId) => props.open.session(workerId)} openLabel="Open" />
      <If when={brains}><Button style={PRESS} activeStyle={PRESSED} testID="ask-show" onPress={() => props.onShowCard(first.key)} class={`${S.later} mx-2 mb-1 items-center justify-center self-start px-2 active:opacity-70 hover:opacity-80 focus-visible:ring-2 focus-visible:ring-ring`}>
          <Text class={`${S.laterText} text-muted-foreground`}>Show in chat</Text>
        </Button></If>
    </View>
  );
}

function RowHead(props: { source: () => string; onOpen?: () => void; end: () => JSX.Element }) {
  return (
    <View class="mb-1 min-h-[24px] flex-row items-center gap-2">
      <View class="min-w-0 flex-1 flex-row"><QuestionSource name={props.source} onOpen={props.onOpen} /></View>
      {props.end()}
    </View>
  );
}

/**
 * A Needs you row: what is asked, two lines at most, and a red tag. Whose it is is on the opened question; a row with
 * Approve keeps it as a second line, as that answers right there. Answer, as the row, opens the question in place; Open
 * leads to what has no answer here (a failed Session, a Trigger, a permission), named by what it is.
 */
function RequestRow(props: { request: () => TrayRequest; busy: boolean; selected?: boolean; last?: boolean; onApprove: () => void; onOpen: () => void }) {
  const r = props.request;
  const title = () => r().question ?? (r().ask !== undefined ? r().source : r().title);
  const whose = () => (r().question === undefined && r().ask !== undefined ? r().ask! : r().source);
  const line = () => (r().oneTap || r().question === undefined ? whose() : "");
  const tag = () => (r().oneTap ? "Approve" : r().opens || r().todo ? "Open" : "Answer");
  const mac = MacPane();
  const size = () => (mac ? `gap-[9px] overflow-hidden rounded-lg px-2 py-1 ${line() ? "min-h-[40px]" : "min-h-[34px]"}` : `gap-3.5 px-4 ${line() ? "min-h-[68px] py-3" : "min-h-[56px] py-2"}`);
  return (
    <Button style={PRESS} activeStyle={PRESSED} testID="tray-request" accessibilityLabel={`${title()}, ${whose()}`} selected={props.selected} onPress={props.onOpen} class={`${size()} flex-row items-center hover:bg-accent active:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2`}>
      <If when={props.selected}><SelectedWell /></If>
      <RowTile tile={(): TrayTile => (r().agent ? { kind: "agent", agent: r().agent!, flavor: r().flavor ?? "shell" } : r().todo ? { kind: "todo" } : r().kind === "trigger" ? { kind: "trigger" } : r().kind === "alert" ? { kind: "calendar" } : { kind: "brain" })} />
      <View class="min-w-0 flex-1">
        <Text testID="tray-request-title" class={`${mac ? "text-mac-row" : "text-body"} font-semibold line-clamp-2`}>{title()}</Text>
        <If when={line()}><Text testID="tray-request-line" class={`${mac ? "text-mac-small" : "text-sub"} text-muted-foreground line-clamp-1`}>{line()}</Text></If>
      </View>
      <Button style={PRESS} activeStyle={PRESSED} testID={r().oneTap ? "tray-approve" : tag() === "Open" ? "tray-open" : "tray-answer"} disabled={props.busy} hitSlop={mac ? 11 : 7} onPress={() => (r().oneTap ? props.onApprove() : props.onOpen())}
        class={`${mac ? "h-[22px] px-[9px]" : "h-[30px] px-3"} items-center justify-center rounded-full bg-seal active:opacity-70 ${props.busy ? "" : "disabled:opacity-40"} hover:opacity-90 focus-visible:ring-2 focus-visible:ring-ring`}>
        {/* SPEC §16.2 pattern 5, in a 30 pt pill: the 16 pt ring. The Mac's pane: 22 pt at 11.5 (win.css `.lp .pill`). */}
        <BusyLabel busy={props.busy} small label={tag()} tone="onSeal" testID="tray-request-ring">
          <Text class={`${mac ? "text-mac-small" : "text-caption"} font-semibold text-seal-foreground`}>{tag()}</Text>
        </BusyLabel>
      </Button>
      <If when={!(mac || props.selected || props.last)}><RowHair /></If>
    </Button>
  );
}
