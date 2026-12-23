import { cleanup, effect, signal, untracked, type ListRef } from "nsh";
import { current } from "../session";

/** The computer the person has just moved to and stayed in place (ui/computer/quickSwitch.ts). */
export const landedOn = signal<{ server: string; at: number } | null>(null);

/** How long after a move a page that comes up belongs to it, and the moments its content may have come in by. */
const LANDING_MS = 1500;
const TRIES_MS = [0, 60, 200, 500, 1000, 2000];
/** A list is read once it has stood this long. */
const REST_MS = 120;

/** Where each page was scrolled to, on each computer, while the app runs: a scroll's offset, a list's row and how far past it. */
type Place = { index: number; offset: number };
const TOP: Place = { index: 0, offset: 0 };
const kept = new Map<string, Place>();

/**
 * A page's scroll for each computer: moved away from one and back, its page is where the person left it, once its
 * content is in; opened any other way it starts at its top. `go` puts the page's own view at a place, and says whether
 * it could; the page tells `moved` with where it is.
 */
function keeps(name: string, go: (place: Place) => boolean): { moved: (place: Place) => void; owner: () => string } {
  let owner = untracked(current)?.id ?? "";
  let going = false;
  let away = false;
  let timers: ReturnType<typeof setTimeout>[] = [];
  const stop = () => {
    for (const timer of timers) clearTimeout(timer);
    timers = [];
    going = false;
  };
  effect(() => {
    const landed = landedOn();
    if (!landed || Date.now() - landed.at > LANDING_MS) return;
    stop();
    owner = landed.server;
    const place = kept.get(`${owner}|${name}`) ?? TOP;
    if (place === TOP && !away) return;
    going = true;
    timers = TRIES_MS.map((ms, i) => setTimeout(() => {
      if (going && (go(place) || i === TRIES_MS.length - 1)) stop();
    }, ms));
  });
  cleanup(stop);
  return {
    owner: () => owner,
    moved: (place) => {
      away = place.index > 0 || place.offset > 0;
      // On the way there: not where the person put it.
      if (!going) kept.set(`${owner}|${name}`, place);
    },
  };
}

/** For a `<Scroll>`: `scrollTo` moves it; its `onScroll` tells `moved` its offset and how far it can go. */
export function keptScroll(name: string, scrollTo: (y: number) => void): { moved: (y: number) => void } {
  let y = 0;
  const place = keeps(name, (to) => {
    if (Math.abs(y - to.offset) < 2) return true;
    scrollTo(to.offset);
    return false;
  });
  return {
    moved: (next) => {
      y = next;
      place.moved({ index: 0, offset: next });
    },
  };
}

/** For a `<List>`: by its row, as rows are measured only once they show; `rows` is how many it has now. */
export function keptList(name: string, rows: () => number): { ref: (ref: ListRef) => void; moved: () => void } {
  let list: ListRef | null = null;
  let resting: ReturnType<typeof setTimeout> | undefined;
  const place = keeps(name, (to) => {
    if (!list || rows() <= to.index) return false;
    list.scrollToIndex({ index: to.index, viewOffset: -to.offset, animated: false });
    return true;
  });
  cleanup(() => clearTimeout(resting));
  return {
    ref: (ref) => void (list = ref),
    moved: () => {
      clearTimeout(resting);
      const owner = place.owner();
      resting = setTimeout(() => void list?.measureScrollPosition().then((at) => {
        if (at && owner === place.owner()) place.moved(at);
      }, () => {}), REST_MS);
    },
  };
}
