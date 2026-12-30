import { Text, untracked, View, type ViewRef } from "nsh";
import { Button } from "nsh/base";
import { feedSource, type FeedCard, type FeedRow, type FeedTalk } from "../../core/feed/feed";
import { LinkedText, type TextLinks } from "../chat/LinkedText";
import { Icon, type IconName } from "../kit/Icon";
import { PRESS, PRESSED } from "../kit/press";
import { Shimmer } from "../kit/Shimmer";
import { FeedStrip } from "./Strip";
import { lessLike, openSource, saveCard, shareCard } from "./state";

type CardRow = Extract<FeedRow, { kind: "card" }>;

/** One of a card's small keys: the same four at the same place on every card. */
function Key(props: { testID: string; icon: IconName; label: string; on?: boolean; onPress: () => void }) {
  return (
    <Button testID={props.testID} accessibilityLabel={props.label} selected={props.on} onPress={props.onPress} class="size-11 items-center justify-center rounded-full active:opacity-60 hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring">
      <Icon name={props.icon} size={20} tone={props.on ? "ink" : "soft"} />
    </Button>
  );
}

/**
 * One thing in the stream, a post of its own with a hairline under it: where it is from and when it came, its headline, what it is and
 * means, what its page has to see, and what can be done with it. All of it always; read when the page was opened, its words are quiet.
 * A tap on the words opens its page, a tap on a picture that picture.
 */
export function StreamCard(props: { row: () => CardRow; now: () => number; room: () => number; talk: () => FeedTalk[]; working: () => boolean; links: TextLinks; onDiscuss: (card: FeedCard) => void; onPicture: (card: FeedCard, picture: string) => void; place: (at: "card" | "talk", node: ViewRef | null) => void }) {
  const card = () => props.row().card;
  const id = untracked(card).id;
  const from = () => feedSource(card(), props.row().at, props.now());
  const ink = () => (props.row().read ? "text-muted-foreground" : "text-foreground");
  const can = (): { name: string; label: string; run: () => void }[] => [
    { name: "discuss", label: "Discuss", run: () => props.onDiscuss(untracked(card)) },
    { name: "save", label: card().saved ? "Take out of Saved" : "Save", run: () => void saveCard(untracked(card)) },
    { name: "share", label: "Share", run: () => void shareCard(untracked(card)) },
    { name: "less", label: "Less like this", run: () => void lessLike(untracked(card)) },
  ];
  return (
    <View testID={`feed-card-${id}`} ref={(node) => props.place("card", node)} class="border-b border-border bg-card px-4">
      <If when={!card().less} else={
        <View class="min-h-[52px] flex-row items-center">
          <Text class="flex-1 text-sub text-muted-foreground">Less like this</Text>
          <Button testID={`feed-undo-${id}`} onPress={() => void lessLike(untracked(card))} class="-mr-3 min-h-[44px] items-center justify-center px-3 active:opacity-70"><Text class="text-sub font-semibold text-foreground">Undo</Text></Button>
        </View>}>
        <>
          <View testID={`feed-open-${id}`} role="link" accessible accessibilityLabel={[`${props.row().read ? "Already read. " : ""}${card().headline}.`, card().why, [from().site, from().when].filter(Boolean).join(" · ")].filter(Boolean).join(" ")}
            accessibilityActions={can().map(({ name, label }) => ({ name, label }))} onAccessibilityAction={({ actionName }) => untracked(can).find((one) => one.name === actionName)?.run()}
            onPress={() => openSource(untracked(card))} style={PRESS} activeStyle={PRESSED} class="w-full pt-3.5 active:opacity-70 focus-visible:ring-2 focus-visible:ring-ring">
            <View class="mb-1 flex-row">
              <Text class="shrink text-caption text-muted-foreground line-clamp-1">{from().site}</Text>
              <Text testID={`feed-when-${id}`} class="shrink-0 text-caption text-muted-foreground">{`${from().site && from().when ? " · " : ""}${from().when}`}</Text>
            </View>
            <Text role="header" class={`text-body font-semibold ${ink()}`}>{card().headline}</Text>
            <If when={card().why}><Text class={`mt-1 text-sub ${ink()}`}>{card().why}</Text></If>
          </View>
          <If when={card().film !== null || card().pictures.length > 0}><FeedStrip card={card} room={props.room} onOpen={(picture) => props.onPicture(untracked(card), picture)} /></If>
          <View class="-mx-3 flex-row items-center justify-between">
            <Key testID={`feed-discuss-${id}`} icon="chat" label="Discuss" onPress={() => props.onDiscuss(untracked(card))} />
            <Key testID={`feed-save-${id}`} icon={card().saved ? "bookmark-fill" : "bookmark"} on={card().saved} label={card().saved ? "Saved" : "Save"} onPress={() => void saveCard(untracked(card))} />
            <Key testID={`feed-share-${id}`} icon="share" label="Share" onPress={() => void shareCard(untracked(card))} />
            <Key testID={`feed-less-${id}`} icon="remove-circle" label="Less like this" onPress={() => void lessLike(untracked(card))} />
          </View>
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
  );
}
