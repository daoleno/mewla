import { Image, platform, Text, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { feedFace, WORDS, type FeedTile } from "../../core/feed/columns";
import { filmLength, type FeedCard, type FeedRow } from "../../core/feed/feed";
import { createPicture } from "../chat/ChatImage";
import { Icon as Mark } from "../icons/Icon";
import { Icon } from "../kit/Icon";
import { PRESS, PRESSED } from "../kit/press";
import { openCalendarItem } from "../shell/nav";
import { feedPicture, lessLike } from "./state";

type CardRow = Extract<FeedRow, { kind: "card" }>;
export type CardAction = { id: string; label: string; run: () => void };

/** What a card's picture grows out of, on its page (ui/feed/CardPage.tsx). */
export const faceKey = (card: string): string => `feed-face-${card}`;

/** A finger rests this long before the card's actions come. */
const HOLD_MS = 380;

/** A picture of a card, filling its place; the place is there before it. */
export function Face(props: { path: () => string; fit?: "cover" | "contain" }) {
  const picture = createPicture(props.path, (path) => feedPicture(path));
  return <If when={picture.url()}><Image src={picture.url()!} onError={() => picture.fail()} accessibilityElementsHidden style={{ width: "100%", height: "100%", objectFit: props.fit ?? "cover" }} /></If>;
}

/** The play mark in the middle of a video's still, and how long it is. */
export function PlayMark(props: { seconds: number; small?: boolean }) {
  return (
    <>
      <View class="absolute inset-0 items-center justify-center"><View class={`${props.small ? "size-9" : "size-14"} items-center justify-center rounded-full bg-black/45`}><Mark name="play" size={props.small ? 18 : 26} color="seal-foreground" /></View></View>
      <If when={props.seconds}><View class="absolute bottom-1.5 end-1.5 rounded-md bg-black/45 px-1.5 py-0.5"><Text class="text-micro font-semibold text-seal-foreground">{filmLength(props.seconds)}</Text></View></If>
    </>
  );
}

/**
 * A card in the stream: its picture to the card's edges, its title and all of what it is; where it is from stands on its page. That it is
 * kept or was talked about is a mark in the cover's corner, so it takes no room of the words. Without a picture its headline is the
 * cover. A press opens its page, a long one (a right click) its few actions.
 * The card clips nothing: the picture that goes back into it from its page would be cut at its edges.
 * Its size and place are the layout's (core/feed/columns.ts); read when the page was opened, its words are quiet.
 */
export function CardTile(props: { tile: () => FeedTile; talked: () => boolean; actions: (card: FeedCard) => CardAction[]; onOpen: (card: FeedCard) => void; onMenu: (card: FeedCard) => void }) {
  const row = () => props.tile().row as CardRow;
  const card = () => row().card;
  const face = () => feedFace(card());
  const ink = () => (row().read ? "text-muted-foreground" : "text-foreground");
  const spoken = () => [`${row().read ? "Already read. " : ""}${card().headline}.`, card().why, card().film ? "Video" : "", card().saved ? "Saved" : "", props.talked() ? "Talked about" : ""].filter(Boolean).join(" ");
  return (
    <If when={!card().less} else={
      <View testID={`feed-card-${card().id}`} class="flex-1 items-center justify-center gap-1 rounded-xl border border-border px-3">
        <Text class="text-center text-caption text-muted-foreground">Less like this</Text>
        <Button testID={`feed-undo-${card().id}`} accessibilityLabel={`Undo less like: ${card().headline}`} onPress={() => void lessLike(untracked(card))} class="min-h-[44px] items-center justify-center px-4 active:opacity-70"><Text class="text-sub font-semibold text-foreground">Undo</Text></Button>
      </View>}>
      <View testID={`feed-card-${card().id}`} role="button" accessible accessibilityLabel={spoken()} accessibilityActions={props.actions(card()).map(({ id, label }) => ({ name: id, label }))}
        onAccessibilityAction={({ actionName }) => props.actions(untracked(card)).find((one) => one.id === actionName)?.run()}
        onPress={() => props.onOpen(untracked(card))} onLongPress={platform.desktop ? undefined : () => props.onMenu(untracked(card))} delayLongPress={HOLD_MS} onContextMenu={platform.desktop ? () => props.onMenu(untracked(card)) : undefined}
        style={PRESS} activeStyle={PRESSED} class="flex-1 rounded-xl bg-card active:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">
        <If when={face()} else={
          <View class={`justify-center bg-tile ${card().why ? "rounded-t-xl" : "rounded-xl"}`} style={{ height: props.tile().face, paddingHorizontal: WORDS.cover.pad }}>
            <Text class={`text-title font-semibold ${ink()}`} style={{ numberOfLines: props.tile().title }}>{card().headline}</Text>
          </View>}>
          <View sharedElement={faceKey(card().id)} class="w-full overflow-hidden rounded-t-xl bg-tile" style={{ height: props.tile().face }}>
            <Face path={() => face()?.path ?? ""} />
            <If when={card().film}><PlayMark small seconds={card().film!.seconds} /></If>
          </View>
        </If>
        <If when={face() || card().why}><View style={{ padding: WORDS.pad }}>
          <If when={face()}><Text class={`text-sub font-semibold ${ink()}`} style={{ numberOfLines: props.tile().title }}>{card().headline}</Text></If>
          <If when={card().why}><Text class="text-caption text-muted-foreground" style={{ numberOfLines: props.tile().why, marginTop: face() ? WORDS.gaps.why : 0 }}>{card().why}</Text></If>
        </View></If>
        <If when={props.talked() || card().saved}><View testID={`feed-marks-${card().id}`} class="absolute end-1.5 top-1.5 flex-row gap-1 rounded-full bg-black/45 px-1.5 py-1" style={{ pointerEvents: "none" }}>
          <If when={props.talked()}><Mark name="chat" size={13} color="seal-foreground" /></If>
          <If when={card().saved}><Mark name="bookmark-fill" size={13} color="seal-foreground" /></If>
        </View></If>
      </View>
    </If>
  );
}

/** What of a scheduled action's result has no card: to its page. */
export function MoreTile(props: { tile: () => FeedTile }) {
  const row = () => props.tile().row as Extract<FeedRow, { kind: "more" }>;
  return (
    <Button testID="feed-more" onPress={() => openCalendarItem(untracked(row).from.item, untracked(row).from.run)} style={PRESS} activeStyle={PRESSED} class="flex-1 flex-row items-center gap-1 rounded-xl bg-card px-2.5 active:opacity-70 focus-visible:ring-2 focus-visible:ring-ring">
      <Text class="min-w-0 flex-1 text-caption text-foreground line-clamp-2">{`${row().count} more in ${row().from.title}`}</Text>
      <Icon name="chevron-right" size={14} tone="faint" />
    </Button>
  );
}
