import { cleanup, computed, effect, Image, signal, untracked, View, type ViewRef } from "nsh";
import { cardScreen, screenActs, siteName, stepWords, type CardScreen, type CardSpan, type Still } from "../../core/screen/still";
import { isWorkerActivelyRunning } from "../../core/sessions/workerStatusPresentation";
import { inFront } from "../kit/inFront";
import { agentDisplays, displayOfWorker, keptPictures, noteStill, picturesGiven, seenStill } from "../screenfloat/agentDisplays";
import { agentViewUp, openAgentView } from "../screenview/open";
import { phoneViewShape } from "../screenview/room";
import { createTurns, followStills } from "../screenview/stills";
import { current, workers } from "../session";
import { Tap } from "./hold/Holdable";

/** The thread a card stands in, as its pictures need it. */
export interface ScreenThread {
  /** "brain", or the Session's Worker: its live screens do not float over it. */
  name: string;
  /** The thread is in front of the person. */
  shown: () => boolean;
}

/** What a thread's cards need for their pictures: the thread, and when each reply's turn with a Work was. */
export interface ThreadScreens extends ScreenThread {
  spanOf: (reply: string, work: string) => CardSpan | undefined;
}

/** Which screen a card shows, and what its agent does there now in a few words ("" when it does nothing). */
export function createCardScreen(of: () => { work?: string; worker?: string } | null, span: () => CardSpan | undefined, title: () => string) {
  const screen = computed((): CardScreen | null => {
    const who = of();
    const when = span();
    return who && when && picturesGiven() ? cardScreen(who, when, agentDisplays(), keptPictures()) : null;
  }, { equals: (a, b) => a === b || (!!a && !!b && a.worker === b.worker && a.live === b.live && a.before === b.before) });
  const display = () => { const s = screen(); return s?.live ? displayOfWorker(agentDisplays(), s.worker) : undefined; };
  const acts = () => {
    const d = display();
    if (!d) return false;
    const worker = workers().find((w) => w.id === d.id);
    return screenActs(d, Boolean(worker) && isWorkerActivelyRunning(worker!.status));
  };
  const words = computed(() => (acts() ? stepWords(display()?.step, title(), siteName(display()?.page)) : ""));
  return { screen, acts, words };
}

/**
 * An agent's screen as its card in a chat shows it: the live picture, moving, while there is one; else the last. A press
 * opens the full view, which grows out of it. The picture's room is the same whatever it holds, so nothing under it moves.
 */
export function ScreenPicture(props: { screen: () => CardScreen | null; title: () => string; words: () => string; thread: ScreenThread }) {
  return (
    <If when={props.screen()}>
      <Drawn screen={() => props.screen()} title={props.title} words={props.words} thread={props.thread} />
    </If>
  );
}

function Drawn(props: { screen: () => CardScreen | null; title: () => string; words: () => string; thread: ScreenThread }) {
  const key = computed(() => {
    const s = props.screen();
    return s ? `${current()?.id ?? ""}|${s.worker}|${s.live ? "live" : s.before ?? "last"}` : "";
  });
  const { first, second, top, newest, drawn, show, reset, end } = createTurns();

  effect(() => {
    const now = key();
    untracked(() => {
      const s = props.screen();
      // The live screen just went: its last picture stays until the kept one is here.
      const kept = seenStill(now);
      if (kept) reset(kept);
      else if (s && s.live) reset(null);
    });
  });
  const on = computed(() => Boolean(key()) && inFront() && props.thread.shown() && !agentViewUp());
  effect(() => {
    const now = key();
    const server = current();
    const s = untracked(props.screen);
    if (!on() || !s || !server) return;
    return untracked(() => followStills(server, s.worker, { live: s.live, before: s.before, fit: () => untracked(phoneViewShape) }, (still) => {
      noteStill(now, still);
      return show(still);
    }));
  });
  cleanup(end);

  let box: ViewRef | null = null;
  const place = async () => {
    const at = await box?.measure().catch(() => null);
    return at ? { x: at.pagePosition.x, y: at.pagePosition.y, width: at.bounds.size.width, height: at.bounds.size.height } : null;
  };
  const open = () => {
    const s = untracked(props.screen);
    if (s) void openAgentView({ worker: s.worker, title: untracked(props.title), live: s.live, still: untracked(newest), place });
  };
  const layer = (n: 1 | 2, still: () => Still | null) => (
    <If when={still()}>
      <Image src={still()!.src} fadeDuration={0} onLoad={() => drawn(n)} accessibilityElementsHidden
        class="absolute left-0 right-0 top-0" style={{ aspectRatio: still()!.width / still()!.height, zIndex: top() === n ? 1 : 0 }} />
    </If>
  );
  return (
    <Tap ref={(node) => { box = node; }} testID="agent-screen" label={[props.title(), props.words()].filter(Boolean).join(", ")} onPress={open}
      class="overflow-hidden rounded-(--radius-control) border border-border bg-ph active:opacity-80" style={{ aspectRatio: 16 / 10, backgroundColor: newest()?.edge }}>
      {layer(1, first)}
      {layer(2, second)}
    </Tap>
  );
}
