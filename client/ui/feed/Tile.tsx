import { fontScale, Image, platform, Text, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { facePosition, feedFace, feedWhole, MORE, moreWords, WORDS, type FeedTile } from "../../core/feed/columns";
import { coverOf } from "../../core/feed/cover";
import { filmLength, type FeedCard, type FeedRow } from "../../core/feed/feed";
import { createPicture } from "../chat/ChatImage";
import { Icon as Mark } from "../icons/Icon";
import { Icon } from "../kit/Icon";
import { PRESS, PRESSED } from "../kit/press";
import { openCalendarItem } from "../shell/nav";
import { Cover } from "./Cover";
import { feedPicture, lessLike } from "./state";

type CardRow = Extract<FeedRow, { kind: "card" }>;
export type CardAction = { id: string; label: string; run: () => void };

/** What a card's picture grows out of, on its page (ui/feed/CardPage.tsx). */
export const faceKey = (card: string): string => `feed-face-${card}`;

/** A finger rests this long before the card's actions come. */
const HOLD_MS = 380;

/** A picture of a card, filling its place; the place is there before it. */
export function Face(props: { path: () => string; fit?: "cover" | "contain"; position?: () => string | undefined }) {
  const picture = createPicture(props.path, (path) => feedPicture(path));
  return <If when={picture.url()}><Image src={picture.url()!} onError={() => picture.fail()} accessibilityElementsHidden style={{ width: "100%", height: "100%", objectFit: props.fit ?? "cover", objectPosition: props.position?.() }} /></If>;
}

/** The play mark in the middle of a video's still, and how long it is. */
export function PlayMark(props: { seconds: number }) {
  return (
    <>
      <View class="absolute inset-0 items-center justify-center"><View class="size-14 items-center justify-center rounded-full bg-black/45"><Mark name="play" size={26} color="seal-foreground" /></View></View>
      <If when={props.seconds}><View class="absolute bottom-1.5 end-1.5 rounded-md bg-black/45 px-1.5 py-0.5"><Text class="text-micro font-semibold text-seal-foreground">{filmLength(props.seconds)}</Text></View></If>
    </>
  );
}

/**
 * A title, whole, however many lines it takes. It says how many those are: the columns counted them before anything was drawn, and
 * make room where this system's font broke them otherwise. A card that takes the seat of another has a title of its own, heard anew.
 */
function Title(props: { id: () => string; text: () => string; line: number; class: () => string; style?: object; onLines: (id: string, lines: number) => void }) {
  return (
    <Each of={[props.id()]} key={(id) => id}>{(id) => (
      <Text testID={`feed-title-${id()}`} class={props.class()} style={{ ...props.style, lineHeight: props.line }} onLayout={({ bounds }) => { if (bounds.size.height > 0) props.onLines(untracked(id), Math.max(1, Math.round(bounds.size.height / (props.line * untracked(fontScale))))); }}>{props.text()}</Text>
    )}</Each>
  );
}

/**
 * A card in the stream: its cover, and its whole title; all of its words and its whole pictures stand on its page. The cover is
 * a picture, whole, or without one the card's hook in large type (./Cover.tsx). That it is a video, is kept or
 * was talked about is a mark in the cover's corner. A press opens its page, a long one (a right click) its few actions.
 * The card clips nothing: the picture that goes back into it from its page would be cut at its edges.
 * Its size and place are the layout's (core/feed/columns.ts).
 */
export function CardTile(props: { tile: () => FeedTile; talked: () => boolean; actions: (card: FeedCard) => CardAction[]; onOpen: (card: FeedCard) => void; onMenu: (card: FeedCard) => void; onLines: (id: string, lines: number) => void }) {
  const row = () => props.tile().row as CardRow;
  const card = () => row().card;
  const face = () => feedFace(card());
  /** Too wide for any cover: all of it, on its own ground. */
  const whole = () => Boolean(face() && feedWhole(face()!));
  const words = () => (props.tile().spread ? WORDS.spread : WORDS.title);
  const spoken = () => [`${row().read ? "Already read. " : ""}${card().headline}.`, card().why, card().film ? "Video" : "", card().saved ? "Saved" : "", props.talked() ? "Talked about" : ""].filter(Boolean).join(" ");
  return (
    <If when={!card().less} else={
      <View testID={`feed-card-${card().id}`} class="flex-1 items-center justify-center gap-1 rounded-md border border-border px-3">
        <Text class="text-center text-caption text-muted-foreground">Less like this</Text>
        <Button testID={`feed-undo-${card().id}`} accessibilityLabel={`Undo less like: ${card().headline}`} onPress={() => void lessLike(untracked(card))} class="min-h-[44px] items-center justify-center px-4 active:opacity-70"><Text class="text-sub font-semibold text-foreground">Undo</Text></Button>
      </View>}>
      <View testID={`feed-card-${card().id}`} role="button" accessible accessibilityLabel={spoken()} accessibilityActions={props.actions(card()).map(({ id, label }) => ({ name: id, label }))}
        onAccessibilityAction={({ actionName }) => props.actions(untracked(card)).find((one) => one.id === actionName)?.run()}
        onPress={() => props.onOpen(untracked(card))} onLongPress={platform.desktop ? undefined : () => props.onMenu(untracked(card))} delayLongPress={HOLD_MS} onContextMenu={platform.desktop ? () => props.onMenu(untracked(card)) : undefined}
        style={PRESS} activeStyle={PRESSED} class="flex-1 rounded-md bg-card active:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">
        <View sharedElement={face() ? faceKey(card().id) : undefined} class="w-full overflow-hidden rounded-t-md bg-tile" style={{ height: props.tile().face, backgroundColor: whole() ? face()!.look?.ground || undefined : undefined }}>
          <If when={face()} else={<If when={props.tile().cover}><Cover cover={() => coverOf(card())} fit={() => props.tile().cover!} /></If>}>
            <Face path={() => face()?.path ?? ""} fit={whole() ? "contain" : "cover"} position={() => (face() ? facePosition(face()!, props.tile().width / props.tile().face) : undefined)} />
          </If>
        </View>
        {/* As quiet as a title is under its picture; once read, a shade softer. */}
        <Title id={() => props.tile().id} text={() => card().headline} line={words().line} onLines={props.onLines} class={() => `${props.tile().spread ? "font-semibold" : "text-sub"} ${row().read ? "text-foreground/80" : "text-foreground"}`} style={{ fontSize: words().size, marginTop: words().over, marginHorizontal: words().pad }} />
        <If when={props.talked() || card().saved || (card().film && face())}><View testID={`feed-marks-${card().id}`} class="absolute end-1.5 top-1.5 flex-row gap-1 rounded-full bg-black/45 px-1.5 py-1" style={{ pointerEvents: "none" }}>
          <If when={props.talked()}><Mark name="chat" size={13} color="seal-foreground" /></If>
          <If when={card().saved}><Mark name="bookmark-fill" size={13} color="seal-foreground" /></If>
          <If when={card().film}><Mark name="play" size={13} color="seal-foreground" /></If>
        </View></If>
      </View>
    </If>
  );
}

/** What of a scheduled action's result has no card: to its page. */
export function MoreTile(props: { tile: () => FeedTile; onLines: (id: string, lines: number) => void }) {
  const row = () => props.tile().row as Extract<FeedRow, { kind: "more" }>;
  return (
    <Button testID="feed-more" onPress={() => openCalendarItem(untracked(row).from.item, untracked(row).from.run)} style={PRESS} activeStyle={PRESSED} class="flex-1 flex-row items-center gap-1 rounded-md bg-card px-2.5 active:opacity-70 focus-visible:ring-2 focus-visible:ring-ring">
      <View class="min-w-0 flex-1"><Title id={() => props.tile().id} text={() => moreWords(row())} line={MORE.line} onLines={props.onLines} class={() => "text-caption text-foreground"} /></View>
      <Icon name="chevron-right" size={14} tone="faint" />
    </Button>
  );
}
