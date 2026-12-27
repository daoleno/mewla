/**
 * Find in Brain (owner's pick A, worklog mewla-history-search-1203): the header becomes the field, the hits light up
 * in the thread where they are, ⌃ ⌄ step through them (older, newer) and ☰ lists them all by day. A hit is read in a
 * view of its own thread laid over the live chat, opened at the hit from the computer's history (every Brain thread,
 * older than the 240 rows the chat is sent too) and paging as the person scrolls; the live chat under it never moves,
 * so Cancel is back exactly where the person was. ⌘F / Ctrl F opens it on a keyboard, Enter / ⇧Enter step, Esc closes.
 */
import { cleanup, computed, effect, keyboardFrame, keymap, platform, Scroll, signal, Text, untracked, View } from "nsh";
import { BackHandler } from "nsh/mobile";
import { Button, Input } from "nsh/base";
import {
  filterHits,
  filtersOffered,
  findCounter,
  hitsByDay,
  hitTime,
  LiveHistorySearch,
  loadNewer,
  loadOlder,
  openWindow,
  reachesLive,
  rowIdOfHit,
  searchHistory,
  stepNewer,
  stepOlder,
  whoLabel,
  type HistoryFilter,
  type HistoryHit,
  type HistoryResult,
  type HistoryWindow,
} from "../../core/history/history";
import { createChatTimeline } from "../../core/conversation/timeline";
import { initialInterfaceChatThreadState } from "../../core/conversation/thread";
import { normalizeCodexConversation } from "../../core/conversation/conversation";
import { Icon } from "../kit/Icon";
import { ChatTimeline, type MessageHandlers } from "../chat/Timeline";
import { askHost } from "../home/asks";
import { brain, currentTransport } from "../session";
import { wide } from "../shell/layout";
import { belowSections, bottomBarInset } from "../shell/below";
import { keyboardLift } from "../../core/shell/belowStack";
import { holdsText } from "../shell/held";

/** Find is open on Brain's page. */
export const findOpen = signal(false);
const query = signal("");
const result = signal<HistoryResult | null>(null);
const searching = signal(false);
const failed = signal("");
/** The current hit, 0 the newest of the hits shown. */
const index = signal(0);
/** ☰: every hit as a list, in place of the thread. */
const listing = signal(false);
const filter = signal<HistoryFilter>("all");
/** The thread around the current hit, laid over the live chat. */
const view = signal<HistoryWindow | null>(null);
/** Each new view is a new list (it opens at its hit). */
const viewKey = signal(0);
const focusRow = signal<string | null>(null);
/** The message the view was last sent to. */
const shownId = signal("");
const focusTick = signal(0);
/** Opened at what Brain asked there: its card is brought into view and marked. */
const openedAsk = signal("");
/** Opened at a message, not to search: the field does not take the keyboard. */
const openedAt = signal(false);
let jumps = 0;
let paging = false;

/** The hits shown: all, or the person's / Brain's side. */
const hits = computed(() => filterHits(result()?.hits ?? [], filter()));
const total = computed(() => (filter() === "all" ? Math.max(result()?.total ?? 0, hits().length) : hits().length));
const place = () => ({ hits: hits(), total: total(), index: index() });

const live = new LiveHistorySearch(
  (text, abort) => {
    const transport = untracked(currentTransport);
    if (!transport) return Promise.reject(new Error("Your computer is offline."));
    searching.set(true);
    return searchHistory(transport, { query: text }, abort).finally(() => searching.set(false));
  },
  (answer, error) => {
    failed.set(error ? "Couldn't search" : "");
    result.set(answer);
    filter.set("all");
    index.set(0);
    const first = answer?.hits[0];
    if (first) show(first);
    else clearView();
  },
);

function clearView(): void {
  jumps += 1;
  view.set(null);
  focusRow.set(null);
}

/** Shows the hit in its thread: in the view already open when it holds the hit, else in a view opened there. */
function show(hit: Pick<HistoryHit, "id" | "threadId" | "who" | "workId">): void {
  const row = rowIdOfHit(hit);
  shownId.set(hit.id);
  const open = untracked(view);
  if (open && open.threadId === hit.threadId && open.events.some((event) => event.id === hit.id)) {
    focusRow.set(row);
    focusTick.set(untracked(focusTick) + 1);
    return;
  }
  const transport = untracked(currentTransport);
  if (!transport) return void failed.set("Your computer is offline.");
  const asked = ++jumps;
  void openWindow(transport, hit.threadId, hit.id).then(
    (opened) => {
      if (asked !== jumps) return;
      focusRow.set(row);
      view.set(opened);
      viewKey.set(untracked(viewKey) + 1);
    },
    () => asked === jumps && failed.set("Couldn't open that message"),
  );
}

function go(next: number): void {
  const list = untracked(hits);
  if (next === untracked(index) || !list[next]) return;
  index.set(next);
  show(list[next]);
}

const older = () => go(stepOlder(untracked(place)).index);
const newer = () => go(stepNewer(untracked(place)).index);

/** Reads more of the view's thread as its first or last row comes into view. */
function onEdge(side: "older" | "newer"): void {
  const open = untracked(view);
  const transport = untracked(currentTransport);
  if (!open || !transport || paging || (side === "older" ? !open.older : !open.newer)) return;
  paging = true;
  const asked = jumps;
  void (side === "older" ? loadOlder(transport, open) : loadNewer(transport, open))
    .then((more) => asked === jumps && untracked(view) === open && view.set(more))
    .catch(() => {})
    .finally(() => (paging = false));
}

export function openFind(): void {
  if (untracked(findOpen)) return;
  findOpen.set(true);
}

/** Opens at one message (what Brain asked there, older than the live thread holds), with nothing searched. */
export function openFindAt(threadId: string, messageId: string, askId = ""): void {
  openedAsk.set(askId);
  openedAt.set(true);
  listing.set(false);
  findOpen.set(true);
  show({ id: messageId, threadId, who: "brain", workId: "" });
}

/** Cancel: Find goes, and with it the view; the live chat is where it was. */
export function closeFind(): void {
  live.stop();
  jumps += 1;
  query.set("");
  result.set(null);
  failed.set("");
  index.set(0);
  listing.set(false);
  openedAt.set(false);
  openedAsk.set("");
  filter.set("all");
  view.set(null);
  focusRow.set(null);
  findOpen.set(false);
}

function setQuery(text: string): void {
  query.set(text);
  live.set(text);
}

/** The hit's thread is not the one Brain is in now. */
const earlier = () => {
  const open = view();
  return Boolean(open && open.threadId !== brain()?.chat_thread_id);
};

/** Find shows something over the thread: a hit's view or the list. */
export const findCovers = () => findOpen() && (listing() || Boolean(view()));

/**
 * Find's keys while it is open: Enter (the field's submit) older, ⇧Enter newer, Esc (the field's own key: NSH gives a
 * focused field's Escape to the field) closes, and Android's Back closes it before it leaves the page.
 */
export function bindFindKeys(): void {
  effect(() => {
    if (!findOpen()) return;
    keymap.bind({ "shift+enter": newer, escape: closeFind }, { when: "always" });
  });
  effect(() => {
    if (!findOpen()) return;
    if (platform.os === "web" || platform.os === "macos") return;
    cleanup(BackHandler.on("press", () => {
      closeFind();
      return true;
    }));
  });
}

function Counter() {
  return <Text testID="find-counter" class="text-sub text-muted-foreground line-clamp-1">{failed() || (searching() && !result() ? "Searching…" : result() ? findCounter(place()) : "")}</Text>;
}

function StepButton(props: { testID: string; label: string; icon: "chevron-up" | "chevron-down" | "list"; onPress: () => void; disabled?: boolean; on?: boolean }) {
  return (
    <Button hitSlop={2} testID={props.testID} accessibilityLabel={props.label} disabled={props.disabled} onPress={props.onPress}
      class={`size-10 items-center justify-center rounded-full hover:bg-accent active:bg-accent ${props.on ? "bg-card" : ""} ${props.disabled ? "opacity-40" : ""}`}>
      <Icon name={props.icon} size={18} tone="ink" />
    </Button>
  );
}

function Steps() {
  const none = () => hits().length === 0;
  return (
    <>
      <StepButton testID="find-older" label="Older match" icon="chevron-up" onPress={older} disabled={none() || index() >= hits().length - 1} />
      <StepButton testID="find-newer" label="Newer match" icon="chevron-down" onPress={newer} disabled={none() || index() === 0} />
      <StepButton testID="find-list" label={listing() ? "Show in chat" : "All matches"} icon="list" on={listing()} onPress={() => listing.set(!untracked(listing))} disabled={none()} />
    </>
  );
}

function Field(props: { class?: string }) {
  holdsText(query);
  return (
    <View class={`min-h-[40px] flex-1 flex-row items-center gap-2 rounded-xl bg-card px-3 ${props.class ?? ""}`}>
      <Icon name="search" size={16} tone="soft" />
      <Input testID="find-field" accessibilityLabel="Find in Brain" class="min-h-[40px] flex-1 py-1.5 text-body" value={query()} placeholder="Find"
        autoFocus={!untracked(openedAt)} autoCapitalize="none" autoCorrect={false} returnKeyType="search" submitBehavior={wide() ? "submit" : undefined}
        onChange={({ value }) => setQuery(value)} onSubmit={older} onKeyPress={({ key }) => key === "Escape" && closeFind()} />
      <If when={query()}><Button hitSlop={6} testID="find-clear" accessibilityLabel="Clear" onPress={() => setQuery("")} class="size-8 items-center justify-center active:opacity-60">
          <Icon name="close-circle" size={16} tone="faint" />
        </Button></If>
    </View>
  );
}

/** The header while Find is open on a phone: the field and Cancel. */
export function FindHeader(props: { top: () => number }) {
  return (
    <View testID="find-header" class="flex-row items-center gap-2 bg-background px-3 pb-2" style={{ paddingTop: props.top() + 6 }}>
      <Field />
      <Button testID="find-cancel" accessibilityLabel="Cancel" onPress={closeFind} class="min-h-[44px] justify-center px-1 active:opacity-60">
        <Text class="text-body">Cancel</Text>
      </Button>
    </View>
  );
}

/** Where the composer was, on a phone: "4 of 25", ⌃ ⌄ and ☰; above the keyboard as the composer is (chat/Composer.tsx). */
export function FindBar() {
  return (
    <View testID="find-bar" class="min-h-[52px] flex-row items-center gap-1 border-t border-border bg-background px-3"
      style={{ marginBottom: keyboardLift(keyboardFrame().height, belowSections()), paddingBottom: keyboardFrame().height > 0 ? 0 : bottomBarInset() }}>
      <View class="flex-1"><Counter /></View>
      <Steps />
    </View>
  );
}

/** On a wide window: Find floats over the thread's top right, as a browser's does. */
export function FindFloat() {
  return (
    <View testID="find-float" class="absolute right-4 top-2 w-[440px] max-w-[92%] flex-row items-center gap-1 rounded-2xl bg-popover p-1.5 shadow-float">
      <Field class="bg-background" />
      <View class="min-w-[64px] items-end px-1"><Counter /></View>
      <Steps />
      <Button hitSlop={2} testID="find-cancel" accessibilityLabel="Close Find" onPress={closeFind} class="size-10 items-center justify-center rounded-full hover:bg-accent active:bg-accent">
        <Icon name="close" size={18} tone="ink" />
      </Button>
    </View>
  );
}

/** A hit's words around the match: the match in bold ink, the words around it soft. */
function Snippet(props: { hit: HistoryHit }) {
  return (
    <Text class="text-sub line-clamp-2">
      {props.hit.segments.map((segment) => <Text class={segment.hit ? "font-semibold text-foreground" : "text-muted-foreground"}>{segment.text}</Text>)}
    </Text>
  );
}

/** How many hits the list draws at first and with each More: a few hundred rows at once are slow to draw on a phone. */
const LIST_PAGE = 40;

/** ☰: every hit by day, who and when; a tap shows it in the chat. */
function HitList(props: { under?: () => number }) {
  const shown = signal(LIST_PAGE);
  // New hits start over, still holding the hit ⌃ ⌄ stepped to.
  effect(() => {
    hits();
    shown.set(Math.max(LIST_PAGE, untracked(index) + 1));
  });
  const days = computed(() => hitsByDay(hits().slice(0, shown())));
  const chip = (id: HistoryFilter, label: string) => (
    <Button hitSlop={{ top: 6, bottom: 6 }} testID={`find-filter-${id}`} accessibilityLabel={label} selected={filter() === id} onPress={() => {
      filter.set(id);
      index.set(0);
    }} class={`h-8 justify-center rounded-full px-3 ${filter() === id ? "bg-foreground" : "bg-card"}`}>
      <Text class={`text-sub ${filter() === id ? "text-background" : ""}`}>{label}</Text>
    </Button>
  );
  return (
    <Scroll testID="find-hits" class="flex-1" contentClass="px-3 pb-4" keyboardShouldPersistTaps="handled">
      <If when={filtersOffered(result()?.hits ?? [])}><View class="flex-row gap-2 py-2">{chip("all", "All")}{chip("user", "From me")}{chip("brain", "Brain")}</View></If>
      {days().map((day) => (
        <View>
          <View class="px-1"><Text class="pb-1.5 pt-3 text-caption font-semibold text-muted-foreground">{day.label}</Text></View>
          <View class="overflow-hidden rounded-(--radius-group) bg-card">
            {day.hits.map(({ hit, index: at }) => (
              <Button testID="find-hit" accessibilityLabel={`${whoLabel(hit.who)}, ${hitTime(hit)}`} onPress={() => {
                listing.set(false);
                if (at === untracked(index)) show(hit);
                else go(at);
              }} class={`gap-0.5 border-b border-border px-4 py-2.5 active:bg-accent ${at === index() ? "bg-accent" : ""}`}>
                <View class="flex-row items-center gap-2">
                  <Text class="flex-1 text-caption font-semibold">{whoLabel(hit.who)}</Text>
                  <Text class="text-caption text-muted-foreground">{hitTime(hit)}</Text>
                </View>
                <Snippet hit={hit} />
              </Button>
            ))}
          </View>
        </View>
      ))}
      <If when={hits().length > shown()}><Button testID="find-more" accessibilityLabel="More" onPress={() => shown.set(untracked(shown) + LIST_PAGE)} class="mt-3 min-h-[44px] items-center justify-center rounded-(--radius-group) bg-card active:bg-accent">
          <Text class="text-sub">More</Text>
        </Button></If>
      <View style={{ height: props.under?.() ?? 0 }} />
    </Scroll>
  );
}

/** Find's view has no capsule header to tell of its scrolling. */
const QUIET = { scroll: () => {}, rest: () => {}, dragStart: () => {} };

/** The hit's thread around it, read-only, the hit lit; more is read as either end comes into view. */
function HitView(props: { capsuleTop: () => number; under?: () => number }) {
  const timeline = createChatTimeline("brain");
  const base = initialInterfaceChatThreadState("find");
  // What the chat leaves to a Work's page (`aside`) is drawn here where it is a match: Find never stands on nothing.
  const found = computed(() => new Set([...(result()?.hits ?? []).map((hit) => hit.id), shownId()]));
  const rows = computed(() => {
    const open = view();
    if (!open) return [];
    const events = open.events.map((event) => (event.aside === true && found().has(String(event.id)) ? { ...event, aside: false } : event));
    return timeline({ ...base, conversation: normalizeCodexConversation({ available: true, events }) });
  });
  // A reply that streamed has a row id of its own: its row is the one with the message's id.
  const row = computed(() => {
    const id = focusRow();
    return rows().find((item) => item.id === id || (item.type === "message" && item.messageId === id))?.id ?? id;
  });
  const handlers: MessageHandlers = { asks: askHost, focusRow: () => (openedAsk() ? null : row()), findQuery: () => result()?.query ?? "" };
  return (
    <Each of={[viewKey()]} key={(key) => String(key)}>{() => (
      <View class="flex-1">
        <If when={earlier()}><View class="items-center pb-1" style={{ paddingTop: props.capsuleTop() + 8 }}>
            <View testID="find-earlier" class="rounded-full bg-card px-3 py-1"><Text class="text-caption text-muted-foreground">Earlier chat</Text></View>
          </View></If>
        <ChatTimeline testID="find-view" items={rows} handlers={handlers} empty={() => <View />}
          capsule={{ top: () => (earlier() ? 0 : props.capsuleTop()), reading: QUIET }}
          focus={{ row, tick: () => focusTick(), onEdge, ask: openedAsk }} under={props.under} />
      </View>
    )}</Each>
  );
}

/** What Find lays over the thread: the list, or the hit's view. */
export function FindCover(props: { capsuleTop?: () => number; /** How much of its foot the composer lies over (a wide window keeps it). */ under?: () => number }) {
  return (
    <View testID="find-cover" class="absolute inset-0 bg-background" style={{ paddingTop: wide() ? 56 : 0 }}>
      <If when={listing()} else={<HitView capsuleTop={props.capsuleTop ?? (() => 0)} under={props.under} />}><HitList under={props.under} /></If>
    </View>
  );
}

/** For tests: whether the view has reached what the live chat holds. */
export function findReachesLive(liveIds: ReadonlySet<string>): boolean {
  const open = untracked(view);
  return !open || reachesLive(open, liveIds);
}
