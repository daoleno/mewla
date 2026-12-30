import { announce, cleanup, effect, keymap, platform, reduceMotion, Scroll, signal, Text, untracked, View, windowSize, type ScrollRef, type ViewRef } from "nsh";
import { Button, Carousel, CarouselContent, CarouselItem } from "nsh/base";
import { plainLine } from "../../core/calendar/model";
import { feedGallery } from "../../core/feed/columns";
import { feedReveal, feedSource, feedTalk, filmLength, type FeedCard, type FeedPicture, type FeedTalk } from "../../core/feed/feed";
import { motion } from "../../core/motion/tokens";
import { Composer, createComposerText } from "../chat/Composer";
import { chatTextLinks, LinkedText } from "../chat/LinkedText";
import { brainFiles } from "../chat/links";
import { PictureViewer } from "../chat/PictureViewer";
import { brainRows } from "../home/Home";
import { Icon, type IconName } from "../kit/Icon";
import { derived } from "../kit/derived";
import { EmptyState } from "../kit/kit";
import { PRESS, PRESSED } from "../kit/press";
import { Shimmer } from "../kit/Shimmer";
import { Toast } from "../kit/Toast";
import { isMacApp } from "../mac/app";
import { attachIncoming } from "../more/files/incoming";
import { createAttachmentUploads } from "../more/files/Pages";
import { brainChat, brainThread, connection, current } from "../session";
import { bottomBarInset } from "../shell/below";
import { HeaderAction } from "../shell/HeaderAction";
import { capsuleScrollTop, NavPage } from "../shell/NavPage";
import { FilmPlayer, playFilm, playing } from "./Film";
import { feed, feedNotice, feedPicture, heldCard, lessLike, openSource, readCard, saveCard, shareCard } from "./state";
import { Face, faceKey, PlayMark } from "./Tile";

const links = chatTextLinks(brainFiles((text) => feedNotice.set(text)));
/** The pictures take no more of the page than this: the title is in sight under them. */
const GALLERY_MOST = 0.62;

/**
 * One card on its own page: its pictures to swipe or its video, all of its words, where it is from, and what the person and Brain say
 * about it, with Brain's message box at the foot. Its picture grows out of the one in the stream and goes back into it.
 */
export function CardPage(props: { id: string; back: () => void; onTop: () => boolean }) {
  const card = () => heldCard(props.id) ?? null;
  const at = () => feed()?.rounds.find((round) => round.cards.some((one) => one.id === props.id))?.madeAt ?? "";
  const under = signal(0);
  const high = signal(0);
  /** What of it is left above the keyboard: the words end there. */
  const clear = signal(0);
  const wide = signal(0);
  const viewing = signal<string | null>(null);
  const pictures = () => (card() ? feedGallery(card()!).filter((one) => one !== card()!.film?.still) : []).map(({ path }, index, all) => ({ key: path, src: path, alt: all.length > 1 ? `Picture ${index + 1}` : "Picture" }));
  // Opened, it was read.
  effect(() => { if (feed()) untracked(() => readCard(props.id)); });
  effect(() => {
    if (!feedNotice()) return;
    const timer = setTimeout(() => feedNotice.set(""), motion.toast);
    return () => clearTimeout(timer);
  });
  cleanup(() => {
    feedNotice.set("");
    playing.set(null);
  });
  effect(() => {
    if (!props.onTop()) untracked(() => playing.set(null));
  });

  effect(() => {
    if (platform.desktop && props.onTop() && viewing() === null) keymap.bind("escape", () => props.back(), { when: "always" });
  });

  const talk = derived(() => feedTalk(brainRows(), props.id));
  const working = () => brainThread().conversation?.activity?.status === "running";
  // Asked, the question and what Brain says to it come into sight, until the person moves the page themselves.
  let page: ScrollRef | undefined;
  let y = 0;
  let newest: ViewRef | null = null;
  const asked = signal(false);
  let bringing: ReturnType<typeof setTimeout> | undefined;
  cleanup(() => clearTimeout(bringing));
  const bring = async () => {
    const [it, box] = await Promise.all([newest?.measure() ?? null, page?.measure() ?? null]);
    if (!it || !box) return;
    const top = it.pagePosition.y - box.pagePosition.y;
    const by = feedReveal({ top, bottom: top + it.bounds.size.height, from: capsuleScrollTop(), to: box.bounds.size.height - Math.max(untracked(under), bottomBarInset()) - 12, start: true });
    if (by) page?.scrollTo({ y: y + by, animated: !reduceMotion() });
  };
  effect(() => {
    if (!asked()) return;
    high(); under();
    const said = talk().at(-1)?.replies ?? [];
    clearTimeout(bringing);
    bringing = setTimeout(() => void bring().catch(() => {}), 80);
    if (!said.length || working()) return;
    asked.set(false);
    announce(plainLine(said.at(-1)!.text));
  });

  const text = createComposerText(() => null);
  const uploads = createAttachmentUploads();
  cleanup(() => uploads.dispose());
  const uploading = () => uploads.items().some((item) => item.status === "uploading" || item.status === "queued");
  const failed = (error: unknown) => feedNotice.set(error instanceof Error && error.message ? error.message : "Could not attach the file.");
  const send = (words: string): false | void => {
    const [about, chat] = [untracked(card), untracked(brainChat)];
    if (!about || !chat) return false;
    chat.send(words.trim(), untracked(() => uploads.ready()), { id: about.id, title: about.headline, card: true });
    asked.set(true);
  };

  const less = () => {
    const one = untracked(card);
    if (!one) return;
    void lessLike(one);
    // Its place in the stream says so, with the way back.
    if (!one.less) props.back();
  };
  const can = (): { id: string; icon: IconName; label: string; on?: boolean; run: () => void }[] => [
    { id: "save", icon: card()?.saved ? "bookmark-fill" : "bookmark", label: card()?.saved ? "Saved" : "Save", on: card()?.saved, run: () => { const one = untracked(card); if (one) void saveCard(one); } },
    { id: "share", icon: "share", label: "Share", run: () => { const one = untracked(card); if (one) void shareCard(one); } },
    { id: "less", icon: "remove-circle", label: "Less like this", on: card()?.less, run: less },
  ];
  return (
    <NavPage testID="feed-page" title="" capsuleUnder animation={reduceMotion() ? "fade" : "shared"}
      headerRight={<If when={card()}><View class="flex-row items-center">
        <Each of={can()} key={(one) => one.id}>{(one) => (
          <If when={isMacApp()} else={<Button testID={`feed-${one().id}`} accessibilityLabel={one().label} selected={one().on} onPress={() => untracked(one).run()} class="size-11 items-center justify-center rounded-full hover:bg-accent active:bg-accent focus-visible:ring-2 focus-visible:ring-ring"><Icon name={one().icon} size={22} tone="ink" /></Button>}>
            <HeaderAction testID={`feed-${one().id}`} label={one().label} icon={one().icon} onPress={() => untracked(one).run()} />
          </If>
        )}</Each>
      </View></If>}
      rail={can().map(({ id, icon, label, run }) => ({ id: `feed-${id}`, icon, label, onPress: run }))}>
      <View class="flex-1 bg-background" onLayout={({ bounds }) => { high.set(bounds.size.height); wide.set(bounds.size.width); }}>
        <If when={card()} else={<EmptyState testID="feed-gone" icon="reader" title={feed() ? "This card is gone" : "Reading the feed"} busy={!feed()} />}>
          <Scroll testID="feed-card-page" class="flex-1" onLayout={({ bounds }) => clear.set(bounds.size.height)} keyboardShouldPersistTaps="handled" ref={(node) => { page = node ?? undefined; }} onScroll={({ offset }) => { y = offset.y; }} scrollEventThrottle={32} onScrollDragStart={() => { clearTimeout(bringing); asked.set(false); }}
            contentStyle={{ paddingTop: capsuleScrollTop(), paddingBottom: 24 + Math.max(under(), bottomBarInset()) }}>
            <Gallery card={() => card()!} room={() => wide() || windowSize().width} most={() => (high() || windowSize().height) * GALLERY_MOST} onPicture={(path) => viewing.set(path)} />
            <View class="gap-2 px-4 pt-4">
              <View selectable class="gap-2">
                <Text role="header" class="text-title font-bold tracking-title text-foreground">{card()!.headline}</Text>
                <If when={card()!.why}><Text class="text-body text-foreground">{card()!.why}</Text></If>
              </View>
              <Source card={() => card()!} at={at} />
            </View>
            <If when={talk().length}><Talk talk={talk} working={working} newest={(node) => { newest = node; }} /></If>
          </Scroll>
        </If>
        <PictureViewer pictures={pictures} open={viewing} load={feedPicture} />
        <If when={feedNotice()}><View class="absolute left-4 right-4 items-center" style={{ bottom: 16 + Math.max(high() - clear(), 0) + Math.max(under(), bottomBarInset()), pointerEvents: "box-none" }}>
          <Toast testID="feed-toast" text={feedNotice()} onPress={() => feedNotice.set("")} />
        </View></If>
        <If when={card()}><Composer over={under} room={() => (clear() ? clear() - capsuleScrollTop() : undefined)} text={text} placeholder="Ask Brain" canSend={() => !uploading() && Boolean(brainChat())} onSend={send}
          attached={() => uploads.ready().length > 0} onFiles={(incoming) => void attachIncoming(uploads, incoming).catch(failed)} attach={{ uploads, enabled: () => connection() === "connected", onError: (message) => feedNotice.set(message) }}
          disabled={() => !current()} running={() => false} stopping={() => false} canStop={() => false} onStop={() => {}} active={props.onTop} /></If>
      </View>
    </NavPage>
  );
}

/** Where it is from and when it came; a press opens that page. */
function Source(props: { card: () => FeedCard; at: () => string }) {
  const from = () => feedSource(props.card(), props.at());
  return (
    <Button testID="feed-source" role="link" accessibilityLabel={`Open ${from().site}, ${from().when}`} onPress={() => openSource(untracked(props.card))} style={PRESS} activeStyle={PRESSED}
      class="min-h-[44px] flex-row items-center gap-1.5 self-start active:opacity-70 focus-visible:ring-2 focus-visible:ring-ring">
      <Text class="min-w-0 shrink text-sub font-semibold text-foreground line-clamp-1">{from().site}</Text>
      <Text class="shrink-0 text-sub text-muted-foreground">{from().when}</Text>
      <Icon name="open-external" size={16} tone="soft" />
    </Button>
  );
}

/** All there is to see, one beside the other at the height of the first: its page's video, then its pictures, whole. */
function Gallery(props: { card: () => FeedCard; room: () => number; most: () => number; onPicture: (path: string) => void }) {
  const film = () => props.card().film;
  const all = derived((): FeedPicture[] => feedGallery(props.card()));
  const height = () => (all().length ? Math.round(Math.min(props.most(), (props.room() * all()[0]!.height) / all()[0]!.width)) : 0);
  const shown = signal(0);
  const isFilm = (index: number) => index === 0 && film() !== null;
  const label = (index: number) => (isFilm(index) ? `Play the video${film()!.seconds ? `, ${filmLength(film()!.seconds)}` : ""}` : `Picture ${index + 1 - (film() ? 1 : 0)} of ${props.card().pictures.length}`);
  return (
    <If when={all().length}>
      <View testID="feed-gallery" class="w-full bg-tile" style={{ height: height() }}>
        <Carousel class="flex-1" index={shown()} accessibilityLabel="Pictures" onChange={({ index }) => { shown.set(index); if (index) playing.set(null); }}>
          <CarouselContent class="flex-1">
            <Each of={all()} key={(one) => one.path}>{(one: () => FeedPicture, index: () => number) => (
              <CarouselItem class="h-full w-full" accessibilityLabel={`${index() + 1} of ${all().length}`}>
                <If when={isFilm(index()) && playing() === props.card().id} else={
                  <Button testID={isFilm(index()) ? "feed-film" : "feed-picture"} accessibilityLabel={label(index())} onPress={() => (untracked(() => isFilm(index())) ? playFilm(untracked(props.card)) : props.onPicture(untracked(one).path))} class="h-full w-full p-0 active:opacity-90">
                    <View sharedElement={index() === 0 ? faceKey(props.card().id) : undefined} class="h-full w-full overflow-hidden bg-tile">
                      <Face path={() => (Math.abs(index() - shown()) <= 1 ? one().path : "")} fit="contain" />
                      <If when={isFilm(index())}><PlayMark seconds={film()!.seconds} /></If>
                    </View>
                  </Button>}>
                  <FilmPlayer card={props.card} />
                </If>
              </CarouselItem>
            )}</Each>
          </CarouselContent>
        </Carousel>
        <If when={all().length > 1}><View class="absolute bottom-2.5 left-0 right-0 flex-row items-center justify-center gap-1.5" style={{ pointerEvents: "none" }}>
          <View testID="feed-count" class="rounded-full bg-black/45 px-2.5 py-1"><Text class="text-micro font-semibold text-seal-foreground">{`${shown() + 1} / ${all().length}`}</Text></View>
        </View></If>
      </View>
    </If>
  );
}

/** What the person and Brain said about the card. */
function Talk(props: { talk: () => FeedTalk[]; working: () => boolean; newest: (node: ViewRef | null) => void }) {
  return (
    <View testID="feed-talk" class="mt-3 gap-2.5 border-t border-border px-4 pt-4">
      <Each of={props.talk()} key={(one) => one.id}>{(one: () => FeedTalk, index: () => number) => (
        <View ref={(node) => { if (untracked(index) === untracked(props.talk).length - 1) props.newest(node); }} class="gap-2.5">
          {/* A stop of its own for a screen reader, and so is each answer. */}
          <View testID="feed-talk-question" accessible accessibilityLabel={`You: ${[one().text, ...one().files].filter(Boolean).join(", ")}`} class="gap-2.5">
            <Each of={one().files} key={(_, at) => at}>{(file) => (
              <View testID="feed-talk-file" class="max-w-[85%] flex-row items-center gap-1.5 self-end">
                <Icon name="attach" size={14} tone="soft" />
                <Text class="shrink text-caption text-muted-foreground line-clamp-1">{file()}</Text>
              </View>
            )}</Each>
            <If when={one().text}><View class="max-w-[85%] self-end rounded-(--radius-bubble) bg-card px-4 py-3"><Text class="text-body text-foreground">{one().text}</Text></View></If>
          </View>
          <Each of={one().replies} key={(reply) => reply.id}>{(reply) => <View testID="feed-talk-answer" accessible><LinkedText text={reply().text} links={links} class="text-body text-foreground" /></View>}</Each>
          <If when={!one().replies.length && props.working() && index() === props.talk().length - 1}><Shimmer text={() => "Working"} class="text-sub" /></If>
        </View>
      )}</Each>
    </View>
  );
}
