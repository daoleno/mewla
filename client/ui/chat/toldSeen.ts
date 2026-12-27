import { cleanup, effect, signal, untracked, type ListRef, type ViewRef } from "nsh";
import { worksOnScreen } from "../../core/timeline/workHeaders";
import type { News } from "../../core/work/list";

/** Lets a scroll come to rest, and a reply just drawn take its places, before it is looked at. */
const REST_MS = 300;

type Row = { id: string; type?: string; messageId?: string };

/**
 * News read where it was told (daemon brain/told.go): a reply in front of the person is seen, and in a long one about
 * several Works each only when its own part shows. `told` names each Work's replies; `seen` says which were looked at.
 */
export function createToldSeen(props: {
  told: () => News;
  /** The thread is open in front of the person. */
  looking: () => boolean;
  rows: () => readonly Row[];
  onScreen: () => ReadonlySet<string>;
  list: () => ListRef | undefined;
  /** How much of the list's foot lies under the composer. */
  under: () => number;
  seen: (news: News) => void;
}) {
  const headers = new Map<ViewRef, { message: string; work: string }>();
  const pending = signal<ReadonlyMap<string, string[]>>(new Map());
  let timer: ReturnType<typeof setTimeout> | undefined;
  const look = async () => {
    timer = undefined;
    const box = await props.list()?.measure();
    if (!box) return;
    for (const [message, works] of untracked(pending)) {
      const places = await Promise.all([...headers].filter(([, header]) => header.message === message).map(async ([node, header]) => {
        const place = await node.measure();
        return place && { work: header.work, top: place.pagePosition.y - box.pagePosition.y };
      }));
      if (!untracked(props.looking)) return;
      const placed = places.filter((place) => place !== null && place !== undefined);
      // Without every part's place none of them has an end: nothing is said to be seen.
      if (placed.length < places.length) continue;
      const shown = worksOnScreen(works, placed, box.bounds.size.height - untracked(props.under));
      if (shown.length) props.seen(Object.fromEntries(shown.map((work) => [work, [message]])));
    }
  };
  const soon = () => {
    if (!untracked(pending).size) return;
    clearTimeout(timer);
    timer = setTimeout(() => void look(), REST_MS);
  };
  effect(() => {
    const told = Object.entries(props.told());
    const next = new Map<string, string[]>();
    if (told.length && props.looking()) {
      const visible = props.onScreen();
      for (const row of props.rows()) {
        if (row.type !== "message" || !visible.has(row.id)) continue;
        const message = row.messageId ?? row.id;
        const works = told.filter(([, replies]) => replies.includes(message)).map(([work]) => work);
        if (works.length) next.set(message, works);
      }
    }
    untracked(() => {
      pending.set(next);
      soon();
    });
  });
  cleanup(() => clearTimeout(timer));
  return {
    /** The list moved: look again once it rests. */
    moved: soon,
    /** A Work's header in a reply, by its view: a recycled cell names another with the same one. */
    header: (node: ViewRef, message: string, work: string) => void headers.set(node, { message, work }),
    gone: (node: ViewRef) => void headers.delete(node),
  };
}
