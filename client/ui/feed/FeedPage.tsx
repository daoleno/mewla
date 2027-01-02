import { cleanup, effect, fontScale, keymap, lifecycle, platform, reduceMotion, Scroll, signal, Text, untracked, View, windowSize, type ScrollRef, type Signal } from "nsh";
import { Button } from "nsh/base";
import { BackHandler } from "nsh/mobile";
import { anchorTop, feedAnchor, feedBlocks, feedLayout, feedSeats, tilesBetween, WORDS, type FeedLayout, type FeedTile } from "../../core/feed/columns";
import { feedCameTo, feedRows, feedTalked, readCards, type FeedCard, type FeedRow, type FeedSaid } from "../../core/feed/feed";
import { formatFullDateTime } from "../../core/more/dates";
import { motion } from "../../core/motion/tokens";
import { pageColumnWidth } from "../../core/web/places";
import { Composer, composerEdits, createComposerText } from "../chat/Composer";
import { brainRows } from "../home/Home";
import { Icon, TurningIcon, type IconName } from "../kit/Icon";
import { density } from "../kit/density";
import { derived } from "../kit/derived";
import { EmptyState } from "../kit/kit";
import { showMenu } from "../kit/Menu";
import { PRESS, PRESSED } from "../kit/press";
import { Toast } from "../kit/Toast";
import { personHere, personLooks } from "../person";
import { connection, current } from "../session";
import { bottomBarInset } from "../shell/below";
import { HeaderAction } from "../shell/HeaderAction";
import { capsuleScrollTop, NavPage } from "../shell/NavPage";
import { openPage } from "../shell/nav";
import { isMacApp } from "../mac/app";
import { askAgain, feed, feedNotice, feedOn, lessLike, openCard, openSource, readCard, saveCard, sawRound, shareCard, takeBack, tellFeed, tellRead } from "./state";
import { CardTile, MoreTile, type CardAction } from "./Tile";

/** Most of a card for a second: it was read. */
const VIEWED = { of: 0.6, ms: 1000 };
/** Cards are drawn this many screens beyond the one shown, and looked for again every so many points. */
const AHEAD = 1.25;
const STEP = 160;
/** Gone this long, a page still open is one opened anew: what was read meanwhile is quiet. */
const ANEW_MS = 30 * 60_000;

/** What can be done with a card, wherever it stands. */
export const cardActions = (card: FeedCard): CardAction[] => [
  { id: "save", label: card.saved ? "Take out of Saved" : "Save", run: () => void saveCard(card) },
  { id: "share", label: "Share", run: () => void shareCard(card) },
  { id: "open", label: "Open its page", run: () => openSource(card) },
  { id: "less", label: "Less like this", run: () => void lessLike(card) },
];

/**
 * The Feed: what the person's own agent found out in the world, as pictures in columns, the newest on top and each day under its
 * name. An ordinary page of the app, opened at its start by the cat on Brain's message box (ui/home/BoxCat.tsx). A press on a card opens
 * its own page (ui/feed/CardPage.tsx), a long one its few actions; back from it the stream stands where it stood.
 */
export function FeedPage(props: { card?: string; back: () => void; onTop: () => boolean }) {
  const saved = signal(false);
  /** The message box at the foot is there: what to bring more or less of. */
  const steering = signal(false);
  const steer = () => steering.set(!untracked(steering));
  /** Asked for new things, until the computer has heard it. */
  const asking = signal(false);
  /** It looks for new things: the icon in the page's head turns, and nothing else tells of it. */
  const looking = () => asking() || feed()?.making === true;
  /** The pull lets go at once: what it asked for takes minutes. */
  const pulled = signal(false);
  const again = () => {
    if (untracked(looking)) return;
    asking.set(true);
    void askAgain().finally(() => asking.set(false));
  };
  const pull = () => {
    pulled.set(true);
    setTimeout(() => pulled.set(false), motion.dur.move);
    again();
  };
  const under = signal(0);
  /** The stream's own size. */
  const high = signal(0);
  const wide = signal(0);
  /** While the box is open, how much of that height is left above the keyboard. */
  const clear = signal(0);
  const covered = () => (steering() && clear() ? Math.max(high() - clear(), 0) : 0);
  const foot = () => covered() + Math.max(under(), bottomBarInset());
  effect(() => {
    if (!feedNotice()) return;
    const timer = setTimeout(() => feedNotice.set(""), motion.toast);
    return () => clearTimeout(timer);
  });
  cleanup(() => feedNotice.set(""));
  onAndroidBack(() => {
    if (!untracked(props.onTop) || !untracked(steering)) return false;
    steering.set(false);
    return true;
  });
  effect(() => {
    if (platform.desktop && props.onTop() && !steering()) keymap.bind("escape", () => props.back(), { when: "always" });
  });

  // Whatever comes while the page is open waits behind "3 new": nothing moves what is being read. Only a stream that was empty fills
  // as things come.
  const waiting = signal<ReadonlySet<string>>(new Set());
  /** Rounds that came while the page is open: over the others, which keep their columns. */
  const apart = signal<ReadonlySet<string>>(new Set());
  let known: { cards: ReadonlySet<string>; rounds: ReadonlySet<string> } | null = null;
  let filling = false;
  effect(() => {
    const all = feed();
    const rounds = all?.rounds ?? [];
    const cards = rounds.flatMap((round) => round.cards.map((card) => card.id));
    untracked(() => {
      const before = known;
      // A round still being made when the page opens goes on growing.
      const late = before ? rounds.filter((round) => !before.rounds.has(round.id)) : all?.making ? rounds.slice(0, 1) : [];
      if (late.length) apart.set(new Set([...apart(), ...late.map((round) => round.id)]));
      if (before ? !before.cards.size : !cards.length) filling = true;
      const fresh = before && !filling ? cards.filter((id) => !before.cards.has(id)) : [];
      const held = new Set([...waiting(), ...fresh].filter((id) => cards.includes(id)));
      if (held.size || waiting().size) waiting.set(held);
      if (cards.length && !all?.making) filling = false;
      known = all ? { cards: new Set(cards), rounds: new Set(rounds.map((round) => round.id)) } : null;
    });
  });
  // A failure stays with the previous cards. Only an empty result needs a toast.
  let looked = false;
  effect(() => {
    const now = looking();
    const cameTo = feed()?.trouble ? "" : feedCameTo(feed());
    untracked(() => {
      if (looked && !now && cameTo && feed()?.rounds.length && props.onTop()) feedNotice.set(cameTo);
      looked = now;
    });
  });
  const toTop = () => {
    waiting.set(new Set());
    page?.scrollTo({ y: 0, animated: !reduceMotion() });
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
  const now = signal(Date.now());
  effect(() => {
    if (lifecycle() !== "active") return;
    now.set(Date.now());
    const timer = setInterval(() => now.set(Date.now()), 60_000);
    return () => clearInterval(timer);
  });

  const rows = derived((): FeedRow[] => (feed()?.enabled ? feedRows(feed()!, { saved: saved(), waiting: waiting(), read: read() ?? undefined }) : []));
  const today = derived(() => new Date(now()).toDateString());
  let laid: FeedLayout | undefined;
  /** The lines titles turned out to take where they are not as counted, for one width and one size of text. */
  const drawn = signal<{ of: string; lines: ReadonlyMap<string, number> }>({ of: "", lines: new Map() });
  const drawnOf = () => `${wide()} ${fontScale()}`;
  const layout = derived(() => (laid = feedLayout(feedBlocks(rows(), { now: (today(), untracked(now)), apart: apart(), plain: saved() }), wide() || windowSize().width, fontScale(), laid, drawn().of === drawnOf() ? drawn().lines : undefined)));
  let heard = new Map<string, number>();
  let hearing: ReturnType<typeof setTimeout> | undefined;
  cleanup(() => clearTimeout(hearing));
  const onLines = (id: string, lines: number) => {
    const tile = untracked(layout).tiles.find((one) => one.id === id);
    if (!tile || (heard.get(id) ?? tile.title) === lines) return;
    heard.set(id, lines);
    clearTimeout(hearing);
    // All that were drawn together, at once.
    hearing = setTimeout(() => untracked(() => {
      const of = drawnOf();
      drawn.set({ of, lines: new Map([...(drawn().of === of ? drawn().lines : []), ...heard]) });
      heard = new Map();
    }), 0);
  };
  const talked = derived(() => feedTalked(brainRows()));
  let page: ScrollRef | undefined;
  /** How far the page has gone, and by steps, for what is drawn. */
  let y = 0;
  const step = signal(0);
  // A batch can be partial or waiting behind "new". Its time says when
  // the cards were made, not when an update last succeeded.
  const issue = derived(() => {
    const all = feed();
    if (!all?.trouble || saved() || looking() || !rows().length) return null;
    // An undated batch could be newer than all the others.
    const latest = all.rounds.reduce((at, round) => Math.max(at, Date.parse(round.madeAt)), 0);
    return { trouble: all.trouble, at: latest > 0 ? formatFullDateTime(latest) : "" };
  });
  // When present the notice already clears the floating phone header.
  const over = () => issue() ? 0 : capsuleScrollTop();
  let seated: (FeedTile | null)[] = [];
  const seats = derived(() => {
    const room = high() || windowSize().height;
    const from = step() * STEP - over();
    return (seated = feedSeats(seated, layout(), tilesBetween(layout(), from - room * AHEAD, from + STEP + room * (1 + AHEAD))));
  });
  // What stands on top is looked at once the page is; what comes while it is open too.
  effect(() => {
    const fresh = () => feed()?.rounds.filter((round) => !round.seen && !round.cards.some((card) => waiting().has(card.id))) ?? [];
    if (!fresh().length || lifecycle() !== "active" || !props.onTop()) return;
    // Once what came is sorted into what stands there and what waits.
    const soon = setTimeout(() => untracked(fresh).forEach(sawRound), 0);
    return () => clearTimeout(soon);
  });
  // A card that stood there for a second was read, one that flew past was not. Only while somebody looks.
  const since = new Map<string, number>();
  let resting: ReturnType<typeof setTimeout> | undefined;
  const look = () => {
    clearTimeout(resting);
    if (untracked(saved) || untracked(lifecycle) !== "active" || !untracked(props.onTop)) return since.clear();
    const [from, to] = untracked(() => [y, y - over() + high()]);
    const shown = tilesBetween(untracked(layout), from, to).filter((one) => one.row.kind === "card" && Math.min(to, one.y + one.height) - Math.max(from, one.y) >= VIEWED.of * Math.min(one.height, to - from));
    const at = Date.now();
    for (const id of since.keys()) if (!shown.some((one) => one.id === id)) since.delete(id);
    for (const one of shown) if (!since.has(one.id)) since.set(one.id, at);
    const rested = shown.filter((one) => at - since.get(one.id)! >= VIEWED.ms);
    if (rested.length && personLooks()) rested.forEach((one) => readCard(one.id));
    if (rested.length < shown.length) resting = setTimeout(look, VIEWED.ms);
  };
  effect(() => {
    layout(); high(); over(); props.onTop(); lifecycle(); saved();
    untracked(look);
  });
  cleanup(() => {
    clearTimeout(resting);
    tellRead();
  });

  const moved = (to: number) => {
    personHere();
    y = Math.max(0, to);
    step.set(Math.floor(y / STEP));
    look();
  };
  // A turn or a wider window makes other columns: the card that was on top still is. Saved and back: where it stood.
  let last = untracked(layout);
  effect(() => {
    const next = layout();
    untracked(() => {
      // By the width each layout was made for: the page's own may change before the cards have theirs.
      const anchor = last.width !== next.width ? feedAnchor(last, y - over()) : null;
      last = next;
      const to = anchor && anchorTop(next, anchor);
      if (to !== null) setTimeout(() => page?.scrollTo({ y: to + untracked(over), animated: false }), 0);
    });
  });
  // Opened for a card it stands there, else at its start.
  let sought = untracked(() => props.card) ?? "";
  effect(() => {
    const [width, tiles] = [wide(), layout().tiles];
    const one = sought && width ? tiles.find((tile) => tile.id === sought) : null;
    if (!one) return;
    sought = "";
    setTimeout(() => page?.scrollTo({ y: Math.max(0, one.y - WORDS.heading.under), animated: false }), 0);
  });
  let left0 = 0;
  const showSaved = () => {
    const on = !untracked(saved);
    const back = on ? 0 : left0;
    if (on) left0 = y;
    saved.set(on);
    setTimeout(() => page?.scrollTo({ y: back, animated: false }), 0);
  };
  const menu = (card: FeedCard) => {
    const can = cardActions(card);
    void showMenu({ title: card.headline, testID: "feed-menu", items: can.map(({ id, label }) => ({ id, label })) }).then((picked) => can.find((one) => one.id === picked)?.run());
  };

  const action = (id: string, icon: IconName, label: () => string, onPress: () => void, turning: () => boolean = () => false) => (
    <If when={isMacApp()} else={<Button testID={`feed-${id}`} accessibilityLabel={label()} onPress={onPress} class="size-11 items-center justify-center rounded-full hover:bg-accent active:bg-accent focus-visible:ring-2 focus-visible:ring-ring"><TurningIcon name={icon} size={22} tone="ink" turning={turning} /></Button>}>
      <HeaderAction testID={`feed-${id}`} label={label()} icon={icon} turning={turning} onPress={onPress} />
    </If>
  );
  const lookLabel = () => (looking() ? "Looking for new things" : "Look again");
  const keep = () => ({ icon: (saved() ? "bookmark-fill" : "bookmark") as IconName, label: saved() ? "All of it" : "Saved", onPress: showSaved });
  return (
    <NavPage testID="feed" title={saved() ? "Saved" : "Feed"} capsuleUnder column="full"
      headerRight={<If when={feed()?.enabled}><View class="flex-row items-center">
        <If when={!saved()}>{action("again", "refresh", lookLabel, again, looking)}</If>
        {action("saved", keep().icon, () => keep().label, keep().onPress)}
        {action("steer", "options", () => "More or less of", steer)}
      </View></If>}
      rail={[...(saved() ? [] : [{ id: "feed-again", icon: "refresh" as IconName, label: lookLabel(), turning: looking, onPress: again }]), { id: "feed-saved", ...keep() }, { id: "feed-steer", icon: "options", label: "More or less of", onPress: steer }]}>
      <If when={issue()}>{(why) => (
        <View class="bg-background px-4" style={{ paddingTop: capsuleScrollTop() }}>
          <View testID="feed-issue" class="flex-row items-center gap-2 rounded-xl bg-muted px-3 py-2">
            <Icon name="alert-circle" size={18} tone="warning" />
            <View class="flex-1">
              <Text class="text-sub font-semibold text-foreground">{why().trouble}</Text>
              <If when={why().at}><Text testID="feed-batch" class="text-caption text-muted-foreground">{`Latest cards · ${why().at}`}</Text></If>
            </View>
          </View>
        </View>
      )}</If>
      <View class="flex-1 bg-background" onLayout={({ bounds }) => { high.set(bounds.size.height); wide.set(bounds.size.width); }}>
        <Scroll testID="feed-list" class="flex-1 bg-background" keyboardShouldPersistTaps="handled" ref={(node) => { page = node ?? undefined; }}
          contentStyle={{ flexGrow: 1, paddingTop: over(), paddingBottom: 24 + foot() }}
          refreshing={pulled()} onRefresh={saved() || !feed()?.enabled ? undefined : pull} onScroll={({ offset }) => moved(offset.y)} scrollEventThrottle={32}>
          <If when={rows().length} else={<Empty saved={saved()} again={again} />}>
            <View testID="feed-stream" style={{ height: layout().height }}>
              <Each of={layout().headings} key={(one) => one.id}>{(one) => <Text role="header" testID="feed-day" class="absolute text-body font-semibold text-foreground" style={{ start: 16, top: one().y, lineHeight: WORDS.heading.line }}>{one().text}</Text>}</Each>
              <Each of={seats()} key={(_, seat) => seat}>{(seat) => <If when={seat()}>{(one) => (
                <View class="absolute" style={{ start: one().x, top: one().y, width: one().width, height: one().height }}>
                  <If when={one().row.kind === "card"} else={<MoreTile tile={one} onLines={onLines} />}><CardTile tile={one} talked={() => talked().has(one().id)} actions={cardActions} onOpen={(card) => openCard(card.id)} onMenu={menu} onLines={onLines} /></If>
                </View>
              )}</If>}</Each>
            </View>
          </If>
        </Scroll>
        <If when={waiting().size > 0 && !saved()}><View class="absolute left-4 right-4 items-center" style={{ top: over() + 8, pointerEvents: "box-none" }}>
          <Button testID="feed-new" accessibilityLabel={`${waiting().size} new in the Feed, to the top`} hitSlop={4} onPress={toTop} style={PRESS} activeStyle={PRESSED} class="min-h-[36px] flex-row items-center gap-1.5 rounded-full bg-foreground px-3.5 focus-visible:ring-2 focus-visible:ring-ring">
            <Icon name="arrow-up" size={16} tone="canvas" />
            <Text class="text-sub font-semibold text-background">{`${waiting().size} new`}</Text>
          </Button>
        </View></If>
        <If when={feedNotice()}><View class="absolute left-4 right-4 items-center" style={{ bottom: 16 + foot(), pointerEvents: "box-none" }}>
          <Toast testID="feed-toast" text={feedNotice()} onPress={() => feedNotice.set("")} />
        </View></If>
        {/* The stream takes the whole width, the box a message box's. */}
        <If when={steering()}><View class="absolute inset-0 items-center" style={{ pointerEvents: "box-none" }}><View class="w-full flex-1" style={{ maxWidth: pageColumnWidth("page", density() !== "phone") ?? undefined, pointerEvents: "box-none" }}>
          <View class="flex-1" style={{ pointerEvents: "none" }} onLayout={({ bounds }) => clear.set(bounds.size.height)} />
          <Steer close={() => steering.set(false)} over={under} room={() => (clear() ? clear() - over() : undefined)} active={props.onTop} />
        </View></View></If>
      </View>
    </NavPage>
  );
}

/** Android's Back while the page lives; a browser has its own back (NSH's web runtime has no `BackHandler.on`). */
export function onAndroidBack(listener: () => boolean): void {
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

const Off = () => <EmptyState testID="feed-off" icon="reader" title="Feed is off" detail={feed()?.needs || undefined} action="Open Settings" onAction={() => openPage({ name: "settings" })} />;

/** The wishes shown at once, about four and a half, or as many as a low screen has room for: the rest scroll. */
const SAID_HEIGHT = 244;

/** The message box at the page's foot, for what to bring more or less of, with what was said before. */
function Steer(props: { close: () => void; over: Signal<number>; room: () => number | undefined; active: () => boolean }) {
  const text = createComposerText(() => null);
  composerEdits.set(text, { open: () => true, cancel: props.close });
  const busy = signal(false);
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
  const send = (words: string): false => {
    busy.set(true);
    void tellFeed(words.trim(), untracked(changing)?.at).then((kept) => {
      busy.set(false);
      if (kept) text.clear();
    });
    return false;
  };
  return (
    <Composer over={props.over} room={props.room} text={text} autoFocus placeholder="More of, less of…" canSend={() => !busy() && connection() === "connected"} onSend={send}
      disabled={() => !current()} running={() => false} stopping={() => false} canStop={() => false} onStop={() => {}} active={props.active}>
      <Said close={props.close} changing={() => changing()?.at} onChange={(one) => { text.set(one.text); changing.set(one); }} />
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
