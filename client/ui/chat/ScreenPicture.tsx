import { cleanup, computed, effect, Image, signal, Text, untracked, View, type ViewRef } from "nsh";
import { Button } from "nsh/base";
import { cardScreen, screenActs, siteName, stepWords, type CardScreen, type Still } from "../../core/screen/still";
import { mayUseScreen } from "../../core/sessions/workerStatusPresentation";
import { Icon } from "../kit/Icon";
import { inFront } from "../kit/inFront";
import { animateLayout } from "../kit/moves";
import { agentDisplays, displayOfWorker, keptPictures, noteStill, picturesGiven, seenStill } from "../screenfloat/agentDisplays";
import { agentViewUp, openAgentView } from "../screenview/open";
import { reserveCard } from "../screenview/standby";
import { phoneViewShape } from "../screenview/room";
import { createTurns, DRAWN_MS, followStills } from "../screenview/stills";
import { current, workers } from "../session";
import { Tap } from "./hold/Holdable";

/** The thread a card stands in, as its pictures need it. */
export interface ScreenThread {
  /** "brain", or the Session's Worker: its live screens do not float over it. */
  name: string;
  /** The thread is in front of the person. */
  shown: () => boolean;
}

/** What a thread's cards need for their pictures: the thread, and whether a row is its place for a Work's screen. */
export interface ThreadScreens extends ScreenThread {
  placeOf: (row: string, work: string) => boolean;
}

/** What a card has of its agent's screen (`of` null: this card is not its place), and what the agent does there now in a few words ("" when it does nothing). */
export function createCardScreen(of: () => { work?: string; worker?: string } | null, title: () => string) {
  const running = (id: string) => mayUseScreen(workers().find((w) => w.id === id));
  const screen = computed((): CardScreen | null => {
    const who = of();
    return who && picturesGiven() ? cardScreen(who, agentDisplays(), keptPictures(), running) : null;
  }, { equals: (a, b) => a === b || (!!a && !!b && a.worker === b.worker && a.live === b.live && a.shown === b.shown) });
  const words = computed(() => {
    const s = screen();
    const display = s?.live ? displayOfWorker(agentDisplays(), s.worker) : undefined;
    return display && screenActs(display, running(display.id)) ? stepWords(display.step, title(), siteName(display.page)) : "";
  });
  return { screen, words };
}

/** Where a card's picture or button is in the window, for the view that grows out of it. */
async function placeOf(node: ViewRef | null) {
  const at = await node?.measure().catch(() => null);
  return at ? { x: at.pagePosition.x, y: at.pagePosition.y, width: at.bounds.size.width, height: at.bounds.size.height } : null;
}

const seenKey = (worker: string) => `${untracked(current)?.id ?? ""}|${worker}`;

/**
 * An agent's screen as its card in a chat shows it, moving, while the agent works there. It has room in the card from
 * the first picture with something on it, and gives it back when the agent is done: the card shrinks into its line. A
 * press opens the full view, which grows out of it.
 */
export function ScreenPicture(props: { screen: () => CardScreen | null; title: () => string; words: () => string; thread: ScreenThread }) {
  const worker = computed(() => { const s = props.screen(); return s?.shown ? s.worker : ""; });
  const { first, second, top, newest, drawn, show, reset, end } = createTurns();
  const up = signal(false);
  /** The first picture can be drawn at once: until it is decoded, its room would be an empty box. */
  const ready = signal(false);
  let begun = false;
  effect(() => {
    const now = worker();
    untracked(() => {
      const seen = now ? seenStill(seenKey(now)) : null;
      if (now) reset(seen);
      ready.set(seen !== null);
    });
  });
  effect(() => {
    if (!worker() || newest() === null || ready()) return;
    const patience = setTimeout(() => ready.set(true), DRAWN_MS);
    return () => clearTimeout(patience);
  });
  effect(() => {
    const now = Boolean(worker()) && newest() !== null && ready();
    untracked(() => {
      if (now === up()) return;
      // Drawn with its picture, or without it, it moves nothing: only a change under the person's eyes does.
      if (begun && props.thread.shown() && inFront()) animateLayout();
      up.set(now);
    });
  });
  begun = true;
  const on = computed(() => Boolean(worker()) && inFront() && props.thread.shown() && !agentViewUp());
  effect(() => {
    const now = worker();
    const server = current();
    if (!on() || !now || !server) return;
    return untracked(() => followStills(server, now, { live: true, fit: () => untracked(phoneViewShape) }, (still) => {
      noteStill(seenKey(now), still);
      return show(still);
    }));
  });
  cleanup(end);

  let box: ViewRef | null = null;
  reserveCard(() => up() && props.thread.shown() && props.screen()?.live ? worker() : "", () => placeOf(box));
  const open = () => void openAgentView({ worker: untracked(worker), title: untracked(props.title), live: true, still: untracked(newest), place: () => placeOf(box) });
  const layer = (n: 1 | 2, still: () => Still | null) => (
    <If when={still()}>
      {/* On a ground of its own: a taller picture under it (the page took another shape) does not show below it. */}
      <View testID={`agent-screen-${n}`} class="absolute inset-0 bg-ph" style={{ zIndex: top() === n ? 1 : 0, backgroundColor: still()!.edge }}>
        <Image src={still()!.src} fadeDuration={0} onLoad={() => drawn(n)} accessibilityElementsHidden
          class="absolute left-0 right-0 top-0" style={{ aspectRatio: still()!.width / still()!.height }} />
      </View>
    </If>
  );
  return (
    <If when={up()} else={<If when={worker() && !ready() && newest()}>
      <Image src={newest()!.src} fadeDuration={0} onLoad={() => ready.set(true)} accessibilityElementsHidden class="absolute size-px opacity-0" />
    </If>}>
      <View class="px-2 pb-2">
        <Tap ref={(node) => { box = node; }} testID="agent-screen" label={[props.title(), props.words()].filter(Boolean).join(", ")} onPress={open}
          class="overflow-hidden rounded-(--radius-control) border border-border bg-ph active:opacity-80" style={{ aspectRatio: 16 / 10, backgroundColor: newest()?.edge }}>
          {layer(1, first)}
          {layer(2, second)}
        </Tap>
      </View>
    </If>
  );
}

/** The pictures of the kept one's own time: a later one was kept since this was seen. */
const SAME_MS = 5_000;

/** Opens a card's screen from its line: as it is now while it has one, else its last picture. */
function openCardScreen(screen: CardScreen, title: string, node: ViewRef | null): void {
  const seen = seenStill(seenKey(screen.worker));
  const last = untracked(keptPictures).find((k) => k.id === screen.worker)?.last ?? 0;
  void openAgentView({ worker: screen.worker, title, live: screen.live, still: seen && seen.at + SAME_MS >= last ? seen : null, place: () => placeOf(node) });
}

/** On the line of a card whose picture is not in the chat: the one press to it. */
export function ScreenMark(props: { screen: () => CardScreen | null; title: () => string }) {
  let node: ViewRef | null = null;
  return (
    <If when={props.screen() && !props.screen()!.shown}>
      <Button ref={(view) => { node = view; }} testID="agent-screen-open" accessibilityLabel="Open its screen" hitSlop={7} onPress={() => { const s = untracked(props.screen); if (s) openCardScreen(s, untracked(props.title), node); }}
        class="size-[30px] items-center justify-center rounded-full bg-background active:opacity-70">
        <Icon name="desktop" size={16} tone="ink" />
      </Button>
    </If>
  );
}

/** The line of a Session's own screen: what the agent does there now, and the press to the full view. */
export function ScreenLine(props: { screen: () => CardScreen | null; title: () => string; words: () => string }) {
  let node: ViewRef | null = null;
  return (
    <Tap ref={(view) => { node = view; }} testID="session-screen-line" label={props.words() || "Its screen"} onPress={() => { const s = untracked(props.screen); if (s) openCardScreen(s, untracked(props.title), node); }}
      class="min-h-[44px] flex-row items-center gap-2.5 px-3.5 active:opacity-70">
      <Icon name="desktop" size={18} tone="faint" />
      <Text class="min-w-0 flex-1 text-sub text-muted-foreground line-clamp-1">{props.words() || "Screen"}</Text>
      <Icon name="chevron-right" size={16} tone="faint" />
    </Tap>
  );
}
