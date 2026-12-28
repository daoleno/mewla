import { Image, Text, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { feedForm, feedSourceLine, type FeedCard, type FeedTalk } from "../../core/feed/feed";
import { createPicture, type PictureLoader } from "../chat/ChatImage";
import { LinkedText, type TextLinks } from "../chat/LinkedText";
import { PRESS, PRESSED } from "../kit/press";
import { Shimmer } from "../kit/Shimmer";
import { ActionButton } from "../more/friends/parts";
import { lessLike, openSource, saveCard, shareCard } from "./state";

/** The width over the height a page's own picture is made for. */
const PICTURE_RATIO = 1.91;

/** A card's picture, cut to its place; its room is kept while it is read, and given back when there is none. */
function CardPicture(props: { card: () => FeedCard; load?: PictureLoader; class: string; ratio?: number }) {
  const picture = createPicture(() => props.card().picture, (path) => (path ? props.load?.(path) ?? Promise.resolve(null) : Promise.resolve(null)));
  return (
    <If when={props.card().picture && !picture.failed()}>
      <View class={`overflow-hidden rounded-(--radius-control) bg-muted ${props.class}`} style={props.ratio ? { aspectRatio: props.ratio } : undefined}>
        <If when={picture.url()}><Image testID="feed-picture" src={picture.url()!} onError={() => picture.fail()} accessibilityElementsHidden style={{ width: "100%", height: "100%", objectFit: "cover" }} /></If>
      </View>
    </If>
  );
}

/**
 * One thing in the stream, on the card Friends' posts have: its picture large over its words, its words alone, or a line of its own
 * (`feedForm`). A tap opens its page; what the person can do stands under it, and what they and Brain said about it too.
 */
export function StreamCard(props: { card: () => FeedCard; load?: PictureLoader; talk: () => FeedTalk[]; working: () => boolean; links: TextLinks; onDiscuss: (card: FeedCard) => void }) {
  const card = props.card;
  const form = () => feedForm(card());
  const source = () => <Text class="text-caption text-muted-foreground line-clamp-1">{feedSourceLine(card())}</Text>;
  return (
    <View testID={`feed-card-${untracked(card).id}`} class="mx-4 mb-3 rounded-(--radius-group) bg-card px-4 pb-3 pt-4">
      <If when={!card().less} else={
        <View class="-my-2 min-h-[44px] flex-row items-center">
          <Text class="flex-1 text-sub text-muted-foreground">Less like this</Text>
          <Button testID={`feed-undo-${untracked(card).id}`} onPress={() => void lessLike(untracked(card))} class="-mr-3 min-h-[44px] items-center justify-center px-3 active:opacity-70"><Text class="text-sub font-semibold text-foreground">Undo</Text></Button>
        </View>}>
        <>
          <Button testID={`feed-open-${untracked(card).id}`} role="link" accessibilityLabel={`${card().headline}. ${card().why ? `${card().why} ` : ""}${feedSourceLine(card())}`} onPress={() => openSource(untracked(card))} style={PRESS} activeStyle={PRESSED}
            class="w-full items-stretch justify-start gap-3 p-0 active:opacity-70 focus-visible:ring-2 focus-visible:ring-ring">
            <If when={form() === "small"} else={<>
              <If when={form() === "picture"}><CardPicture card={card} load={props.load} class="w-full" ratio={PICTURE_RATIO} /></If>
              <View class="w-full gap-1.5">
                <Text role="header" class="text-title font-bold tracking-title text-foreground">{card().headline}</Text>
                <Text class="text-body text-foreground">{card().why}</Text>
                {source()}
              </View>
            </>}>
              <View class="w-full flex-row gap-3.5">
                <View class="min-w-0 flex-1 gap-1.5">
                  <Text role="header" class="text-body font-semibold text-foreground">{card().headline}</Text>
                  {source()}
                </View>
                <CardPicture card={card} load={props.load} class="h-[72px] w-[92px]" />
              </View>
            </If>
          </Button>
          <View class="-mr-2 mt-3 flex-row items-center">
            <ActionButton soft testID={`feed-discuss-${untracked(card).id}`} icon="chat" label="Discuss" word="Discuss" onPress={() => props.onDiscuss(untracked(card))} />
            <View class="flex-1" />
            <ActionButton testID={`feed-save-${untracked(card).id}`} icon={card().saved ? "bookmark-fill" : "bookmark"} on={card().saved} label={card().saved ? "Saved" : "Save"} onPress={() => void saveCard(untracked(card))} />
            <ActionButton testID={`feed-share-${untracked(card).id}`} icon="share" label="Share" onPress={() => void shareCard(untracked(card))} />
            <ActionButton testID={`feed-less-${untracked(card).id}`} icon="remove-circle" label="Less like this" onPress={() => void lessLike(untracked(card))} />
          </View>
          <If when={props.talk().length}>
            <View testID={`feed-talk-${untracked(card).id}`} class="gap-2.5 pb-1 pt-3">
              <Each of={props.talk()} key={(one) => one.id}>{(one: () => FeedTalk, index: () => number) => (
                <>
                  <View class="max-w-[85%] self-end rounded-(--radius-bubble) bg-muted px-4 py-3"><Text class="text-body text-foreground">{one().text}</Text></View>
                  <Each of={one().replies} key={(reply) => reply.id}>{(reply) => <LinkedText text={reply().text} links={props.links} class="text-body text-foreground" />}</Each>
                  <If when={!one().replies.length && props.working() && index() === props.talk().length - 1}><Shimmer text={() => "Working"} class="text-sub" /></If>
                </>
              )}</Each>
            </View>
          </If>
        </>
      </If>
    </View>
  );
}
