/**
 * How a timeline picture loads on a slow route. The picture hosts are far from some people, and a connection
 * there can stop without an error: the system then waits a minute for the next byte and does not try again.
 * So a try that brings no bytes for a while is given up for a new one, a failed one is tried again a few
 * times, and only then does the picture say it failed (a tap tries again).
 */
export const PICTURE_STALL_MS = 12_000;
export const PICTURE_TRY_AGAIN_MS = [1_000, 3_000, 8_000] as const;

/**
 * A picture may come with two addresses: a copy near the reader and the picture's own host, which is far. The near
 * one is tried first and gets much less patience, as it answers in a fraction of a second or something is wrong; a
 * try that fails there goes to the other address at once. When it was silent or slow, the next pictures leave it
 * alone for a while, so an outage costs one wait and not one for every picture.
 */
export const NEAR_STALL_MS = 3_000;
/** How long the whole picture has there, bytes coming or not. */
export const NEAR_WHOLE_MS = 5_000;
export const NEAR_REST_MS = 60_000;

const restingUntil = new Map<string, number>();
const host = (address: string) => address.split("/", 3).join("/");

/** The near host of `address` was silent or slow. */
export function restNear(address: string, now = Date.now()): void {
  restingUntil.set(host(address), now + NEAR_REST_MS);
}

/** Whether to try a picture's near address: it has another one, and the near host was neither silent nor slow lately. */
export function nearFirst(picture: { url: string; fallback?: string }, now = Date.now()): boolean {
  return !!picture.fallback && now >= (restingUntil.get(host(picture.url)) ?? 0);
}

export type PictureState = "loading" | "shown" | "failed";

/** What a picture does after its `failures`-th try that brought nothing: try again after that many ms, or say it failed. */
export function nextTry(failures: number): number | null {
  return PICTURE_TRY_AGAIN_MS[failures - 1] ?? null;
}

/**
 * The address of a picture's `attempt`-th try. The desktops' image loader answers a failed address from memory
 * for 30 s, so a later try there names it anew by a fragment, which no server sees. The phones' loader asks again,
 * and keeps a picture on disk by its address, so there it stays as it is.
 */
export function pictureAddress(src: string, attempt: number, os: string): string {
  return attempt > 1 && os === "desktop" && /^https?:/i.test(src) ? `${src}#${attempt}` : src;
}

/** The pictures of the posts just below what is on screen: what to load ahead. */
export function picturesAhead<P extends { id: string; media?: readonly { kind: string; url: string; fallback?: string; poster?: { url: string; fallback?: string } }[] }>(posts: readonly P[], visible: readonly string[], ahead = 3): string[] {
  const seen = new Set(visible);
  let last = -1;
  posts.forEach((post, index) => {
    if (seen.has(post.id)) last = index;
  });
  if (last < 0) return [];
  return posts.slice(last + 1, last + 1 + ahead).flatMap((post) => (post.media ?? []).flatMap((item) => (item.kind === "image" ? [item] : item.poster ? [item.poster] : []))).map((picture) => (picture.fallback && !nearFirst(picture) ? picture.fallback : picture.url));
}
