import { cleanup, computed, effect, Image, signal, untracked, View, type ViewRef } from "nsh";
import { cardScreen, requestStill, screenActs, siteName, stepWords, type CardScreen, type CardSpan, type Still } from "../../core/screen/still";
import { isWorkerActivelyRunning } from "../../core/sessions/workerStatusPresentation";
import { inFront } from "../kit/inFront";
import { agentDisplays, displayOfWorker, keptPictures, noteStill, picturesGiven, seenStill } from "../screenfloat/agentDisplays";
import { agentViewUp, openAgentView } from "../screenview/open";
import { phoneViewShape } from "../screenview/room";
import { current, workers } from "../session";
import { Tap } from "./hold/Holdable";

/** The least time between two pictures asked for: a chat's card shows what happens, the full view shows it all. */
const GAP_MS = 500;
const RETRY_MS = 1_500;
const RETRY_MAX_MS = 15_000;
/** A picture that never says it is drawn does not hold up the next. */
const DRAWN_MS = 900;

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
  // Two pictures take turns: the next is drawn behind before it shows, so a new one never blinks.
  const first = signal<Still | null>(null);
  const second = signal<Still | null>(null);
  const top = signal<1 | 2>(1);
  const newest = () => (top() === 1 ? first() : second());
  let drawing: (() => void) | null = null;
  const drawn = (layer: 1 | 2) => {
    if (layer === untracked(top)) return;
    top.set(layer);
    drawing?.();
  };
  const show = (still: Still) =>
    new Promise<void>((resolve) => {
      const layer = untracked(top) === 1 ? 2 : 1;
      const timer = setTimeout(() => drawn(layer), DRAWN_MS);
      drawing = () => {
        clearTimeout(timer);
        drawing = null;
        resolve();
      };
      (layer === 1 ? first : second).set(still);
      if (untracked(newest) === null) drawn(layer);
    });
  const reset = (still: Still | null) => {
    drawing?.();
    first.set(still);
    second.set(null);
    top.set(1);
  };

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
    let stopped = false;
    let wake: (() => void) | null = null;
    const wait = (ms: number) => new Promise<void>((resolve) => {
      const timer = setTimeout(resolve, ms);
      wake = () => { clearTimeout(timer); resolve(); };
    });
    const follow = async () => {
      let after = 0;
      let failures = 0;
      while (!stopped) {
        const started = Date.now();
        try {
          const got = await requestStill(server, s.worker, s.live ? { after, fit: untracked(phoneViewShape) } : { before: s.before });
          if (stopped) return;
          failures = 0;
          if (got && got !== "same") {
            after = got.seq;
            noteStill(now, got);
            await show(got);
          }
          if (!s.live || (got !== null && got !== "same" && got.seq === 0)) return;
          if (got === null) await wait(RETRY_MS);
        } catch {
          failures += 1;
          await wait(Math.min(RETRY_MS * 2 ** (failures - 1), RETRY_MAX_MS));
        }
        if (!stopped) await wait(Math.max(0, GAP_MS - (Date.now() - started)));
      }
    };
    void untracked(follow);
    return () => {
      stopped = true;
      wake?.();
    };
  });
  cleanup(() => drawing?.());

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
