import { announce, cleanup, effect, keymap, lifecycle, List, platform, reduceMotion, Scroll, signal, Text, untracked, View, windowSize, type ListRef, type Signal, type ViewRef } from "nsh";
import { Button } from "nsh/base";
import { BackHandler } from "nsh/mobile";
import { feedLine, feedReveal, feedRows, feedTalk, readCards, type FeedCard, type FeedLine, type FeedRow, type FeedSaid } from "../../core/feed/feed";
import { plainLine } from "../../core/calendar/model";
import { motion } from "../../core/motion/tokens";
import { formatDateDividerLabel } from "../../core/timeline/dates";
import { Composer, composerEdits, createComposerText } from "../chat/Composer";
import { chatTextLinks } from "../chat/LinkedText";
import { brainFiles } from "../chat/links";
import { PictureViewer } from "../chat/PictureViewer";
import { brainRows } from "../home/Home";
import { Icon, type IconName } from "../kit/Icon";
import { derived } from "../kit/derived";
import { EmptyState } from "../kit/kit";
import { PRESS, PRESSED } from "../kit/press";
import { Shimmer } from "../kit/Shimmer";
import { Toast } from "../kit/Toast";
import { attachIncoming } from "../more/files/incoming";
import { createAttachmentUploads } from "../more/files/Pages";
import { personHere, personLooks } from "../person";
import { brainChat, brainThread, connection, current } from "../session";
import { bottomBarInset } from "../shell/below";
import { HeaderAction } from "../shell/HeaderAction";
import { capsuleScrollTop, NavPage } from "../shell/NavPage";
import { openCalendarItem, openPage } from "../shell/nav";
import { isMacApp } from "../mac/app";
import { AboutWorkChip } from "../work/AboutWork";
import { StreamCard } from "./Cards";
import { playing } from "./Film";
import { askAgain, feed, feedNotice, feedOn, feedPicture, feedPlace, readCard, sawRound, takeBack, tellFeed, tellRead } from "./state";

/** This near its start the stream is at its top. */
const TOP = 24;
const links = chatTextLinks(brainFiles((text) => feedNotice.set(text)));
/** Most of a card for a second: it was read. */
const VIEWED = { itemVisibleThreshold: 0.6, minimumViewTime: 1000 };
/** What of a card the stream is moved by: its row with what stands over it, itself, the last that was said about it. */
type Piece = "row" | "card" | "talk";
/** From the stream's edges to a card's words, both sides. */
const SIDES = 64;
/** Gone this long, a page still open is one opened anew: what was read meanwhile is small. */
const ANEW_MS = 30 * 60_000;
/** The label the thread uses for a day. */
const dayOf = (at: string) => formatDateDividerLabel(at) ?? "";

/**
 * The Feed (Labs): what the person's own agent found out in the world, newest on top, the days before it below. An ordinary
 * page of the app, opened by the cat on Brain's message box (ui/home/BoxCat.tsx). Everything is done where it stands: a
 * card is read, discussed with Brain, kept, shared or asked for less often without leaving the stream.
 */
export function FeedPage(props: { card?: string; back: () => void; onTop: () => boolean }) {
  const saved = signal(false);
  /** What the message box at the foot is for: words about a card, or what to bring more or less of; none without either. */
  const foot = signal<{ card: FeedCard } | "steer" | null>(null);
  const steer = () => foot.set(untracked(foot) === "steer" ? null : "steer");
  /** Asked for new things, until the computer has heard it. */
  const asking = signal(false);
  /** The pull lets go at once: what it asked for takes minutes, and the line on top tells of it. */
  const pulled = signal(false);
  const again = () => {
    asking.set(true);
    void askAgain().finally(() => asking.set(false));
  };
  const pull = () => {
    pulled.set(true);
    setTimeout(() => pulled.set(false), motion.dur.move);
    again();
  };
  const under = signal(0);
  /** The stream's own size: it ends at the keyboard. */
  const high = signal(0);
  const wide = signal(0);
  /** The picture shown large, and those it stands among: its card's. */
  const viewing = signal<string | null>(null);
  const looked = signal<FeedCard | null>(null);
  const pictures = () => (looked()?.pictures ?? []).map(({ path }, index, all) => ({ key: path, src: path, alt: all.length > 1 ? `Picture ${index + 1}` : "Picture" }));

  effect(() => {
    if (!feedNotice()) return;
    const timer = setTimeout(() => feedNotice.set(""), motion.toast);
    return () => clearTimeout(timer);
  });
  cleanup(() => feedNotice.set(""));
  onAndroidBack(() => {
    if (!untracked(props.onTop) || !untracked(foot)) return false;
    foot.set(null);
    return true;
  });
  effect(() => {
    if (platform.desktop && props.onTop() && !foot()) keymap.bind("escape", () => props.back(), { when: "always" });
  });

  // What comes while the person reads further down waits behind New on top, and so does the line: nothing moves what they read.
  const atTop = signal(true);
  const line = signal<FeedLine | null>(null);
  const waiting = signal<ReadonlySet<string>>(new Set());
  let known: ReadonlySet<string> | null = null;
  effect(() => {
    const now = feedLine(feed(), asking());
    const cards = feed()?.rounds.flatMap((round) => round.cards.map((card) => card.id)) ?? [];
    const top = atTop();
    untracked(() => {
      if (top) line.set(now);
      const held = known && !top ? new Set([...waiting(), ...cards.filter((id) => !known!.has(id))]) : new Set<string>();
      if (held.size || waiting().size) waiting.set(held);
      known = feed() ? new Set(cards) : null;
    });
  });
  const toTop = () => {
    atTop.set(true);
    setTimeout(() => list?.scrollToIndex({ index: 0, viewOffset: capsuleScrollTop(), animated: !reduceMotion() }), 0);
  };

  // How each card looks is settled when the page opens: reading one changes nothing under the person's eyes.
  const read = signal<ReadonlySet<string> | null>(untracked(feed) ? readCards(untracked(feed)) : null);
  let left = 0;
  effect(() => {
    if (feed() && !read()) read.set(readCards(untracked(feed)));
    const state = lifecycle();
    untracked(() => {
      if (state !== "active") left ||= Date.now();
      else {
        if (left && Date.now() - left > ANEW_MS) read.set(readCards(feed()));
        left = 0;
      }
    });
  });
  /** Cards opened where they stand, by a long press or by having been to their page. */
  const opened = signal<ReadonlySet<string>>(new Set());
  const open = (id: string, on: boolean) => {
    const now = new Set(untracked(opened));
    if (on) now.add(id);
    else now.delete(id);
    opened.set(now);
  };

  const rows = derived((): FeedRow[] => (feed()?.enabled ? feedRows(feed()!, { saved: saved(), dayOf, line: line(), waiting: waiting(), read: read() ?? undefined }) : []));
  let list: ListRef | undefined;
  // What stands on top is looked at once the page is; what comes while it is open too.
  effect(() => {
    const fresh = () => feed()?.rounds.filter((round) => !round.seen && !round.cards.some((card) => waiting().has(card.id))) ?? [];
    if (!fresh().length || lifecycle() !== "active" || !props.onTop()) return;
    // Once what came is sorted into what stands there and what waits.
    const soon = setTimeout(() => untracked(fresh).forEach(sawRound), 0);
    return () => clearTimeout(soon);
  });
  // A card that stood there for a second was read, and so were those passed on the way to it. Only while somebody looks.
  let from: number | null = null;
  let rested: string[] = [];
  const tellRested = () => {
    if (!rested.length || !personLooks() || untracked(lifecycle) !== "active" || !untracked(props.onTop)) return;
    rested.forEach(readCard);
    rested = [];
  };
  const stood = (seen: ReadonlySet<string>) => {
    const indexes = untracked(rows).flatMap((row, at) => (seen.has(row.id) ? [at] : []));
    if (!indexes.length || untracked(saved)) return;
    const [top, bottom] = [Math.min(...indexes), Math.max(...indexes)];
    from = Math.min(from ?? Math.max(0, start.index), top);
    rested.push(...untracked(rows).slice(0, bottom + 1).flatMap((row, at) => (row.kind === "card" && at >= from! && (at < top || indexes.includes(at)) ? [row.id] : [])));
    tellRested();
  };
  cleanup(() => {
    tellRead();
    playing.set(null);
  });
  // The page went under another, or the app away: the video stops.
  effect(() => {
    if (!props.onTop()) untracked(() => playing.set(null));
  });

  // Opened over a message about a card, or again while nothing newer stands on top: there, not at the start.
  const top = () => untracked(feed)?.rounds[0]?.id ?? "";
  const start = untracked(() => {
    const kept = feedPlace();
    const to = props.card ? { row: props.card, offset: 0 } : kept?.top === top() ? kept : null;
    return to ? { index: rows().findIndex((row) => row.id === to.row), offset: to.offset } : { index: -1, offset: 0 };
  });
  if (start.index > 0) atTop.set(false);
  let resting: ReturnType<typeof setTimeout> | undefined;
  cleanup(() => clearTimeout(resting));
  const moved = (y: number) => {
    personHere();
    tellRested();
    if (!untracked(saved)) atTop.set(y <= TOP);
    clearTimeout(resting);
    if (untracked(saved)) return;
    resting = setTimeout(() => void list?.measureScrollPosition().then((place) => {
      const row = place && untracked(rows)[place.index];
      if (row) feedPlace.set({ row: row.id, offset: place.offset, top: top() });
    }, () => {}), 120);
  };

  // What is asked about stays in sight: over the box and the keyboard while the question is written, then the question and what
  // Brain says to it as it comes, until the person moves the stream themselves.
  const places = new Map<string, ViewRef>();
  const asked = signal("");
  let bringing: ReturnType<typeof setTimeout> | undefined;
  cleanup(() => clearTimeout(bringing));
  const bring = async (card: string, part: "card" | "talk") => {
    const [row, it, box] = await Promise.all([places.get(`row:${card}`)?.measure() ?? null, places.get(`${part}:${card}`)?.measure() ?? null, list?.measure() ?? null]);
    const index = untracked(rows).findIndex((one) => one.id === card);
    if (!row || !it || !box || index < 0) return;
    const top = it.pagePosition.y - box.pagePosition.y;
    const by = feedReveal({ top, bottom: top + it.bounds.size.height, from: capsuleScrollTop(), to: box.bounds.size.height - Math.max(untracked(under), bottomBarInset()) - 12, start: part === "talk" });
    if (by) list?.scrollToIndex({ index, viewOffset: row.pagePosition.y - box.pagePosition.y - by, animated: true });
  };
  const bringSoon = (card: string, part: "card" | "talk") => {
    clearTimeout(bringing);
    bringing = setTimeout(() => void bring(card, part).catch(() => {}), 80);
  };
  effect(() => {
    const what = foot();
    if (!what || what === "steer") return;
    high(); under(); rows();
    bringSoon(what.card.id, "card");
  });
  effect(() => {
    const card = asked();
    if (!card || foot()) return;
    high(); rows();
    const said = feedTalk(brainRows(), card).at(-1)?.replies ?? [];
    bringSoon(card, "talk");
    if (!said.length || brainThread().conversation?.activity?.status === "running") return;
    asked.set("");
    // A screen reader is at the page's start again, the box having gone: it says the answer, not where to look for it.
    announce(plainLine(said.at(-1)!.text));
  });

  const action = (id: string, icon: IconName, label: string, onPress: () => void) => (
    <If when={isMacApp()} else={<Button testID={`feed-${id}`} accessibilityLabel={label} onPress={onPress} class="size-11 items-center justify-center rounded-full hover:bg-accent active:bg-accent focus-visible:ring-2 focus-visible:ring-ring"><Icon name={icon} size={22} tone="ink" /></Button>}>
      <HeaderAction testID={`feed-${id}`} label={label} icon={icon} onPress={onPress} />
    </If>
  );
  const keep = () => ({ icon: (saved() ? "bookmark-fill" : "bookmark") as IconName, label: saved() ? "All of it" : "Saved", onPress: () => saved.set(!untracked(saved)) });
  return (
    <NavPage testID="feed" title={saved() ? "Saved" : "Feed"} capsuleUnder
      headerRight={<If when={feed()?.enabled}><View class="flex-row items-center">
        <If when={platform.desktop && !saved()}>{action("again", "refresh", "Look again", again)}</If>
        {action("saved", keep().icon, keep().label, keep().onPress)}
        {action("steer", "options", "More or less of", steer)}
      </View></If>}
      rail={[{ id: "feed-saved", ...keep() }, { id: "feed-steer", icon: "options", label: "More or less of", onPress: steer }]}>
      <View class="flex-1 bg-background">
        <List testID="feed-list" class="flex-1 bg-background" keyboardShouldPersistTaps="handled" each={rows()} keyExtractor={(row) => row.id} onScrollDragStart={() => { clearTimeout(bringing); asked.set(""); }} ref={(node) => {
          list = node ?? undefined;
          if (node && (start.index > 0 || start.offset > 0)) setTimeout(() => list?.scrollToIndex({ index: Math.max(0, start.index), viewOffset: props.card ? capsuleScrollTop() + 12 : -start.offset, animated: false }), 0);
        }}
          contentStyle={{ paddingTop: capsuleScrollTop(), paddingBottom: 24 + Math.max(under(), bottomBarInset()) }}
          refreshing={pulled()} onRefresh={saved() || !feed()?.enabled ? undefined : pull}
          onViewableItemsChange={({ viewableItems }) => stood(new Set(viewableItems.map((one) => one.key)))} viewabilityConfig={VIEWED}
          onLayout={({ bounds }) => { high.set(bounds.size.height); wide.set(bounds.size.width); }} onScroll={({ offset }) => moved(offset.y)} scrollEventThrottle={64}
          empty={() => <Empty saved={saved()} again={again} />}>
          {(cell) => <Each of={[cell()]} key={(one) => one.id}>{(row) => <Row row={row} again={again} opened={() => opened().has(row().id)} open={open} room={() => (wide() || windowSize().width) - SIDES} onDiscuss={(card) => foot.set({ card })} onPicture={(card, picture) => { looked.set(card); viewing.set(picture); }} place={(at, node) => {
            const key = `${at}:${untracked(row).id}`;
            if (node) places.set(key, node);
            else places.delete(key);
          }} />}</Each>}
        </List>
        <PictureViewer pictures={pictures} open={viewing} load={feedPicture} />
        <If when={waiting().size > 0 && !saved()}><View class="absolute left-4 right-4 items-center" style={{ top: capsuleScrollTop() + 8, pointerEvents: "box-none" }}>
          <Button testID="feed-new" accessibilityLabel="New in the Feed, to the top" hitSlop={4} onPress={toTop} style={PRESS} activeStyle={PRESSED} class="min-h-[36px] flex-row items-center gap-1.5 rounded-full bg-foreground px-3.5 focus-visible:ring-2 focus-visible:ring-ring">
            <Icon name="arrow-up" size={16} tone="canvas" />
            <Text class="text-sub font-semibold text-background">New</Text>
          </Button>
        </View></If>
        <If when={feedNotice()}><View class="absolute left-4 right-4 items-center" style={{ bottom: 16 + Math.max(under(), bottomBarInset()), pointerEvents: "box-none" }}>
          <Toast testID="feed-toast" text={feedNotice()} onPress={() => feedNotice.set("")} />
        </View></If>
        <Each of={foot() ? [foot()!] : []} key={(what) => (what === "steer" ? what : what.card.id)}>{(what) => (
          <Foot card={() => { const now = what(); return now === "steer" ? null : now.card; }} close={() => foot.set(null)} onAsked={(card) => asked.set(card)} over={under} room={() => (high() ? high() - capsuleScrollTop() : undefined)} active={props.onTop} />
        )}</Each>
      </View>
    </NavPage>
  );
}

/** Android's Back while the page lives; a browser has its own back (NSH's web runtime has no `BackHandler.on`). */
function onAndroidBack(listener: () => boolean): void {
  if (platform.os === "web") return;
  cleanup(BackHandler.on("press", listener));
}

/** Nothing in the stream: it is read, it is off here, nothing is kept, or the last look came to nothing. */
function Empty(props: { saved: boolean; again: () => void }) {
  return (
    <If when={feed()} else={<If when={feedOn()} else={<Off />}><EmptyState busy title="Reading the feed" testID="feed-reading" /></If>}>
      <If when={feed()!.enabled} else={<Off />}>
        <If when={!props.saved} else={<EmptyState testID="feed-none" icon="bookmark" title="Nothing saved" />}>
          <If when={feed()!.trouble} else={<EmptyState testID="feed-none" icon="reader" title="Nothing here yet" action="Look now" onAction={props.again} />}>
            <EmptyState testID="feed-trouble" icon="alert-circle" title="Nothing here yet" detail={feed()!.trouble} action="Try again" onAction={props.again} />
          </If>
        </If>
      </If>
    </If>
  );
}

const Off = () => <EmptyState testID="feed-off" icon="reader" title="Feed is off" action="Open Labs" onAction={() => openPage({ name: "settings" })} />;

function Row(props: { row: () => FeedRow; again: () => void; opened: () => boolean; open: (id: string, on: boolean) => void; room: () => number; onDiscuss: (card: FeedCard) => void; onPicture: (card: FeedCard, picture: string) => void; place: (at: Piece, node: ViewRef | null) => void }) {
  const card = () => (props.row().kind === "card" ? (props.row() as Extract<FeedRow, { kind: "card" }>) : null);
  const more = () => (props.row().kind === "more" ? (props.row() as Extract<FeedRow, { kind: "more" }>) : null);
  return (
    <If when={card()} else={<If when={more()} else={
      <TopLine line={() => (props.row() as Extract<FeedRow, { kind: "line" }>).line} again={props.again} />}>{(row) => <Button testID="feed-more" onPress={() => openCalendarItem(untracked(row).from.item, untracked(row).from.run)} style={PRESS} activeStyle={PRESSED} class="mx-4 mb-3 min-h-[44px] flex-row items-center justify-between rounded-(--radius-group) bg-card px-4 active:opacity-70 focus-visible:ring-2 focus-visible:ring-ring">
        <Text class="flex-1 text-sub text-foreground line-clamp-1">{`${row().count} more in ${row().from.title}`}</Text>
        <Icon name="chevron-right" size={16} tone="faint" />
      </Button>}</If>}>{(row) => {
      const id = () => untracked(row).id;
      return <StreamCard row={row} opened={props.opened} onToggle={() => props.open(id(), !untracked(props.opened))} onOpened={() => props.open(id(), true)} room={props.room} dayOf={dayOf}
        talk={() => feedTalk(brainRows(), row().id)} working={() => brainThread().conversation?.activity?.status === "running"} links={links} onDiscuss={props.onDiscuss} onPicture={props.onPicture} place={props.place} />;
    }}</If>
  );
}

/** One calm line over the stream: it looks, it found nothing new, or what went wrong. */
function TopLine(props: { line: () => FeedLine; again: () => void }) {
  return (
    <View testID="feed-line" accessibilityLiveRegion="polite" class="min-h-[44px] flex-row items-center justify-center gap-1 px-5 pt-2">
      <If when={props.line().state === "looking"} else={<Text class="shrink text-sub text-muted-foreground">{props.line().text}</Text>}><Shimmer text={() => props.line().text} class="text-sub" /></If>
      <If when={props.line().state === "trouble"}><Button testID="feed-line-again" onPress={props.again} class="min-h-[44px] items-center justify-center px-3 active:opacity-70"><Text class="text-sub font-semibold text-foreground">Try again</Text></Button></If>
    </View>
  );
}

/** The wishes shown at once, about four and a half, or as many as a low screen has room for: the rest scroll. */
const SAID_HEIGHT = 244;

/** Brain's message box at the page's foot, with the card on it, or for what to bring more or less of with what was said before. */
function Foot(props: { card: () => FeedCard | null; close: () => void; onAsked: (card: string) => void; over: Signal<number>; room: () => number | undefined; active: () => boolean }) {
  const text = createComposerText(() => null);
  composerEdits.set(text, { open: () => true, cancel: props.close });
  const busy = signal(false);
  // A question about a card takes files as Brain's own box does; a wish is words.
  const uploads = untracked(props.card) ? createAttachmentUploads() : null;
  cleanup(() => uploads?.dispose());
  const uploading = () => Boolean(uploads?.items().some((item) => item.status === "uploading" || item.status === "queued"));
  const failed = (error: unknown) => feedNotice.set(error instanceof Error && error.message ? error.message : "Could not attach the file.");
  /** The wish being said another way, until the box is empty or the wish gone. */
  const changing = signal<FeedSaid | null>(null);
  effect(() => {
    const one = changing();
    if (!one) return;
    const there = feed()?.said.some((said) => said.at === one.at);
    if (text.text() && there) return;
    changing.set(null);
    if (untracked(text.text) === one.text) text.set("");
  });
  const send = (words: string): false | void => {
    const card = untracked(props.card);
    if (card) {
      const chat = untracked(brainChat);
      if (!chat) return false;
      chat.send(words.trim(), untracked(() => uploads?.ready() ?? []), { id: card.id, title: card.headline, card: true });
      props.onAsked(card.id);
      props.close();
      return;
    }
    busy.set(true);
    void tellFeed(words.trim(), untracked(changing)?.at).then((kept) => {
      busy.set(false);
      if (kept) text.clear();
    });
    return false;
  };
  const about = () => {
    const card = props.card();
    return card ? { id: card.id, title: card.headline, card: true as const } : null;
  };
  return (
    <Composer over={props.over} room={props.room} text={text} autoFocus placeholder={() => (about() ? "Ask Brain" : "More of, less of…")}
      canSend={() => !busy() && !uploading() && (about() ? Boolean(brainChat()) : connection() === "connected")} onSend={send}
      attached={() => (uploads?.ready().length ?? 0) > 0} onFiles={uploads ? (incoming) => void attachIncoming(uploads, incoming).catch(failed) : undefined}
      attach={uploads ? { uploads, enabled: () => connection() === "connected", onError: (message) => feedNotice.set(message) } : undefined}
      disabled={() => !current()} running={() => false} stopping={() => false} canStop={() => false} onStop={() => {}} active={props.active}>
      <If when={about()} else={<Said close={props.close} changing={() => changing()?.at} onChange={(one) => { text.set(one.text); changing.set(one); }} />}>{(work) => <AboutWorkChip wide work={work} onRemove={props.close} />}</If>
    </Composer>
  );
}

/** What the person said about the feed, and what Brain learned of their taste and from what, the latest first: a tap says one another way, its × takes it back. */
function Said(props: { close: () => void; changing: () => string | undefined; onChange: (one: FeedSaid) => void }) {
  return (
    <View testID="feed-said-list" class="mb-2 min-h-0 shrink overflow-hidden rounded-(--radius-group) border border-border bg-sheet-surface">
      <View class="flex-row items-center pl-4">
        <Text class="flex-1 text-sub font-semibold text-foreground">More or less of</Text>
        <Button testID="feed-steer-close" accessibilityLabel="Close" onPress={props.close} class="size-11 items-center justify-center active:opacity-70"><Icon name="close" size={16} tone="soft" /></Button>
      </View>
      <Scroll keyboardShouldPersistTaps="always" class="min-h-0 shrink" style={{ maxHeight: SAID_HEIGHT }}>
        <Each of={(feed()?.said ?? []).toReversed()} key={(one) => one.at}>{(one) => (
          <View testID="feed-said" class={`min-h-[44px] flex-row items-center border-t border-border pl-4 ${props.changing() === one().at ? "bg-accent" : ""}`}>
            <Button testID="feed-said-change" accessibilityLabel={`Change: ${one().text}`} onPress={() => props.onChange(untracked(one))} style={PRESS} activeStyle={PRESSED} class="min-w-0 flex-1 gap-0.5 py-2.5 active:opacity-70">
              <Text class="text-body text-foreground">{one().text}</Text>
            </Button>
            <Button testID="feed-unsay" accessibilityLabel={`Take back: ${one().text}`} onPress={() => void takeBack(untracked(one).at)} class="size-11 items-center justify-center active:opacity-70"><Icon name="close" size={16} tone="soft" /></Button>
          </View>
        )}</Each>
      </Scroll>
    </View>
  );
}
