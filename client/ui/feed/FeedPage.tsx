import { announce, cleanup, effect, keymap, lifecycle, List, platform, Scroll, signal, Text, untracked, View, type ListRef, type Signal, type ViewRef } from "nsh";
import { Button } from "nsh/base";
import { BackHandler } from "nsh/mobile";
import { feedNearEnd, feedReveal, feedRows, feedTalk, type FeedCard, type FeedRow, type FeedSaid } from "../../core/feed/feed";
import { plainLine } from "../../core/calendar/model";
import { motion } from "../../core/motion/tokens";
import { formatDateDividerLabel } from "../../core/timeline/dates";
import { Composer, composerEdits, createComposerText } from "../chat/Composer";
import { chatTextLinks } from "../chat/LinkedText";
import { brainFiles } from "../chat/links";
import { brainPicture, brainRows } from "../home/Home";
import { Icon, type IconName } from "../kit/Icon";
import { derived } from "../kit/derived";
import { EmptyState, SectionLabel } from "../kit/kit";
import { PRESS, PRESSED } from "../kit/press";
import { Toast } from "../kit/Toast";
import { attachIncoming } from "../more/files/incoming";
import { createAttachmentUploads } from "../more/files/Pages";
import { PetSprite } from "../pets/PetSprite";
import { brainChat, brainThread, connection, current } from "../session";
import { bottomBarInset } from "../shell/below";
import { HeaderAction } from "../shell/HeaderAction";
import { capsuleScrollTop, NavPage } from "../shell/NavPage";
import { openCalendarItem, openPage } from "../shell/nav";
import { isMacApp } from "../mac/app";
import { AboutWorkChip } from "../work/AboutWork";
import { StreamCard } from "./Cards";
import { askAgain, askMore, feed, feedNotice, feedOn, feedPlace, sawRound, takeBack, tellFeed } from "./state";

const links = chatTextLinks(brainFiles((text) => feedNotice.set(text)));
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
  const looking = signal(false);
  const again = () => {
    looking.set(true);
    void askAgain().finally(() => looking.set(false));
  };
  const under = signal(0);
  /** The stream's own height: it ends at the keyboard. */
  const high = signal(0);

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

  const rows = derived((): FeedRow[] => (feed()?.enabled ? feedRows(feed()!, { saved: saved(), dayOf }) : []));
  let list: ListRef | undefined;
  let visible: ReadonlySet<string> = new Set();
  /** The rounds there when the person last scrolled: the next is asked for only by going on from one of them, never by opening the page on a tall screen or by a round that comes while they rest. */
  let passed: ReadonlySet<string> = new Set();
  // What stands on top is looked at once the page is; what comes while it is open too.
  effect(() => {
    const fresh = feed()?.rounds.filter((round) => !round.seen && !round.follows) ?? [];
    if (lifecycle() === "active" && props.onTop()) untracked(() => fresh.forEach((round) => sawRound(round.id)));
  });
  const nearEnd = () => {
    const from = untracked(saved) ? null : feedNearEnd(untracked(feed), visible);
    if (from && passed.has(from)) askMore(from);
  };
  // Opened over a message about a card, or again while nothing newer stands on top: there, not at the start.
  const top = () => untracked(feed)?.rounds[0]?.id ?? "";
  const start = untracked(() => {
    const kept = feedPlace();
    const to = props.card ? { row: props.card, offset: 0 } : kept?.top === top() ? kept : null;
    return to ? { index: rows().findIndex((row) => row.id === to.row), offset: to.offset } : { index: -1, offset: 0 };
  });
  let at = -1;
  let resting: ReturnType<typeof setTimeout> | undefined;
  cleanup(() => clearTimeout(resting));
  const moved = (y: number) => {
    if (at >= 0 && Math.abs(y - at) > 4 && Date.now() > settled) {
      passed = new Set(untracked(feed)?.rounds.map((round) => round.id));
      nearEnd();
    }
    at = y;
    clearTimeout(resting);
    if (untracked(saved)) return;
    resting = setTimeout(() => void list?.measureScrollPosition().then((place) => {
      const row = place && untracked(rows)[place.index];
      if (row) feedPlace.set({ row: row.id, offset: place.offset, top: top() });
    }, () => {}), 120);
  };
  const settled = Date.now() + 400;

  // What is asked about stays in sight: over the box and the keyboard while the question is written, then the question and what
  // Brain says to it as it comes, until the person moves the stream themselves.
  const places = new Map<string, ViewRef>();
  const asked = signal("");
  let bringing: ReturnType<typeof setTimeout> | undefined;
  cleanup(() => clearTimeout(bringing));
  const bring = async (card: string, part: "card" | "talk") => {
    const [row, it, box] = await Promise.all([places.get(`card:${card}`)?.measure() ?? null, places.get(`${part}:${card}`)?.measure() ?? null, list?.measure() ?? null]);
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
          refreshing={looking()} onRefresh={saved() || !feed()?.enabled ? undefined : again}
          onLayout={({ bounds }) => high.set(bounds.size.height)} onScroll={({ offset }) => moved(offset.y)} scrollEventThrottle={64}
          viewabilityConfig={{ itemVisibleThreshold: 0.2 }}
          onViewableItemsChange={({ viewableItems }) => {
            visible = new Set(viewableItems.map((one) => one.item.id));
            nearEnd();
          }}
          empty={() => <Empty saved={saved()} again={again} />}
          footer={() => <If when={rows().length > 0 && feed()?.trouble && !saved()}><EmptyState testID="feed-trouble" detail={feed()?.trouble} action="Try again" onAction={again} /></If>}>
          {(row) => <Row row={row} onDiscuss={(card) => foot.set({ card })} place={(at, node) => {
            const key = `${at}:${untracked(row).id}`;
            if (node) places.set(key, node);
            else places.delete(key);
          }} />}
        </List>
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

function Row(props: { row: () => FeedRow; onDiscuss: (card: FeedCard) => void; place: (at: "card" | "talk", node: ViewRef | null) => void }) {
  const kind = () => props.row().kind;
  const card = () => (props.row() as Extract<FeedRow, { kind: "card" }>).card;
  const more = () => (kind() === "more" ? (props.row() as Extract<FeedRow, { kind: "more" }>) : null);
  return (
    <If when={kind() === "card"} else={<If when={kind() === "day"} else={<If when={more()} else={
      <View testID="feed-making" class="h-[72px] flex-row items-center justify-center gap-2.5">
        <PetSprite state={() => "laptop"} size={44} />
        <Text class="text-sub text-muted-foreground">Looking…</Text>
      </View>}>{(row) => <Button testID="feed-more" onPress={() => openCalendarItem(untracked(row).from.item, untracked(row).from.run)} style={PRESS} activeStyle={PRESSED} class="mx-4 mb-3 min-h-[44px] flex-row items-center justify-between rounded-(--radius-group) bg-card px-4 active:opacity-70 focus-visible:ring-2 focus-visible:ring-ring">
        <Text class="flex-1 text-sub text-foreground line-clamp-1">{`${row().count} more in ${row().from.title}`}</Text>
        <Icon name="chevron-right" size={16} tone="faint" />
      </Button>}</If>}>
      <View class="px-4"><SectionLabel testID="feed-day" title={kind() === "day" ? dayOf((props.row() as Extract<FeedRow, { kind: "day" }>).at) : ""} /></View>
    </If>}>
      <StreamCard card={card} load={brainPicture} talk={() => feedTalk(brainRows(), card().id)} working={() => brainThread().conversation?.activity?.status === "running"} links={links} onDiscuss={props.onDiscuss} place={props.place} />
    </If>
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
              <If when={one().why}><Text testID="feed-said-brain" class="text-caption text-muted-foreground">{`Brain: ${one().why}`}</Text></If>
            </Button>
            <Button testID="feed-unsay" accessibilityLabel={`Take back: ${one().text}`} onPress={() => void takeBack(untracked(one).at)} class="size-11 items-center justify-center active:opacity-70"><Icon name="close" size={16} tone="soft" /></Button>
          </View>
        )}</Each>
      </Scroll>
    </View>
  );
}
