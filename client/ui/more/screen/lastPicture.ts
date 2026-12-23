import { signal, untracked } from "nsh";
import type { Signal } from "nsh";

/**
 * What a computer's screen last showed, as its viewer drew it (its zoom and place included): coming back to that
 * computer it is there at once, still, until the new stream's first frame (client/DESIGN.md "Moving between
 * computers"). In memory only, for the computers used last.
 */
const KEPT = 3;
const pictures: Signal<ReadonlyMap<string, string>> = signal<ReadonlyMap<string, string>>(new Map());

export const lastPicture = (serverId: string | undefined): string | undefined => (serverId ? pictures().get(serverId) : undefined);

export function keepPicture(serverId: string, picture: string): void {
  const next = new Map([...untracked(pictures)].filter(([id]) => id !== serverId));
  next.set(serverId, picture);
  while (next.size > KEPT) next.delete(next.keys().next().value!);
  pictures.set(next);
}

/** Only these computers are left: a removed one's picture goes with it. */
export function keepPicturesOf(ids: readonly string[]): void {
  const now = [...untracked(pictures)];
  const left = now.filter(([id]) => ids.includes(id));
  if (left.length !== now.length) pictures.set(new Map(left));
}
