import { platform } from "../platform";
import type { FriendsPost } from "./api";
import type { PostPage } from "./paging";

/**
 * The first page of Friends' two timelines as this phone last saw it, so opening Friends draws it at once and
 * reads the new one behind it. It belongs to one computer: another one's is never shown, and turning Friends
 * off drops it.
 */
const KEYS: Record<string, string> = {
  "/feed": "mewla:v1:friends_feed",
  "/feed?scope=following": "mewla:v1:friends_feed_following",
};
const KEPT_POSTS = 30;

export async function readKeptFeed(serverId: string, path: string): Promise<PostPage | null> {
  const key = KEYS[path];
  if (!key || !serverId) return null;
  try {
    const kept = JSON.parse((await platform().storage.getItem(key)) ?? "null") as { server?: unknown; posts?: unknown; next?: unknown } | null;
    if (kept?.server !== serverId || !Array.isArray(kept.posts) || kept.posts.length === 0) return null;
    return { posts: kept.posts as FriendsPost[], next: typeof kept.next === "string" ? kept.next : "" };
  } catch {
    return null;
  }
}

/** Keeps the top of a timeline. A page cut short continues after its last post. */
export async function keepFeed(serverId: string, path: string, page: PostPage): Promise<void> {
  const key = KEYS[path];
  if (!key || !serverId) return;
  const posts = page.posts.slice(0, KEPT_POSTS);
  const last = posts[posts.length - 1];
  const next = last && page.posts.length > posts.length ? `${last.created_at}_${last.id}` : page.next;
  await platform().storage.setItem(key, JSON.stringify({ server: serverId, posts, next })).catch(() => {});
}

export async function dropKeptFeeds(): Promise<void> {
  await Promise.all(Object.values(KEYS).map((key) => platform().storage.removeItem(key).catch(() => {})));
}
