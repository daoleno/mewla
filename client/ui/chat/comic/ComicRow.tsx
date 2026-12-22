import { computed, effect, Image, reduceMotion, signal, Text, untracked, View, type JSX } from "nsh";
import { Button, Carousel, CarouselContent, CarouselItem } from "nsh/base";
import { comicAlt, comicAsksMore, comicPages, type Comic, type ComicTake, type ComicTimelineItem } from "../../../core/comics/comic";
import { Icon, type IconName } from "../../icons/Icon";
import { density } from "../../kit/density";
import { PRESS, PRESSED } from "../../kit/press";
import { sidewaysScroller } from "../../kit/sideways";
import { PetSprite } from "../../pets/PetSprite";
import { petOrDefault, type Pet } from "../../pets/pets";
import { createPicture, type PictureLoader } from "../ChatImage";
import { pictureMenu } from "../pictureActions";
import { BrokenCrayon, Drawing, LIFT, PAPER, PENCIL, Thinking, WASH } from "./Paper";
import { askAgain, askDelete, askNext, askUndo, changingComic, sharingComic } from "./state";

/** What a comic's row may do: a past thread, or comics switched off, only shows it. */
export type ComicHandlers = { load?: PictureLoader; open?: (src: string) => void; live: () => boolean };

/** The ending each comic was left at, for this run of the app: a recycled cell opens where it was. */
const restedAt = new Map<string, number>();
/** The pages this app saw being drawn: their panels open one after another when the picture comes. */
const drawnHere = new Set<string>();

const pageKey = (comic: Comic, index: number) => `${comic.id}/${index}`;

/**
 * A comic in the thread: the agent's cat thinks and draws on the comic's own paper, the panels open one by one, and
 * beside it lies an empty sheet; going there draws another ending. Under it, Share and Change. A moment that is not for
 * laughing gets no paper, only the agent's words.
 */
export function ComicRow(props: { item: () => ComicTimelineItem; handlers: ComicHandlers }) {
  const comic = () => props.item().comic;
  const star = () => petOrDefault(comic().pet);
  const refused = computed(() => comic().state === "refused");
  return (
    <If when={refused()} else={<Pages comic={comic} star={star} handlers={props.handlers} />}>
      <View testID="comic-refused" class="flex-row items-center gap-3 px-4 py-1">
        <PetSprite state={() => "idle"} pet={star} size={56} mode="still" />
        <View selectable class="min-w-0 flex-1"><Text class="text-body text-foreground">{comic().say}</Text></View>
      </View>
    </If>
  );
}

function Pages(props: { comic: () => Comic; star: () => Pet; handlers: ComicHandlers }) {
  const comic = props.comic;
  const width = density() === "phone" ? 300 : 320;
  const pages = computed(() => comicPages(comic(), props.handlers.live()));
  const at = signal(untracked(() => restedAt.get(comic().id) ?? 0));
  // A recycled cell handed another comic opens at that one's own page.
  let shown = untracked(comic).id;
  effect(() => {
    const id = comic().id;
    if (id === shown) return;
    shown = id;
    untracked(() => at.set(restedAt.get(id) ?? 0));
  });
  const index = () => Math.min(at(), pages() - 1);
  const go = (to: number, person: boolean) => {
    const now = untracked(comic);
    restedAt.set(now.id, to);
    at.set(to);
    // The empty sheet: a person going there is what asks for another ending, which costs a picture. The carousel also
    // comes to rest somewhere else by itself when the window changes size; that asks for nothing.
    if (person && to === now.takes.length && comicAsksMore(now) && props.handlers.live()) void askNext(now);
  };
  // The finger that moved it, until a moment after the pages come to rest (`onChange` and `onDragEnd` come together).
  let dragged = false;
  let rest: ReturnType<typeof setTimeout> | undefined;
  const drag = (on: boolean) => {
    clearTimeout(rest);
    if (on) dragged = true;
    else rest = setTimeout(() => (dragged = false), 300);
  };
  // The room the thread gives it: a phone's to the screen's edge, a wide one's only as far as the next page peeks in.
  // Past the last page there is enough of it for every page to come to the start.
  const room = signal(0);
  const track = () => (room() > 0 && room() < width * 2 ? room() : width + 90);
  const several = () => pages() > 1;
  const scroller = sidewaysScroller(several);
  return (
    <View testID="comic" class="gap-2" onLayout={({ bounds }) => room.set(bounds.size.width)}>
      <Carousel index={index()} onDragStart={() => drag(true)} onDragEnd={() => drag(false)} accessibilityLabel="Comic" style={{ width: track() }}
        onChange={({ index: to }) => go(to, dragged)}>
        <CarouselContent ref={scroller} class="gap-2.5 pb-1 pl-4" style={{ paddingRight: Math.max(16, track() - width - 16) }}>
          <Each of={Array.from({ length: pages() }, (_, i) => i)} key={(i) => String(i)}>{(i) => (
            <CarouselItem style={{ width }} accessibilityLabel={i() < comic().takes.length ? `Ending ${i() + 1}` : "Another ending"}>
              <Page comic={comic} index={untracked(i)} star={props.star} width={width} handlers={props.handlers} onAsk={() => go(untracked(i), true)} />
            </CarouselItem>
          )}</Each>
        </CarouselContent>
      </Carousel>
      <Under comic={comic} index={index} pages={pages} star={props.star} go={(to) => go(to, false)} live={props.handlers.live} />
    </View>
  );
}

type Shown = "thinking" | "drawing" | "ready" | "broke" | "empty";
function shownOf(comic: Comic, index: number): Shown {
  if (comic.state !== "ready") return comic.state === "broke" ? "broke" : "thinking";
  return comic.takes[index]?.state ?? "empty";
}

function Page(props: { comic: () => Comic; index: number; star: () => Pet; width: number; handlers: ComicHandlers; onAsk: () => void }) {
  const { comic, index } = props;
  const take = () => comic().takes[index];
  const state = computed(() => shownOf(comic(), index));
  effect(() => {
    if (state() === "drawing" || state() === "thinking") drawnHere.add(pageKey(comic(), index));
  });
  const height = () => (comic().state === "broke" ? 212 : (props.width * 3) / 2);
  return (
    <View testID={`comic-page-${index}`} class="overflow-hidden rounded-lg shadow-[0_2px_10px_rgb(0_0_0_/_0.10)]" style={{ width: props.width, height: height(), backgroundColor: PAPER }}>
      <If when={state() === "thinking"}><Thinking id={() => pageKey(comic(), index)} pet={props.star} /></If>
      <If when={state() === "drawing"}><Drawing id={() => pageKey(comic(), index)} pet={props.star} width={props.width} crossed={index === 0 ? () => comic().crossed : undefined} /></If>
      <If when={state() === "ready"}><Picture comic={comic} index={index} take={() => take() ?? EMPTY} star={props.star} handlers={props.handlers} /></If>
      <If when={state() === "broke"}>
        <View testID="comic-broke" class="flex-1 items-center justify-center gap-4 px-6">
          <BrokenCrayon />
          <Text class="text-center text-body" style={{ color: PENCIL }}>{take()?.say || comic().say}</Text>
          <View class="flex-row items-center gap-2">
            <If when={props.handlers.live()}>
              <Button testID="comic-again" onPress={() => void askAgain(untracked(comic), index)} style={{ ...PRESS, backgroundColor: PENCIL }} activeStyle={PRESSED} class="min-h-[44px] items-center justify-center rounded-full px-5">
                <Text class="text-sub font-semibold" style={{ color: PAPER }}>Try again</Text>
              </Button>
            </If>
            {/* The whole comic goes, so only while it has no picture; with one, Share has Delete. */}
            <If when={!comic().takes.some((one) => one.state === "ready")}>
              <Button testID="comic-delete" onPress={() => void askDelete(untracked(comic))} style={PRESS} activeStyle={PRESSED} class="min-h-[44px] items-center justify-center rounded-full px-4">
                <Text class="text-sub font-semibold" style={{ color: PENCIL }}>Delete</Text>
              </Button>
            </If>
          </View>
        </View>
      </If>
      <If when={state() === "empty"}>
        <Button testID="comic-another" accessibilityLabel="Another ending" disabled={!props.handlers.live()} onPress={props.onAsk} class="flex-1 items-start justify-center p-0 pl-2">
          <PetSprite state={() => "idle"} pet={props.star} size={44} mode="still" />
        </Button>
      </If>
    </View>
  );
}

const EMPTY: ComicTake = { state: "ready", title: "", captions: [], picture: "", marked: "", say: "", asked: "", undo: false, note: "", again: false };
/** Where the four covers lie, and when each lifts: the last a breath later, because that is where the joke is. */
const COVERS = [{ left: 0, top: 0, at: 250 }, { left: 50, top: 0, at: 1200 }, { left: 0, top: 50, at: 2150 }, { left: 50, top: 50, at: 3650 }] as const;

function Picture(props: { comic: () => Comic; index: number; take: () => ComicTake; star: () => Pet; handlers: ComicHandlers }) {
  const take = props.take;
  const picture = createPicture(() => take().picture, props.handlers.load);
  // A changed line's picture takes the place of the last one, never an empty sheet between them.
  const url = signal<string | null>(null);
  let owner = "";
  effect(() => {
    const now = picture.url();
    const key = untracked(() => pageKey(props.comic(), props.index));
    if (now || key !== owner) url.set(now);
    owner = key;
  });
  const lifted = signal<number>(COVERS.length);
  const key = untracked(() => pageKey(props.comic(), props.index));
  if (drawnHere.has(key) && !untracked(reduceMotion)) lifted.set(0);
  drawnHere.delete(key);
  let timers: ReturnType<typeof setTimeout>[] = [];
  const stop = () => { timers.forEach(clearTimeout); timers = []; };
  effect(() => {
    if (!url() || untracked(lifted) > 0) return;
    timers = COVERS.map((cover, i) => setTimeout(() => lifted.set(i + 1), cover.at));
    return stop;
  });
  const press = () => {
    // The first tap opens every panel, the next the picture.
    if (untracked(lifted) < COVERS.length) return stop(), lifted.set(COVERS.length);
    props.handlers.open?.(untracked(take).picture);
  };
  return (
    <View class="flex-1">
      <If when={url()} else={<If when={picture.failed()}>
          <Button testID="comic-picture-retry" accessibilityLabel="Load the comic again" onPress={picture.retry} class="flex-1 items-center justify-center p-0"><Icon name="refresh" size={24} /></Button>
        </If>}>
        <View testID="comic-picture" role="button" accessible accessibilityLabel={comicAlt(take())} onPress={press} class="h-full w-full p-0"
          onLongPress={() => { const now = untracked(take); void pictureMenu({ src: now.marked, alt: comicAlt(now) }, props.handlers.load); }}>
          <Image src={url()!} accessibilityLabel={comicAlt(take())} onError={picture.fail} style={{ width: "100%", height: "100%", objectFit: "cover" }} />
        </View>
      </If>
      <If when={url()}>
        <View class="absolute inset-0" style={{ pointerEvents: "none" }}>
          {COVERS.map((cover, i) => (
            <View class="absolute" style={{ left: `${cover.left}%`, top: `${cover.top}%`, width: "50.2%", height: "50.2%", backgroundColor: PAPER, opacity: lifted() > i ? 0 : 1, ...LIFT }} />
          ))}
        </View>
      </If>
      <If when={take().asked}>
        <View testID="comic-changing" class="absolute inset-0 items-center justify-end pb-6" style={{ backgroundColor: WASH }}>
          <PetSprite state={() => "working"} pet={props.star} size={96} />
        </View>
      </If>
    </View>
  );
}

function Pill(props: { testID: string; icon: IconName; label: string; filled?: boolean; onPress: () => void }): JSX.Element {
  return (
    <Button testID={props.testID} onPress={props.onPress} style={PRESS} activeStyle={PRESSED}
      class={`group min-h-10 py-1 flex-row items-center gap-1.5 rounded-full px-3.5 hover:opacity-80 ${props.filled ? "bg-primary" : "bg-card"}`} hitSlop={2}>
      <Icon name={props.icon} size={18} color={props.filled ? "primary-foreground" : "foreground"} />
      <Text class={`text-sub font-semibold ${props.filled ? "text-primary-foreground" : "text-foreground"}`}>{props.label}</Text>
    </Button>
  );
}

/** Under the paper: what can be done with the ending shown, or what the cat is doing; and which of them it is. */
function Under(props: { comic: () => Comic; index: () => number; pages: () => number; star: () => Pet; go: (index: number) => void; live: () => boolean }) {
  const take = () => props.comic().takes[props.index()];
  const state = computed(() => shownOf(props.comic(), props.index()));
  const at = () => ({ comic: untracked(props.comic), take: untracked(props.index) });
  const doing = () => {
    const name = props.star().name;
    if (state() === "thinking") return `${name} is thinking`;
    if (state() === "drawing") return `${name} is drawing`;
    return take()?.asked ? `${name} is changing it` : "";
  };
  return (
    <View class="min-h-[40px] gap-1.5 px-4">
      <View class="min-h-[40px] flex-row flex-wrap items-center gap-2">
        <If when={doing()}><Text testID="comic-doing" class="text-sub text-muted-foreground">{doing()}</Text></If>
        <If when={state() === "ready" && !take()?.asked}>
          <Pill testID="comic-share" icon="share" label="Share" filled onPress={() => sharingComic.set(at())} />
          <If when={props.live()}>
            <Pill testID="comic-change" icon="edit" label="Change" onPress={() => changingComic.set(at())} />
            <If when={take()?.undo}><Pill testID="comic-undo" icon="undo" label="Undo" onPress={() => void askUndo(at().comic, at().take)} /></If>
          </If>
        </If>
        <If when={props.pages() > 1}>
          {/* One step for a hand without a swipe: around the endings and the empty sheet, which waits to be tapped. */}
          <Button testID="comic-dots" accessibilityLabel="Next ending" onPress={() => props.go((untracked(props.index) + 1) % untracked(props.pages))} class="h-11 min-w-11 flex-row items-center justify-center gap-2.5 p-0 px-2">
            <Each of={Array.from({ length: props.pages() }, (_, i) => i)} key={(i) => String(i)}>{(i) => (
              <View class={`size-1.5 rounded-full ${i() === props.index() ? "bg-foreground" : "bg-track"}`} />
            )}</Each>
          </Button>
        </If>
      </View>
      <If when={take()?.asked}><Text testID="comic-asked" class="max-w-[300px] text-sub text-muted-foreground line-clamp-2">{`“${take()?.asked ?? ""}”`}</Text></If>
      <If when={take()?.note && !take()?.asked}>
        <View class="max-w-[320px] flex-row items-center gap-1">
          <Text testID="comic-note" class="min-w-0 shrink text-sub text-muted-foreground">{take()?.note ?? ""}</Text>
          <If when={take()?.again && props.live()}>
            <Button testID="comic-change-again" onPress={() => void askAgain(at().comic, at().take)} style={PRESS} activeStyle={PRESSED} class="min-h-[44px] items-center justify-center rounded-full px-2.5">
              <Text class="text-sub font-semibold text-foreground">Try again</Text>
            </Button>
          </If>
        </View>
      </If>
    </View>
  );
}
