import { effect, lifecycle, openUrl, safeArea, signal, untracked, Video, View, type VideoRef } from "nsh";
import { Button, Dialog } from "nsh/base";
import type { FeedCard } from "../../core/feed/feed";
import { Icon } from "../icons/Icon";
import { feedNotice, openFilm } from "./state";

/** The card whose video plays in the stream: one at a time. */
export const playing = signal<string | null>(null);

/** A tap on a video: a file plays where it stands, with sound; YouTube's and Bilibili's open there, in their app where it is. */
export function playFilm(card: FeedCard): void {
  const film = card.film;
  if (!film) return;
  if (film.kind === "file") playing.set(card.id);
  else void openUrl(film.url).then(() => {}, () => feedNotice.set("Couldn't open the video."));
  openFilm(card);
}

/** The video playing in its place, and large by a tap on it; at its end, or when the app or the page is left, its still is back. */
export function FilmPlayer(props: { card: () => FeedCard }) {
  const large = signal(false);
  const paused = signal(false);
  let at = 0;
  let small: VideoRef | null = null;
  let wide: VideoRef | null = null;
  const src = () => props.card().film?.url ?? "";
  const stop = () => {
    large.set(false);
    if (untracked(playing) === untracked(props.card).id) playing.set(null);
  };
  const failed = () => {
    stop();
    // The page plays it when this does not.
    void openUrl(untracked(props.card).url).catch(() => feedNotice.set("Couldn't play the video."));
  };
  const back = () => {
    if (!untracked(large)) return;
    large.set(false);
    small?.seek(at);
  };
  effect(() => {
    if (lifecycle() === "background") untracked(() => paused.set(true));
  });
  return (
    <View class="flex-1" style={{ backgroundColor: "#000000" }}>
      <Video testID="feed-film-player" ref={(node) => { small = node; }} src={src()} paused={paused() || large()} class="absolute inset-0" accessibilityLabel="Video"
        onProgress={({ currentTime }) => { if (!untracked(large)) at = currentTime; }} onEnd={stop} onError={failed} />
      <Button testID="feed-film-large" accessibilityLabel="Full screen" onPress={() => large.set(true)} class="absolute inset-0" />
      <If when={paused()}><View class="absolute inset-0 items-center justify-center" style={{ pointerEvents: "box-none" }}>
        <Button testID="feed-film-play" accessibilityLabel="Play" onPress={() => paused.set(false)} class="size-14 items-center justify-center rounded-full bg-black/55 active:opacity-70"><Icon name="play" size={26} color="seal-foreground" /></Button>
      </View></If>
      <Button testID="feed-film-stop" accessibilityLabel="Stop the video" hitSlop={6} onPress={stop} class="absolute right-2 top-2 size-8 items-center justify-center rounded-full bg-black/55 active:opacity-70"><Icon name="close" size={16} color="seal-foreground" /></Button>
      <Dialog testID="feed-film-dialog" open={large()} presentation="fullScreen" animation="fade" onOpenChange={({ open }) => !open && back()} style={{ flex: 1, backgroundColor: "#000000" }}>
        <View class="flex-1">
          <Video ref={(node) => { wide = node; }} src={src()} controls paused={!large()} style={{ flex: 1 }} accessibilityLabel="Video" onLoad={() => wide?.seek(at)} onProgress={({ currentTime }) => { at = currentTime; }} onEnd={stop} />
          <View class="absolute left-0 right-0 top-0 flex-row px-3" style={{ paddingTop: safeArea().top + 8 }}>
            <Button hitSlop={2} testID="feed-film-close" accessibilityLabel="Close" onPress={back} class="size-10 items-center justify-center rounded-full bg-black/55 active:opacity-70"><Icon name="close" size={18} color="seal-foreground" /></Button>
          </View>
        </View>
      </Dialog>
    </View>
  );
}
