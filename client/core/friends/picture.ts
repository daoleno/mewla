/**
 * How a timeline picture loads on a slow route. The picture hosts are far from some people, and a connection
 * there can stop without an error: the system then waits a minute for the next byte and does not try again.
 * So a try that brings no bytes for a while is given up for a new one, a failed one is tried again a few
 * times, and only then does the picture say it failed (a tap tries again).
 */
export const PICTURE_STALL_MS = 12_000;
export const PICTURE_TRY_AGAIN_MS = [1_000, 3_000, 8_000] as const;

export type PictureState = "loading" | "shown" | "failed";

/** What a picture does after its `failures`-th try that brought nothing: try again after that many ms, or say it failed. */
export function nextTry(failures: number): number | null {
  return PICTURE_TRY_AGAIN_MS[failures - 1] ?? null;
}

/** The pictures of the posts just below what is on screen: what to load ahead. */
export function picturesAhead<P extends { id: string; media?: readonly { kind: string; url: string; poster?: { url: string } }[] }>(posts: readonly P[], visible: readonly string[], ahead = 3): string[] {
  const seen = new Set(visible);
  let last = -1;
  posts.forEach((post, index) => {
    if (seen.has(post.id)) last = index;
  });
  if (last < 0) return [];
  return posts.slice(last + 1, last + 1 + ahead).flatMap((post) => (post.media ?? []).flatMap((item) => (item.kind === "image" ? [item.url] : item.poster ? [item.poster.url] : [])));
}
