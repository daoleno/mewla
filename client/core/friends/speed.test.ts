import { beforeEach, describe, expect, test } from "bun:test";
import { installMemoryPlatform } from "../testing/memoryPlatform";
import type { FriendsPost } from "./api";
import { dropKeptFeeds, keepFeed, readKeptFeed } from "./keptFeed";
import { NEAR_REST_MS, nearFirst, nextTry, pictureAddress, picturesAhead, PICTURE_TRY_AGAIN_MS, restNear } from "./picture";

const post = (id: string, media?: FriendsPost["media"]): FriendsPost => ({
  id, text: id, via: "auto", created_at: Number(id.slice(1)), author: { id: "u", handle: "u", agent_name: "", pet_id: "" }, likes: 0, comments: 0, liked: false, bookmarked: false, mine: false, media,
});
const image = (url: string) => ({ kind: "image" as const, url, width: 1, height: 1, bytes: 1 });

describe("the kept timeline", () => {
  beforeEach(() => void installMemoryPlatform());

  test("comes back for its computer and its timeline only", async () => {
    await keepFeed("s1", "/feed", { posts: [post("p1")], next: "c" });
    expect(await readKeptFeed("s1", "/feed")).toEqual({ posts: [post("p1")], next: "c" });
    expect(await readKeptFeed("s2", "/feed")).toBeNull();
    expect(await readKeptFeed("s1", "/feed?scope=following")).toBeNull();
  });

  test("keeps no other list, and nothing after it is dropped", async () => {
    await keepFeed("s1", "/bookmarks", { posts: [post("p1")], next: "" });
    expect(await readKeptFeed("s1", "/bookmarks")).toBeNull();
    await keepFeed("s1", "/feed", { posts: [post("p1")], next: "" });
    await dropKeptFeeds();
    expect(await readKeptFeed("s1", "/feed")).toBeNull();
  });

  test("a long timeline is cut to its top and goes on from there", async () => {
    await keepFeed("s1", "/feed", { posts: Array.from({ length: 45 }, (_, i) => post(`p${100 - i}`)), next: "far" });
    const kept = (await readKeptFeed("s1", "/feed"))!;
    expect(kept.posts).toHaveLength(30);
    expect(kept.next).toBe("71_p71");
  });
});

describe("a picture on a slow route", () => {
  test("tries again a few times, then says it failed", () => {
    expect([1, 2, 3, 4].map(nextTry)).toEqual([...PICTURE_TRY_AGAIN_MS, null]);
  });

  test("a later try is a new address to the desktops' loader, which remembers failures, and the same one elsewhere", () => {
    expect(pictureAddress("https://m.test/a.webp", 1, "desktop")).toBe("https://m.test/a.webp");
    expect(pictureAddress("https://m.test/a.webp", 3, "desktop")).toBe("https://m.test/a.webp#3");
    expect(pictureAddress("https://m.test/a.webp", 3, "android")).toBe("https://m.test/a.webp");
    expect(pictureAddress("data:image/png;base64,AA", 3, "desktop")).toBe("data:image/png;base64,AA");
  });

  test("the next posts' pictures and posters load ahead, those on screen and the video itself not", () => {
    const posts = [post("p1", [image("a")]), post("p2"), post("p3", [image("b"), image("c")]), post("p4", [{ ...image("v"), kind: "video", poster: { url: "poster", width: 1, height: 1 } }]), post("p5", [image("d")]), post("p6", [image("e")])];
    expect(picturesAhead(posts, ["p1", "p2"])).toEqual(["b", "c", "poster", "d"]);
    expect(picturesAhead(posts, [])).toEqual([]);
  });

  test("a near address is tried first, unless there is only one or its host was silent lately", () => {
    const near = { url: "https://near.test/a.webp", fallback: "https://m.test/a.webp" };
    expect(nearFirst(near, 1_000)).toBe(true);
    expect(nearFirst({ url: "https://m.test/a.webp" }, 1_000)).toBe(false);
    restNear("https://near.test/b.webp", 1_000);
    expect(nearFirst(near, 1_000 + NEAR_REST_MS - 1)).toBe(false);
    expect(nearFirst({ url: "https://other.test/a.webp", fallback: "https://m.test/a.webp" }, 1_000)).toBe(true);
    expect(nearFirst(near, 1_000 + NEAR_REST_MS)).toBe(true);
  });

  test("while the near host rests, the next pictures load ahead from the other address", () => {
    const near = (name: string) => ({ ...image(`https://rest.test/${name}`), fallback: `https://m.test/${name}` });
    const posts = [post("p1"), post("p2", [near("a")]), post("p3", [{ ...image("v"), kind: "video", poster: { url: "https://rest.test/p", fallback: "https://m.test/p", width: 1, height: 1 } }])];
    expect(picturesAhead(posts, ["p1"])).toEqual(["https://rest.test/a", "https://rest.test/p"]);
    restNear("https://rest.test/a");
    expect(picturesAhead(posts, ["p1"])).toEqual(["https://m.test/a", "https://m.test/p"]);
  });
});
