import { signal, untracked } from "nsh";
import { requestStill, type Still } from "../../core/screen/still";
import type { StoredServer } from "../../core/storedServerContract";

/** The least time between two pictures asked for: a chat's card shows what happens, the full view shows it all. */
const GAP_MS = 500;
const RETRY_MS = 1_500;
const RETRY_MAX_MS = 15_000;
/** A picture that never says it is drawn does not hold up the next. */
export const DRAWN_MS = 900;

/** Two pictures take turns: the next is drawn behind before it shows, so a new one never blinks. */
export function createTurns() {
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
  return { first, second, top, newest, drawn, show, reset, end: () => drawing?.() };
}

/**
 * An agent's screen in pictures, each shown before the next is asked for, until the returned function is called: the
 * live one as it moves (`fit` lays its page out for this phone), or the last kept one, before a time if any (`fit`: this
 * phone wants the one laid out for it).
 */
export function followStills(server: StoredServer, worker: string, which: { live: boolean; before?: number; fit?: () => string | undefined }, show: (still: Still) => Promise<void>): () => void {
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
        const got = await requestStill(server, worker, which.live ? { after, fit: which.fit?.() } : { live: false, before: which.before, fit: which.fit?.() });
        if (stopped) return;
        failures = 0;
        if (got && got !== "same") {
          after = got.seq;
          await show(got);
        }
        if (!which.live || (got !== null && got !== "same" && got.seq === 0)) return;
        if (got === null) await wait(RETRY_MS);
      } catch {
        failures += 1;
        await wait(Math.min(RETRY_MS * 2 ** (failures - 1), RETRY_MAX_MS));
      }
      if (!stopped) await wait(Math.max(0, GAP_MS - (Date.now() - started)));
    }
  };
  void follow();
  return () => {
    stopped = true;
    wake?.();
  };
}
