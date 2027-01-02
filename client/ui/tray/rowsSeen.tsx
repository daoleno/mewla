import { cleanup, effect, untracked, View, type JSX, type ViewRef } from "nsh";
import { rowShows } from "../../core/tray/news";

/** Lets the list come to rest, and rows just drawn take their places, before it is looked at. */
const REST_MS = 300;

type Box = Pick<ViewRef, "measure">;

/** Where the rows of a list are, and the news of those that were on screen. */
export type RowsSeen = {
  row: (key: string, node: ViewRef) => void;
  gone: (key: string, node: ViewRef) => void;
  /** The list is moving under a finger: looked at once it rests. */
  moved: () => void;
  /** Its rows may stand elsewhere (something above them opened or closed). */
  soon: () => void;
};

/**
 * What a list's rows told while they were really in front of the person: a row counts once all of it stood in the
 * list's box, at rest, while `looking` (nothing over the list, the app in front). Anything less certain is not seen.
 */
export function createRowsSeen(props: {
  looking: () => boolean;
  box: () => Box | null | undefined;
  /** What covers the box's own top and bottom (a header the rows run under, the home indicator). */
  insets?: () => { top?: number; bottom?: number };
  onSeen: (ids: string[]) => void;
  /** Reads what makes the list look again: its rows and their news. */
  watch: () => unknown;
}): RowsSeen {
  const rows = new Map<string, ViewRef>();
  let timer: ReturnType<typeof setTimeout> | undefined;
  let revision = 0;
  const look = async () => {
    timer = undefined;
    if (!untracked(props.looking)) return;
    const start = revision;
    const pending = [...rows];
    const box = await props.box()?.measure();
    if (!box || start !== revision) return;
    const { top = 0, bottom = 0 } = untracked(() => props.insets?.() ?? {});
    const view = { top: box.pagePosition.y + top, bottom: box.pagePosition.y + box.bounds.size.height - bottom };
    const places = await Promise.all(pending.map(([, node]) => node.measure()));
    if (start !== revision || !untracked(props.looking)) return;
    const seen: string[] = [];
    pending.forEach(([key, node], index) => {
      const place = places[index];
      if (place && rows.get(key) === node && rowShows({ top: place.pagePosition.y, height: place.bounds.size.height }, view)) seen.push(key);
    });
    if (seen.length) props.onSeen(seen);
  };
  const moved = () => {
    revision++;
    clearTimeout(timer);
    timer = setTimeout(() => void look(), REST_MS);
  };
  const soon = () => {
    if (!timer) moved();
  };
  effect(() => {
    props.watch();
    if (props.looking()) untracked(soon);
  });
  cleanup(() => { revision++; clearTimeout(timer); });
  return {
    row: (key, node) => void rows.set(key, node),
    gone: (key, node) => void (rows.get(key) === node && rows.delete(key)),
    moved,
    soon,
  };
}

/** A row of such a list, by its key. */
export function SeenRow(props: { rows: RowsSeen; id: string; children: JSX.Element }) {
  const id = untracked(() => props.id);
  let node: ViewRef | null = null;
  cleanup(() => node && props.rows.gone(id, node));
  return <View ref={(view) => { node = view; if (view) props.rows.row(id, view); }} onLayout={() => props.rows.soon()}>{props.children}</View>;
}
