import { Image, Text, untracked, View, type ViewRef } from "nsh";
import { Button } from "nsh/base";
import { feedSource, feedSourceLine, type FeedCard, type FeedLabel, type FeedRow, type FeedTalk } from "../../core/feed/feed";
import { LYING_CANVAS } from "../../core/pets/lying";
import { LinkedText, type TextLinks } from "../chat/LinkedText";
import { Icon, type IconName } from "../kit/Icon";
import { Caption } from "../kit/kit";
import { PRESS, PRESSED } from "../kit/press";
import { Shimmer } from "../kit/Shimmer";
import { LYING_ART } from "../pets/lying";
import { pet } from "../pets/pets";
import { FeedStrip } from "./Strip";
import { lessLike, openSource, saveCard, shareCard } from "./state";

type CardRow = Extract<FeedRow, { kind: "card" }>;

/** What stands over a card that begins something: New, a day, or Earlier, where the cat has fallen asleep on what was read. */
function Label(props: { label: FeedLabel; dayOf: (at: string) => string }) {
  const title = () => (props.label.kind === "day" ? props.dayOf(props.label.at) : props.label.kind === "new" ? "New" : "Earlier");
  return (
    <View testID="feed-label" class="min-h-[44px] flex-row items-end px-4 pb-2 pt-5">
      <Caption role="header" inRow text={title()} />
      <If when={props.label.kind === "earlier"}><View class="flex-1" /></If>
    </View>
  );
}

/** One of a card's small keys: the same four at the same place on every card. */
function Key(props: { testID: string; icon: IconName; label: string; on?: boolean; onPress: () => void }) {
  return (
    <Button testID={props.testID} accessibilityLabel={props.label} selected={props.on} onPress={props.onPress} class="h-11 w-[42px] items-center justify-center rounded-full active:opacity-60 hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring">
      <Icon name={props.icon} size={20} tone={props.on ? "ink" : "soft"} />
    </Button>
  );
}

/**
 * One thing in the stream. The cards that follow one another are one surface with a hairline between them. All of it: its headline, what
 * it is and means whole, what its page has to see, and where it is from; read when the page was opened, its headline alone. A tap on the
 * words opens its page, a tap on a picture that picture. A long press (a computer's right button) opens a read one where it stands, and
 * shows a card without pictures what can be done with it, which one with pictures shows at once.
 */
export function StreamCard(props: { row: () => CardRow; opened: () => boolean; onToggle: () => void; onOpened: () => void; room: () => number; dayOf: (at: string) => string; talk: () => FeedTalk[]; working: () => boolean; links: TextLinks; onDiscuss: (card: FeedCard) => void; onPicture: (card: FeedCard, picture: string) => void; place: (at: "row" | "card" | "talk", node: ViewRef | null) => void }) {
  const card = () => props.row().card;
  const id = untracked(card).id;
  const small = () => props.row().look === "read" && !props.opened() && !props.talk().length;
  const sees = () => card().film !== null || card().pictures.length > 0;
  const keys = () => !small() && (sees() || props.opened() || props.talk().length > 0);
  const from = () => feedSource(card());
  const can = (): { name: string; label: string; run: () => void }[] => [
    { name: "discuss", label: "Discuss", run: () => props.onDiscuss(untracked(card)) },
    { name: "save", label: card().saved ? "Take out of Saved" : "Save", run: () => void saveCard(untracked(card)) },
    { name: "share", label: "Share", run: () => void shareCard(untracked(card)) },
    { name: "less", label: "Less like this", run: () => void lessLike(untracked(card)) },
  ];
  return (
    <View ref={(node) => props.place("row", node)}>
      <If when={props.row().label}>{(label) => <Label label={label()} dayOf={props.dayOf} />}</If>
      <View testID={`feed-card-${id}`} ref={(node) => props.place("card", node)} class={`mx-4 bg-card px-4 ${props.row().first ? "rounded-t-(--radius-group)" : ""} ${props.row().last ? "mb-3 rounded-b-(--radius-group)" : ""}`}>
        <If when={props.row().label?.kind === "earlier"}><SleepingCat /></If>
        <If when={!props.row().first}><View class="h-px bg-border" /></If>
        <If when={!card().less} else={
          <View class="min-h-[52px] flex-row items-center">
            <Text class="flex-1 text-sub text-muted-foreground">Less like this</Text>
            <Button testID={`feed-undo-${id}`} onPress={() => void lessLike(untracked(card))} class="-mr-3 min-h-[44px] items-center justify-center px-3 active:opacity-70"><Text class="text-sub font-semibold text-foreground">Undo</Text></Button>
          </View>}>
          <>
            <View testID={`feed-open-${id}`} role="link" accessible accessibilityLabel={`${card().headline}. ${card().why && !small() ? `${card().why} ` : ""}${feedSourceLine(card())}`} accessibilityHint={small() ? "Hold to read it here" : undefined}
              accessibilityState={props.row().look === "read" ? { expanded: !small() } : undefined}
              accessibilityActions={can().map(({ name, label }) => ({ name, label }))} onAccessibilityAction={({ actionName }) => untracked(can).find((one) => one.name === actionName)?.run()}
              onPress={() => { openSource(untracked(card)); props.onOpened(); }} onLongPress={props.onToggle} onContextMenu={props.onToggle} style={PRESS} activeStyle={PRESSED}
              class={`w-full active:opacity-70 focus-visible:ring-2 focus-visible:ring-ring ${small() ? "gap-0.5 py-2.5" : keys() ? "pt-3.5" : "pb-3.5 pt-3.5"}`}>
              <Text role="header" class={small() ? "text-[15px] leading-[20px] text-muted-foreground" : "text-body font-semibold leading-[23px] text-foreground"}>{card().headline}</Text>
              <If when={!small() && card().why}><Text class="mt-1 text-[15px] leading-[22px] text-foreground">{card().why}</Text></If>
              <If when={!keys()}><Source from={from} class={small() ? "" : "mt-1.5"} /></If>
            </View>
            <If when={!small() && sees()}><FeedStrip card={card} room={props.room} onOpen={(picture) => props.onPicture(untracked(card), picture)} /></If>
            <If when={keys()}><View class="-mr-[11px] flex-row items-center">
              <Source from={from} class="min-w-0 flex-1" />
              <Key testID={`feed-discuss-${id}`} icon="chat" label="Discuss" onPress={() => props.onDiscuss(untracked(card))} />
              <Key testID={`feed-save-${id}`} icon={card().saved ? "bookmark-fill" : "bookmark"} on={card().saved} label={card().saved ? "Saved" : "Save"} onPress={() => void saveCard(untracked(card))} />
              <Key testID={`feed-share-${id}`} icon="share" label="Share" onPress={() => void shareCard(untracked(card))} />
              <Key testID={`feed-less-${id}`} icon="remove-circle" label="Less like this" onPress={() => void lessLike(untracked(card))} />
            </View></If>
            <If when={props.talk().length}>
              <View testID={`feed-talk-${id}`} class="gap-2.5 pb-3.5 pt-1.5">
                <Each of={props.talk()} key={(one) => one.id}>{(one: () => FeedTalk, index: () => number) => (
                  <View ref={(node) => props.place("talk", node)} class="gap-2.5">
                    {/* A stop of its own for a screen reader, and so is each answer: together they were read in one breath with the card. */}
                    <View testID="feed-talk-question" accessible accessibilityLabel={`You: ${[one().text, ...one().files].filter(Boolean).join(", ")}`} class="gap-2.5">
                      <Each of={one().files} key={(_, at) => at}>{(file) => (
                        <View testID="feed-talk-file" class="max-w-[85%] flex-row items-center gap-1.5 self-end">
                          <Icon name="attach" size={14} tone="soft" />
                          <Text class="shrink text-caption text-muted-foreground line-clamp-1">{file()}</Text>
                        </View>
                      )}</Each>
                      <If when={one().text}><View class="max-w-[85%] self-end rounded-(--radius-bubble) bg-muted px-4 py-3"><Text class="text-body text-foreground">{one().text}</Text></View></If>
                    </View>
                    <Each of={one().replies} key={(reply) => reply.id}>{(reply) => <View testID="feed-talk-answer" accessible><LinkedText text={reply().text} links={props.links} class="text-body text-foreground" /></View>}</Each>
                    <If when={!one().replies.length && props.working() && index() === props.talk().length - 1}><Shimmer text={() => "Working"} class="text-sub" /></If>
                  </View>
                )}</Each>
              </View>
            </If>
          </>
        </If>
      </View>
    </View>
  );
}

/** Where it is from, cut where it must be, and the day its page gives, which never is. */
function Source(props: { from: () => { site: string; day: string }; class: string }) {
  return (
    <View class={`flex-row ${props.class}`}>
      <Text class="shrink text-caption text-muted-foreground line-clamp-1">{props.from().site}</Text>
      <If when={props.from().day}><Text class="shrink-0 text-caption text-muted-foreground">{`${props.from().site ? " · " : ""}${props.from().day}`}</Text></If>
    </View>
  );
}

/** The cat over the box, asleep on what was read (its drawing has the edge it lies on in it, core/pets/lying.ts). */
const CAT = 0.8;
function SleepingCat() {
  return (
    <View accessibilityElementsHidden importantForAccessibility="no-hide-descendants" class="absolute right-4" style={{ top: -LYING_CANVAS.edge * CAT, width: LYING_CANVAS.width * CAT, height: LYING_CANVAS.height * CAT, pointerEvents: "none" }}>
      <Image testID="feed-asleep" src={LYING_ART[pet().id]!.stills.rest} fadeDuration={0} style={{ width: "100%", height: "100%" }} />
    </View>
  );
}
