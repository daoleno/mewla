import { cleanup, effect, untracked, View, type JSX, type ViewRef } from "nsh";
import type { News } from "../../core/work/list";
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
  /** The news the person saw since the last call. */
  take: () => News;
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
  /** The news a row stands for, as the page has it now. */
  news: (key: string) => News;
  /** Reads what makes the list look again: its rows and their news. */
  watch: () => unknown;
}): RowsSeen {
  const rows = new Map<string, ViewRef>();
  const seen = new Map<string, Set<string>>();
  let timer: ReturnType<typeof setTimeout> | undefined;
  const unseen = (news: News): News => Object.fromEntries(Object.entries(news).map(([work, replies]) => [work, replies.filter((reply) => !seen.get(work)?.has(reply))] as const).filter(([, replies]) => replies.length));
  const look = async () => {
    timer = undefined;
    if (!untracked(props.looking)) return;
    // The news as it was drawn: a reply that comes while the rows are measured was not on them.
    const told = [...rows].map(([key, node]) => ({ key, node, news: unseen(untracked(() => props.news(key))) })).filter((row) => Object.keys(row.news).length);
    const box = told.length ? await props.box()?.measure() : null;
    if (!box) return;
    const { top = 0, bottom = 0 } = untracked(() => props.insets?.() ?? {});
    const view = { top: box.pagePosition.y + top, bottom: box.pagePosition.y + box.bounds.size.height - bottom };
    const places = await Promise.all(told.map(({ node }) => node.measure()));
    if (!untracked(props.looking)) return;
    told.forEach(({ key, node, news }, index) => {
      const place = places[index];
      if (!place || rows.get(key) !== node || !rowShows({ top: place.pagePosition.y, height: place.bounds.size.height }, view)) return;
      for (const [work, replies] of Object.entries(news)) seen.set(work, new Set([...(seen.get(work) ?? []), ...replies]));
    });
  };
  const moved = () => {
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
  cleanup(() => clearTimeout(timer));
  return {
    row: (key, node) => void rows.set(key, node),
    gone: (key, node) => void (rows.get(key) === node && rows.delete(key)),
    moved,
    soon,
    take: () => {
      const news = Object.fromEntries([...seen].map(([work, replies]) => [work, [...replies]]));
      seen.clear();
      return news;
    },
  };
}

/** A row of such a list, by its key. */
export function SeenRow(props: { rows: RowsSeen; id: string; children: JSX.Element }) {
  const id = untracked(() => props.id);
  let node: ViewRef | null = null;
  cleanup(() => node && props.rows.gone(id, node));
  return <View ref={(view) => { node = view; if (view) props.rows.row(id, view); }} onLayout={() => props.rows.soon()}>{props.children}</View>;
}
