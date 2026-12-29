import { Image, Scroll, signal, Text, untracked, View } from "nsh";
import { Button } from "nsh/base";
import { feedStrip, filmLength, type FeedCard, type FeedPicture } from "../../core/feed/feed";
import { createPicture } from "../chat/ChatImage";
import { Icon } from "../icons/Icon";
import { sidewaysScroller } from "../kit/sideways";
import { FilmPlayer, playFilm, playing } from "./Film";
import { feedPicture } from "./state";

/** Read with the card; the others as the row is first moved. */
const AT_ONCE = 2;

/**
 * What a card has to see, under its words and out to the card's edge: its page's video, then its pictures, at one height and each in
 * its own shape (`feedStrip`). A picture opens large, the video plays where it stands; nothing of it loads before the tap.
 */
export function FeedStrip(props: { card: () => FeedCard; room: () => number; onOpen: (picture: string) => void }) {
  const film = () => props.card().film;
  const all = (): FeedPicture[] => [...(film() ? [film()!.still] : []), ...props.card().pictures];
  const sizes = () => feedStrip(all(), props.room());
  const moved = signal(false);
  const tile = (one: () => FeedPicture, index: () => number) => {
    const picture = createPicture(() => (moved() || index() < AT_ONCE ? one().path : ""), (path) => (path ? feedPicture(path) : new Promise<string | null>(() => {})));
    const isFilm = () => index() === 0 && film() !== null;
    const label = () => (isFilm() ? `Play the video${film()!.seconds ? `, ${filmLength(film()!.seconds)}` : ""}` : `Picture ${index() + 1 - (film() ? 1 : 0)} of ${props.card().pictures.length}`);
    return (
      <View class="overflow-hidden rounded-(--radius-control) bg-muted" style={{ width: sizes()[index()]?.width ?? 0, height: sizes()[index()]?.height ?? 0 }}>
        <If when={isFilm() && playing() === props.card().id} else={
          <Button testID={isFilm() ? "feed-film" : "feed-picture"} accessibilityLabel={label()} onPress={() => (untracked(isFilm) ? playFilm(untracked(props.card)) : props.onOpen(untracked(one).path))}
            class="h-full w-full p-0 active:opacity-80 focus-visible:ring-2 focus-visible:ring-ring">
            <If when={picture.url()}><Image src={picture.url()!} onError={() => picture.fail()} accessibilityElementsHidden style={{ width: "100%", height: "100%", objectFit: "cover" }} /></If>
            <If when={isFilm()}><View class="absolute inset-0 items-center justify-center">
              <View class="size-14 items-center justify-center rounded-full bg-black/55"><Icon name="play" size={26} color="seal-foreground" /></View>
            </View></If>
            <If when={isFilm() && film()!.seconds}><View class="absolute bottom-2 right-2 rounded-md bg-black/55 px-1.5 py-0.5"><Text class="text-caption font-semibold text-seal-foreground">{filmLength(film()!.seconds)}</Text></View></If>
          </Button>}>
          <FilmPlayer card={props.card} />
        </If>
      </View>
    );
  };
  return (
    <Scroll horizontal testID="feed-strip" ref={sidewaysScroller(() => all().length > 1)} scrollbar={false} scrollable={all().length > 1} onScrollDragStart={() => moved.set(true)} onScroll={() => moved.set(true)}
      class="-mx-4 mt-2.5 grow-0" contentClass="flex-row gap-2 px-4" keyboardShouldPersistTaps="handled">
      <Each of={all()} key={(one) => one.path}>{tile}</Each>
    </Scroll>
  );
}
