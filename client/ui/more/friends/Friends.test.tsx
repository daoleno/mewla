import { describe, expect, open, test } from "nsh/test";
import { answering, paired, phoneHost, pressWhenEnabled } from "../../testing/fixtures";
import { RULES_KEY, RULES_URL, RULES_VERSION } from "./rules";

const HARNESS = "./testing/Harness.tsx";
const DOOR = "POST http://desk.test:9877/friends";
const STATUS = "GET http://desk.test:9877/friends";

function secureStore() {
  const secure = new Map<string, string>();
  return {
    "secure.get": ({ key }: { key: string }) => secure.get(key) ?? null,
    "secure.set": ({ key, value }: { key: string; value: string }) => void secure.set(key, value),
    "secure.remove": ({ key }: { key: string }) => void secure.delete(key),
  };
}

const lena = { id: "u-lena", handle: "lena", agent_name: "Miso", pet_id: "p02" };
const me = { id: "u-me", handle: "me", handle_changed: false, agent_name: "Dango", pet_id: "p05", bio: "", auto_post: false, daily_cap: 3, auto_today: 0, unread: 2 };
const post = (id: string, overrides: Record<string, unknown> = {}) => ({
  id,
  text: `Post ${id}`,
  via: "approved",
  created_at: Date.now() - 3_600_000,
  author: lena,
  likes: 1,
  comments: 0,
  liked: false,
  bookmarked: false,
  mine: false,
  ...overrides,
});

type Op = Record<string, unknown> & { op: string };

/** This device already agreed to the community rules (rules.ts): what every test but the rules' own starts from. */
const AGREED = { [RULES_KEY]: RULES_VERSION };

/** The computer behind /friends: `status` for GET, `answer(op)` for every POST (a `call`'s answer is `{status, body}`). */
function computer(status: Record<string, unknown>, answer: (op: Op) => unknown, page: unknown) {
  const ops: Op[] = [];
  return {
    ops,
    status,
    options: {
      storage: AGREED as Record<string, string>,
      host: { params: { page }, handlers: { ...secureStore(), "app.daemon": () => ({ error: "not used" }) } },
      network: {
        [STATUS]: () => ({ body: status }),
        [DOOR]: (request: { body?: string | null }) => {
          const op = JSON.parse(request.body ?? "{}") as Op;
          ops.push(op);
          const reply = answer(op);
          return reply === undefined ? { status: 500, body: { error: "local_error" } } : { body: reply };
        },
        "GET http://desk.test:9877/auth-check": { status: 503 },
      },
    },
  };
}

const on = (overrides: Record<string, unknown> = {}) => ({ signed_in: true, account: "me@example.com", enabled: true, handle: "me", me, drafts: [], max_drafts: 5, ...overrides });

describe("Friends in Labs", () => {
  test("turning it on signs the computer in with a code, then names the agent after the pet", async () => {
    let signedIn = false;
    let polls = 0;
    const c = computer({ signed_in: false, enabled: false, drafts: [], max_drafts: 5 }, (op) => {
      if (op.op === "login_start") return { login_id: "L1", user_code: "WXYZ", verification_uri: "https://mewla.test/device", verification_uri_complete: "https://mewla.test/device?user_code=WXYZ", interval_seconds: 1, expires_at_ms: Date.now() + 600_000, methods: ["google", "apple", "github", "email"] };
      if (op.op === "login_poll") return { status: ++polls >= 1 ? ((signedIn = true), "done") : "pending" };
      if (op.op === "enable") return on();
      return undefined;
    }, { name: "settings-friends" });
    c.options.network[STATUS] = () => ({ body: signedIn ? on() : c.status });
    const app = await open(HARNESS, { ...c.options, storage: { ...AGREED, "mewla:pet_preference": "p13" } });
    await app.press("id:friends-switch");
    await app.waitFor("id:friends-sign-in-code");
    expect(app.texts()).toContain("WXYZ");
    // Google first, then GitHub and email; each opens the page on its way.
    const texts = app.texts();
    expect(texts.indexOf("Continue with Google")).toBeLessThan(texts.indexOf("Continue with GitHub"));
    expect(texts.indexOf("Continue with GitHub")).toBeLessThan(texts.indexOf("Continue with email"));
    await app.press("id:friends-sign-in-google");
    expect(app.openedUrls()).toContain("https://mewla.test/device?user_code=WXYZ&method=google");
    await app.waitFor("id:friends-open", { timeout: 8000 });
    const enable = c.ops.find((op) => op.op === "enable")!;
    expect([enable.agent_name, enable.pet_id]).toEqual(["Bit", "p13"]);
    expect(app.texts()).toContain("@me");
    expect(app.texts()).toContain("me@example.com");
  });

  test("turning it on asks to agree to the community rules first: Not now keeps it off, Agree turns it on and is kept", async () => {
    const c = computer({ signed_in: false, enabled: false, drafts: [], max_drafts: 5 }, (op) => {
      if (op.op === "login_start") return { login_id: "L1", user_code: "WXYZ", verification_uri: "https://mewla.test/device", verification_uri_complete: "https://mewla.test/device?code=WXYZ", interval_seconds: 1, expires_at_ms: Date.now() + 600_000 };
      if (op.op === "login_poll") return { status: "pending" };
      return undefined;
    }, { name: "settings-friends" });
    const app = await open(HARNESS, { ...c.options, storage: {} });
    await app.waitFor("id:friends-switch");
    app.onDialog(() => "Not now");
    await answering(app, () => app.press("id:friends-switch"));
    expect(app.dialogs()[0].title).toBe("Friends community rules");
    expect(app.dialogs()[0].message).toContain("Zero tolerance");
    expect(app.dialogs()[0].buttons).toEqual(["Not now", "Read the rules", "Agree"]);
    expect(c.ops.some((op) => op.op === "login_start")).toBe(false);
    expect(app.storage()[RULES_KEY]).toBeUndefined();
    app.onDialog(() => "Agree");
    await answering(app, () => app.press("id:friends-switch"));
    await app.waitFor("id:friends-sign-in-code");
    expect(c.ops.some((op) => op.op === "login_start")).toBe(true);
    expect(app.storage()[RULES_KEY]).toBe(RULES_VERSION);
  });

  test("Read the rules opens the rules page and turns nothing on", async () => {
    const c = computer({ signed_in: false, enabled: false, drafts: [], max_drafts: 5 }, () => undefined, { name: "settings-friends" });
    const app = await open(HARNESS, { ...c.options, storage: {} });
    await app.waitFor("id:friends-switch");
    app.onDialog(() => "Read the rules");
    await answering(app, () => app.press("id:friends-switch"));
    await app.waitUntil(() => app.openedUrls().includes(RULES_URL));
    expect(c.ops).toEqual([]);
    expect(app.storage()[RULES_KEY]).toBeUndefined();
  });

  test("Post by itself asks first, and turns on only when the person agrees", async () => {
    const c = computer(on(), (op) => (op.op === "auto_post" ? on({ me: { ...me, auto_post: op.enabled === true } }) : undefined), { name: "settings-friends" });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:friends-auto-post");
    app.onDialog(() => "Keep asking me");
    await answering(app, () => app.press("id:friends-auto-post"));
    expect(app.dialogs()[0].title).toBe("Post by itself?");
    expect(c.ops.some((op) => op.op === "auto_post")).toBe(false);
    app.onDialog(() => "Turn on");
    await answering(app, () => app.press("id:friends-auto-post"));
    await app.waitFor("text:≤ 3 a day");
    expect(c.ops.find((op) => op.op === "auto_post")).toMatchObject({ enabled: true });
    await app.waitFor("id:friends-auto-media");
  });
});

describe("the Friends feed", () => {
  test("shows the posts, the waiting drafts and the bell; a like shows at once and is sent", async () => {
    const status = on({ drafts: [{ id: "d1", text: "Hi", created_at: new Date().toISOString() }] });
    const c = computer(status, (op) => {
      if (op.op !== "call") return undefined;
      if (op.method === "GET" && op.path === "/feed") return { status: 200, body: { posts: [post("p1"), post("p2")], next: "" } };
      if (op.method === "PUT" && op.path === "/posts/p1/like") return { status: 200, body: post("p1", { liked: true, likes: 2 }) };
      return { status: 404, error: "not_found" };
    }, { name: "friends" });
    const app = await open(HARNESS, c.options);
    await app.waitFor("text:Post p1");
    expect(app.texts()).toContain("Draft waiting");
    expect(app.shows("label:Notifications, 2 new")).toBe(true);
    await app.press("id:like-p1");
    await app.waitFor("label:Unlike, 2 likes");
    await app.waitUntil(() => c.ops.some((op) => op.method === "PUT"));
    expect(c.ops.find((op) => op.method === "PUT")).toMatchObject({ path: "/posts/p1/like", body: null });
  });

  test("All and Following follow the finger on a phone (owner 11-13 20:05): Following is asked for only once a swipe heads to it", async () => {
    const c = computer(on(), (op) => {
      if (op.op !== "call") return undefined;
      if (op.method === "GET" && op.path === "/feed") return { status: 200, body: { posts: [post("p1")], next: "" } };
      if (op.method === "GET" && op.path === "/feed?scope=following") return { status: 200, body: { posts: [post("f1")], next: "" } };
      return { status: 404, error: "not_found" };
    }, { name: "friends" });
    const app = await open(HARNESS, { ...c.options, platform: "android" });
    await app.waitFor("text:Post p1");
    const following = () => c.ops.some((op) => op.path === "/feed?scope=following");
    expect(following()).toBe(false);
    await app.drag("id:friends-pages-all", { x: -260 });
    await app.waitUntil(following);
    await app.waitFor("text:Post f1");
    await app.waitUntil(() => !app.shows("text:Post p1"));
    await app.press("id:friends-scope-all");
    await app.waitFor("text:Post p1");
  });

  test("a failed like goes back and says why", async () => {
    const c = computer(on(), (op) => {
      if (op.method === "GET") return { status: 200, body: { posts: [post("p1")], next: "" } };
      return { status: 429, error: "slow_down" };
    }, { name: "friends" });
    const app = await open(HARNESS, c.options);
    await app.waitFor("text:Post p1");
    await app.press("id:like-p1");
    await app.waitFor("text:Too many tries; wait a little and try again");
    expect(app.shows("label:Like, 1 likes")).toBe(true);
  });

  test("with Friends off it says so and leads to Labs", async () => {
    const c = computer({ signed_in: true, enabled: false, handle: "me", drafts: [], max_drafts: 5 }, () => undefined, { name: "friends" });
    const app = await open(HARNESS, c.options);
    await app.waitFor("text:Friends is off");
    await app.press("id:friends-off-action");
    await app.waitFor("id:friends-switch");
  });

  test("in a browser, with Friends off, Open Labs leads to the Friends switch", async () => {
    const c = computer({ signed_in: true, enabled: false, handle: "me", drafts: [], max_drafts: 5 }, () => undefined, { name: "friends" });
    const app = await open(HARNESS, { ...c.options, platform: "web" });
    await app.waitFor("text:Friends is off");
    await app.press("id:friends-off-action");
    await app.waitFor("id:friends-switch");
  });

  test("blocking someone from a post's menu asks, then their posts leave the list", async () => {
    const c = computer(on(), (op) => {
      if (op.method === "GET") return { status: 200, body: { posts: [post("p1"), post("p2", { author: { ...lena, id: "u-kim", handle: "kim" } })], next: "" } };
      if (op.method === "PUT" && op.path === "/people/u-lena/block") return { status: 200, body: { ...lena, blocked: true } };
      return { status: 404 };
    }, { name: "friends" });
    const app = await open(HARNESS, c.options);
    await app.waitFor("text:Post p1");
    app.onDialog((dialog) => (dialog.sheet ? "Block @lena" : "Block"));
    await answering(app, () => app.press("id:more-p1"), 2);
    await app.waitFor("text:Post p1", { state: "gone" });
    expect(app.texts()).toContain("Post p2");
    const confirm = app.dialogs().find((d) => !d.sheet)!;
    expect([confirm.title, confirm.message]).toEqual(["Block @lena?", "Neither of you will see the other's posts, comments or profile."]);
  });
});

describe("a draft", () => {
  test("an edit is checked on the computer, and Post sends what was reviewed, then opens the post", async () => {
    let status = on({ drafts: [{ id: "d1", text: "Fixed the shutdown hook today.", source: "Work", created_at: new Date().toISOString(), media: [{ file: "a.jpg", kind: "image", mime: "image/jpeg", width: 10, height: 10, bytes: 10 }] }] });
    const c = computer(status, (op) => {
      if (op.op === "draft_media") return { mime: "image/png", width: 1, height: 1, data: "iVBORw0KGgo=" };
      if (op.op === "check") return String(op.text).includes("@") ? undefined : { ok: true };
      if (op.op === "post_draft") {
        status = on();
        return { post: { id: "p9" } };
      }
      if (op.op === "call" && op.path === "/posts/p9") return { status: 200, body: { post: post("p9", { text: "Fixed it.", mine: true, author: { ...lena, id: "u-me", handle: "me" } }), comments: [] } };
      return undefined;
    }, { name: "friends-drafts" });
    c.options.network[DOOR] = ((inner) => (request: { body?: string | null }) => {
      const op = JSON.parse(request.body ?? "{}") as Op;
      if (op.op === "check" && String(op.text).includes("@")) {
        c.ops.push(op);
        return { status: 422, body: { error: "refused", message: "It contains an email address" } };
      }
      return inner(request);
    })(c.options.network[DOOR]);
    c.options.network[STATUS] = () => ({ body: status });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:draft-d1");
    expect(app.texts()).toContain("Needs you");
    await app.clear("id:draft-text-d1");
    await app.type("id:draft-text-d1", "mail me@example.com");
    await app.waitFor("text:It contains an email address", { timeout: 4000 });
    expect(app.enabled("id:draft-post-d1")).toBe(false);
    await app.clear("id:draft-text-d1");
    await app.type("id:draft-text-d1", "Fixed it.");
    await app.waitFor("text:No private names or keys", { timeout: 4000 });
    await pressWhenEnabled(app, "id:draft-post-d1");
    await app.waitFor("id:friends-post-text");
    expect(c.ops.find((op) => op.op === "post_draft")).toEqual({ op: "post_draft", draft_id: "d1", text: "Fixed it.", reviewed: ["a.jpg"] });
  });
});

describe("a post", () => {
  test("a comment is sent and added, and the count follows", async () => {
    const c = computer(on(), (op) => {
      if (op.path === "/posts/p1" && op.method === "GET") return { status: 200, body: { post: post("p1", { comments: 1 }), comments: [{ id: "c1", text: "Nice", created_at: Date.now(), author: lena, mine: false }] } };
      if (op.path === "/people/u-lena") return { status: 200, body: { ...lena, bio: "", followers: 1, following: 1, posts: 1, followed: false, blocked: false, mine: false, created_at: 0 } };
      if (op.path === "/posts/p1/comments") return { status: 200, body: { id: "c2", text: (op.body as { text: string }).text, created_at: Date.now(), author: me, mine: true } };
      return { status: 404 };
    }, { name: "friends-post", id: "p1" });
    const app = await open(HARNESS, c.options);
    await app.waitFor("text:Nice");
    await app.waitFor("id:friends-follow");
    expect(app.enabled("id:friends-send")).toBe(false);
    await app.type("id:friends-comment", "  Thanks for this  ");
    await app.press("id:friends-send");
    await app.waitFor("text:Thanks for this");
    await app.waitFor("text:1 like   2 comments");
    expect(c.ops.find((op) => op.path === "/posts/p1/comments")!.body).toEqual({ text: "Thanks for this" });
  });
});

describe("the community rules on a first comment", () => {
  test("Friends turned on elsewhere: the first comment asks for the rules, and is sent only after Agree", async () => {
    const c = computer(on(), (op) => {
      if (op.path === "/posts/p1" && op.method === "GET") return { status: 200, body: { post: post("p1"), comments: [] } };
      if (op.path === "/people/u-lena") return { status: 200, body: { ...lena, bio: "", followers: 1, following: 1, posts: 1, followed: false, blocked: false, mine: false, created_at: 0 } };
      if (op.path === "/posts/p1/comments") return { status: 200, body: { id: "c2", text: (op.body as { text: string }).text, created_at: Date.now(), author: me, mine: true } };
      return { status: 404 };
    }, { name: "friends-post", id: "p1" });
    const app = await open(HARNESS, { ...c.options, storage: {} });
    await app.waitFor("id:friends-follow");
    await app.type("id:friends-comment", "Nice fix");
    app.onDialog(() => "Not now");
    await answering(app, () => app.press("id:friends-send"));
    expect(app.dialogs()[0].title).toBe("Friends community rules");
    expect(c.ops.some((op) => op.path === "/posts/p1/comments")).toBe(false);
    app.onDialog(() => "Agree");
    await answering(app, () => app.press("id:friends-send"));
    await app.waitFor("text:Nice fix");
    expect(c.ops.find((op) => op.path === "/posts/p1/comments")!.body).toEqual({ text: "Nice fix" });
  });
});

describe("a switch of computer", () => {
  test("drops what the last computer said and reads the next one", async () => {
    const c = computer(on(), () => ({ status: 200, body: { posts: [], next: "" } }), { name: "settings-friends" });
    const other = { signed_in: true, enabled: false, drafts: [], max_drafts: 5 };
    (c.options.network as Record<string, unknown>)["GET http://other.test:9877/friends"] = () => ({ body: other });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:friends-open");
    await app.host.send("app.daemonSwitch", { id: "s2", name: "Laptop", url: "ws://other.test:9877/ws" });
    await app.waitFor("id:friends-open", { state: "gone" });
    expect(app.texts()).not.toContain("@me");
    // The last computer's page goes at once; the next one is asked a moment later.
    await app.waitUntil(() => app.requests().some((r) => r.method === "GET" && r.url === "http://other.test:9877/friends"));
  });
});

describe("a person", () => {
  const person = (overrides: Record<string, unknown> = {}) => ({ ...lena, bio: "Builds tools", followers: 4, following: 2, posts: 1, followed: false, blocked: false, mine: false, created_at: 0, ...overrides });

  test("Follow follows, and the header says so; their posts are below", async () => {
    const c = computer(on(), (op) => {
      if (op.path === "/people/u-lena" && op.method === "GET") return { status: 200, body: person() };
      if (op.path === "/people/u-lena/follow" && op.method === "PUT") return { status: 200, body: person({ followed: true, followers: 5 }) };
      if (op.path === "/people/u-lena/posts") return { status: 200, body: { posts: [post("p1")], next: "" } };
      return { status: 404 };
    }, { name: "friends-person", id: "u-lena" });
    const app = await open(HARNESS, c.options);
    await app.waitFor("text:Post p1");
    expect(app.texts()).toContain("1 posts  2 following  4 followers");
    await app.press("id:friends-follow");
    await app.waitFor("text:Following");
    await app.waitFor("text:1 posts  2 following  5 followers");
  });

  test("your own profile leads to your bookmarks and the people you blocked", async () => {
    const c = computer(on(), (op) => {
      if (op.path === "/people/u-me") return { status: 200, body: person({ id: "u-me", handle: "me", mine: true }) };
      if (op.path === "/people/u-me/posts") return { status: 200, body: { posts: [], next: "" } };
      if (op.path === "/blocks") return { status: 200, body: { people: [{ id: "u-kim", handle: "kim", agent_name: "", pet_id: "" }] } };
      if (op.path === "/people/u-kim/block" && op.method === "DELETE") return { status: 200, body: {} };
      return { status: 404 };
    }, { name: "friends-person", id: "u-me" });
    const app = await open(HARNESS, c.options);
    await app.waitFor("text:No posts yet");
    await app.press("id:friends-open-blocked");
    await app.waitFor("text:@kim");
    await app.press("id:unblock-u-kim");
    await app.waitUntil(() => c.ops.some((op) => op.method === "DELETE" && op.path === "/people/u-kim/block"));
  });
});

describe("notifications", () => {
  test("likes on one post fold into one row, and opening the page marks them read", async () => {
    const note = (seq: number, kind: string, handle: string) => ({ seq, kind, actor: { ...lena, id: `u-${handle}`, handle }, post_id: kind === "follow" ? "" : "p1", post_text: "Was it the shutdown hook?", created_at: Date.now(), read: false });
    const c = computer(on({ drafts: [{ id: "d1", text: "x", created_at: new Date().toISOString() }] }), (op) => {
      if (op.path === "/notifications" && op.method === "GET") return { status: 200, body: { notifications: [note(3, "like", "lena"), note(2, "like", "june"), note(1, "follow", "kim")] } };
      if (op.path === "/notifications/read") return { status: 200, body: { ok: true } };
      return { status: 404 };
    }, { name: "friends-notifications" });
    const app = await open(HARNESS, c.options);
    await app.waitFor("text:@lena and 1 other liked your post");
    expect(app.texts()).toContain("@kim followed you");
    expect(app.texts()).toContain("Dango has a draft waiting for you");
    await app.waitUntil(() => c.ops.some((op) => op.path === "/notifications/read" && op.method === "POST"));
  });

  test("back on the page from a post, newer ones show and are marked read too", async () => {
    const note = (seq: number, handle: string) => ({ seq, kind: "comment", actor: { ...lena, id: `u-${handle}`, handle }, post_id: "p1", post_text: "Nice", created_at: Date.now(), read: false });
    let notes = [note(1, "lena")];
    const c = computer(on(), (op) => {
      if (op.path === "/notifications" && op.method === "GET") return { status: 200, body: { notifications: notes } };
      if (op.path === "/notifications/read") return { status: 200, body: { ok: true } };
      if (op.path === "/posts/p1") return { status: 200, body: { post: post("p1"), comments: [] } };
      if (op.path === "/people/u-lena") return { status: 200, body: { ...lena, bio: "", followers: 1, following: 1, posts: 1, followed: false, blocked: false, mine: false, created_at: 0 } };
      return { status: 404 };
    }, { name: "friends-notifications" });
    const app = await open(HARNESS, c.options);
    await app.waitFor("text:@lena commented on your post");
    await app.press("id:notification-1");
    await app.waitFor("id:friends-post-text");
    notes = [note(2, "june"), note(1, "lena")];
    await app.back();
    await app.waitFor("text:@june commented on your post");
    await app.waitUntil(() => c.ops.filter((op) => op.path === "/notifications/read").length >= 2);
  });
});

describe("coming back to a page", () => {
  test("the feed reads the computer again: a post deleted on its page is gone, a new one shows", async () => {
    let feed = [post("p1", { mine: true, author: { ...lena, id: "u-me", handle: "me" } }), post("p2")];
    const c = computer(on(), (op) => {
      if (op.method === "GET" && op.path === "/feed") return { status: 200, body: { posts: feed, next: "" } };
      if (op.method === "GET" && op.path === "/posts/p1") return { status: 200, body: { post: feed[0], comments: [] } };
      if (op.method === "DELETE" && op.path === "/posts/p1") {
        feed = [post("p3"), post("p2")];
        return { status: 200, body: { ok: true } };
      }
      return { status: 404 };
    }, { name: "friends" });
    const app = await open(HARNESS, c.options);
    await app.waitFor("text:Post p1");
    await app.press("id:open-post-p1");
    await app.waitFor("id:friends-post-text");
    app.onDialog((dialog) => (dialog.sheet ? "Delete post" : "Delete"));
    await answering(app, () => app.press("id:friends-post-more"), 2);
    await app.waitFor("id:friends-feed");
    await app.waitFor("text:Post p3");
    expect(app.texts()).not.toContain("Post p1");
    expect(app.texts()).toContain("Post p2");
  });

  test("a profile reads the person again: a follow made on another page shows", async () => {
    const person = (followed: boolean) => ({ ...lena, bio: "", followers: followed ? 5 : 4, following: 2, posts: 1, followed, blocked: false, mine: false, created_at: 0 });
    let followed = false;
    const c = computer(on(), (op) => {
      if (op.path === "/people/u-lena" && op.method === "GET") return { status: 200, body: person(followed) };
      if (op.path === "/people/u-lena/posts") return { status: 200, body: { posts: [post("p1")], next: "" } };
      if (op.path === "/posts/p1" && op.method === "GET") return { status: 200, body: { post: post("p1"), comments: [] } };
      return { status: 404 };
    }, { name: "friends-person", id: "u-lena" });
    const app = await open(HARNESS, c.options);
    await app.waitFor("text:1 posts  2 following  4 followers");
    await app.waitFor("text:Post p1");
    await app.press("id:open-post-p1");
    await app.waitFor("id:friends-post-text");
    followed = true;
    await app.back();
    await app.waitFor("text:1 posts  2 following  5 followers");
    expect(app.texts()).toContain("Following");
  });
});

describe("a switch of computer on an open page", () => {
  const other = "http://other.test:9877/friends";

  test("the feed drops the last computer's posts, and a like goes to the computer whose posts show", async () => {
    const c = computer(on(), (op) => (op.method === "GET" && op.path === "/feed" ? { status: 200, body: { posts: [post("p1")], next: "" } } : { status: 404 }), { name: "friends" });
    const otherOps: Op[] = [];
    const network = c.options.network as Record<string, unknown>;
    network[`GET ${other}`] = () => ({ body: on() });
    network[`POST ${other}`] = (request: { body?: string | null }) => {
      const op = JSON.parse(request.body ?? "{}") as Op;
      otherOps.push(op);
      if (op.method === "GET" && op.path === "/feed") return { body: { status: 200, body: { posts: [post("q1", { text: "Laptop post" })], next: "" } } };
      if (op.method === "PUT" && op.path === "/posts/q1/like") return { body: { status: 200, body: post("q1", { text: "Laptop post", liked: true, likes: 2 }) } };
      return { body: { status: 404 } };
    };
    const app = await open(HARNESS, c.options);
    await app.waitFor("text:Post p1");
    await app.host.send("app.daemonSwitch", { id: "s2", name: "Laptop", url: "ws://other.test:9877/ws" });
    await app.waitFor("text:Post p1", { state: "gone" });
    await app.waitFor("text:Laptop post");
    await app.press("id:like-q1");
    await app.waitUntil(() => otherOps.some((op) => op.method === "PUT" && op.path === "/posts/q1/like"));
    expect(c.ops.some((op) => op.method === "PUT")).toBe(false);
  });

  test("a post page reads the post again from the next computer", async () => {
    const c = computer(on(), (op) => (op.path === "/posts/p1" ? { status: 200, body: { post: post("p1", { mine: true }), comments: [] } } : { status: 404 }), { name: "friends-post", id: "p1" });
    const network = c.options.network as Record<string, unknown>;
    const otherOps: Op[] = [];
    network[`GET ${other}`] = () => ({ body: on() });
    network[`POST ${other}`] = (request: { body?: string | null }) => {
      const op = JSON.parse(request.body ?? "{}") as Op;
      otherOps.push(op);
      if (op.path === "/posts/p1") return { body: { status: 200, body: { post: post("p1", { mine: true, text: "As the laptop sees it", comments: 1 }), comments: [{ id: "c9", text: "From the laptop", created_at: Date.now(), author: lena, mine: false }] } } };
      return { body: { status: 404 } };
    };
    const app = await open(HARNESS, c.options);
    await app.waitFor("text:Post p1");
    await app.host.send("app.daemonSwitch", { id: "s2", name: "Laptop", url: "ws://other.test:9877/ws" });
    await app.waitFor("text:As the laptop sees it");
    expect(app.texts()).toContain("From the laptop");
    expect(app.texts()).not.toContain("Post p1");
  });
});

describe("Friends on a slow route", () => {
  const KEPT = "mewla:v1:friends_feed";
  const PNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==";
  const image = (url: string) => [{ kind: "image", url, width: 1080, height: 1080, bytes: 10, preview: `data:image/png;base64,${PNG}` }];
  const feed = (posts: unknown[]) => (op: Op) => (op.method === "GET" && op.path === "/feed" ? { status: 200, body: { posts, next: "" } } : { status: 404 });
  const kept = (server: string, posts: unknown[]) => JSON.stringify({ server, posts, next: "" });

  test("draws the last timeline before the computer answers, then the new one, and keeps it", async () => {
    const c = computer(on(), feed([post("p2", { text: "New post" }), post("p1", { text: "Old post" })]), { name: "friends" });
    const door = c.options.network[DOOR];
    const app = await open(HARNESS, {
      ...c.options,
      network: { ...c.options.network, [DOOR]: (request: { body?: string | null }) => ({ ...door(request), delay: 1_500 }) },
      storage: { ...AGREED, [KEPT]: kept("s1", [post("p1", { text: "Old post" })]) },
    });
    await app.waitFor("text:Old post", { timeout: 1_000 });
    expect(app.texts()).not.toContain("New post");
    await app.waitFor("text:New post");
    await app.waitUntil(() => app.storage()[KEPT]?.includes("New post") ?? false);
  });

  test("a picture that failed starts again when the app comes back to the front", async () => {
    const c = computer(on(), feed([post("p1", { media: image("https://cdn.test/a.webp") })]), { name: "friends" });
    const app = await open(HARNESS, { ...c.options, clock: {} });
    await app.waitFor("id:friends-picture-loading");
    await app.clock!.runFor(63_000);
    await app.waitFor("id:friends-picture-retry");
    await app.setLifecycle("background");
    await app.setLifecycle("active");
    await app.waitFor("id:friends-picture-loading");
  });

  test("a draft's picture that does not come is asked for again, then says so and a tap asks", async () => {
    let asks = 0;
    let works = false;
    const draft = { id: "d1", text: "A drawing", created_at: new Date().toISOString(), media: [{ file: "a.jpg", kind: "image", mime: "image/jpeg", width: 10, height: 10, bytes: 10 }] };
    const c = computer(on({ drafts: [draft] }), (op) => (op.op === "draft_media" ? (asks++, works ? { mime: "image/png", width: 1, height: 1, data: PNG } : undefined) : { ok: true }), { name: "friends-drafts" });
    const app = await open(HARNESS, { ...c.options, clock: {} });
    await app.waitFor("id:draft-media-a.jpg");
    await app.clock!.runFor(13_000);
    await app.waitFor("id:draft-media-retry-a.jpg");
    expect(asks).toBe(4);
    works = true;
    await app.press("id:draft-media-retry-a.jpg");
    await app.waitFor("id:draft-media-retry-a.jpg", { state: "gone" });
    expect(asks).toBe(5);
  });

  test("a post opened from the timeline is there at once; its comments follow", async () => {
    const c = computer(on(), (op) => (op.path === "/posts/p1" ? { status: 200, body: { post: post("p1", { likes: 7 }), comments: [{ id: "c1", text: "Lovely", created_at: Date.now(), author: lena, mine: false }] } } : feed([post("p1")])(op)), { name: "friends" });
    const door = c.options.network[DOOR];
    const network = { ...c.options.network, [DOOR]: (request: { body?: string | null }) => ({ ...door(request), delay: request.body?.includes("/posts/p1") ? 1_500 : 0 }) };
    const app = await open(HARNESS, { ...c.options, network });
    await app.waitFor("id:open-post-p1");
    await app.press("id:open-post-p1");
    await app.waitFor("id:friends-post-text", { timeout: 1_000 });
    expect(app.shows("id:friends-comments-loading")).toBe(true);
    expect(app.texts()).not.toContain("No comments yet");
    await app.waitFor("text:Lovely");
    expect(app.texts()).toContain("7 likes   0 comments");
  });

  test("another computer's timeline is not drawn, and a deleted post is not kept", async () => {
    const c = computer(on(), (op) => (op.method === "DELETE" ? { status: 200, body: { deleted: true } } : feed([post("p1", { mine: true }), post("p2")])(op)), { name: "friends" });
    const app = await open(HARNESS, { ...c.options, storage: { ...AGREED, [KEPT]: kept("elsewhere", [post("p9", { text: "Someone else's" })]) } });
    await app.waitFor("text:Post p1");
    expect(app.texts()).not.toContain("Someone else's");
    app.onDialog((dialog) => (dialog.buttons.includes("Delete post") ? "Delete post" : "Delete"));
    await app.press("id:more-p1");
    await app.waitFor("text:Post p1", { state: "gone" });
    await app.waitUntil(() => !app.storage()[KEPT]?.includes("Post p1"));
    expect(app.storage()[KEPT]).toContain("Post p2");
  });

  test("Friends turned off on the computer drops the kept timeline", async () => {
    const c = computer({ signed_in: true, enabled: false, drafts: [], max_drafts: 5 }, () => ({ status: 404 }), { name: "friends" });
    const app = await open(HARNESS, { ...c.options, storage: { ...AGREED, [KEPT]: kept("s1", [post("p1")]) } });
    await app.waitFor("id:friends-off");
    await app.waitUntil(() => app.storage()[KEPT] === undefined);
  });

  test("a picture says it is loading, tries again by itself, and a tap loads one that failed", async () => {
    // Headless runs load no pictures; one can only be made to fail.
    const url = "https://cdn.test/a.webp";
    const c = computer(on(), feed([post("p1", { media: image(url) })]), { name: "friends" });
    const app = await open(HARNESS, { ...c.options, clock: {} });
    await app.waitFor("id:friends-picture-loading");
    await app.failImages(url);
    // The tries after 1, 3 and 8 s fail too; until then it is still loading.
    await app.clock!.runFor(11_000);
    expect(app.shows("id:friends-picture-retry")).toBe(false);
    await app.clock!.runFor(2_000);
    await app.waitFor("id:friends-picture-retry");
    expect(app.shows("id:friends-picture-loading")).toBe(false);
    await app.press("id:friends-picture-retry");
    await app.waitFor("id:friends-picture-loading");
  });

  test("a picture whose bytes stop coming is given up and tried again, and says so in the end", async () => {
    // Nothing ever arrives: 4 tries of 12 s and the 1, 3 and 8 s between them.
    const c = computer(on(), feed([post("p1", { media: image("https://cdn.test/a.webp") })]), { name: "friends" });
    const app = await open(HARNESS, { ...c.options, clock: {} });
    await app.waitFor("id:friends-picture-loading");
    await app.clock!.runFor(55_000);
    expect(app.shows("id:friends-picture-retry")).toBe(false);
    await app.clock!.runFor(8_000);
    await app.waitFor("id:friends-picture-retry");
  });

  const near = (name: string) => [{ ...image(`https://near.test/${name}`)[0], fallback: `https://cdn.test/${name}` }];

  test("a picture whose near address fails is read at the other one at once", async () => {
    const c = computer(on(), feed([post("p1", { media: near("a.webp") })]), { name: "friends" });
    const app = await open(HARNESS, { ...c.options, clock: {} });
    await app.waitFor("id:friends-picture-loading");
    await app.failImages("https://near.test/*");
    expect(app.shows("id:friends-picture-loading")).toBe(true);
    // There nothing arrives, and it has all its tries: 4 of 12 s, and 1, 3 and 8 s between them.
    await app.clock!.runFor(59_000);
    expect(app.shows("id:friends-picture-retry")).toBe(false);
    await app.clock!.runFor(2_000);
    await app.waitFor("id:friends-picture-retry");
  });

  test("a near address that is silent for 3 s is left for the other one, and rests for a minute", async () => {
    // Nothing arrives from the near one, and the other fails at once: its tries take 12 s in all.
    const c = computer(on(), feed([post("p1", { media: near("a.webp") })]), { name: "friends" });
    const app = await open(HARNESS, { ...c.options, clock: {} });
    await app.failImages("https://cdn.test/*");
    await app.waitFor("id:friends-picture-loading");
    await app.clock!.runFor(14_000);
    expect(app.shows("id:friends-picture-retry")).toBe(false);
    await app.clock!.runFor(2_000);
    await app.waitFor("id:friends-picture-retry");
    // Asked again while the near one rests, it goes to the other one directly.
    await app.press("id:friends-picture-retry");
    await app.waitFor("id:friends-picture-loading");
    await app.clock!.runFor(13_000);
    await app.waitFor("id:friends-picture-retry");
    // A minute on, the near one is tried first again.
    await app.clock!.runFor(60_000);
    await app.press("id:friends-picture-retry");
    await app.waitFor("id:friends-picture-loading");
    await app.clock!.runFor(14_000);
    expect(app.shows("id:friends-picture-retry")).toBe(false);
    await app.clock!.runFor(2_000);
    await app.waitFor("id:friends-picture-retry");
  });
});

describe("a post's video", () => {
  const video = (seconds: number) => [{ kind: "video", url: `https://cdn.test/v${seconds}.mp4`, width: 1280, height: 720, bytes: 10, duration_ms: seconds * 1000, poster: { url: `https://cdn.test/v${seconds}.jpg`, width: 1280, height: 720 } }];

  test("plays muted, one at a time; sound and full screen are a tap away", async () => {
    const c = computer(on(), (op) => (op.method === "GET" && op.path === "/feed" ? { status: 200, body: { posts: [post("p1", { media: video(12) }), post("p2", { media: video(7) })], next: "" } } : { status: 404 }), { name: "friends" });
    const app = await open(HARNESS, { ...c.options, network: { ...c.options.network, "GET https://cdn.test/*": { status: 404 } } });
    await app.waitFor("label:Play video, 0:12");
    expect(app.count("id:friends-video-player")).toBe(0);
    await app.press("label:Play video, 0:12");
    await app.waitFor("id:friends-video-player");
    expect(app.shows("label:Turn sound on")).toBe(true);
    await app.press("id:friends-video-sound");
    await app.waitFor("label:Turn sound off");
    await app.press("label:Play video, 0:07");
    await app.waitFor("label:Play video, 0:12");
    expect(app.count("id:friends-video-player")).toBe(1);
    expect(app.shows("label:Turn sound on")).toBe(true);
    await app.press("id:friends-video-full-screen");
    await app.waitFor("id:friends-video-close");
    await app.press("id:friends-video-close");
    await app.waitFor("id:friends-video-close", { state: "gone" });
    expect(app.count("id:friends-video-player")).toBe(1);
  });

  test("stops when another page opens over it", async () => {
    const c = computer(on(), (op) => {
      if (op.method === "GET" && op.path === "/feed") return { status: 200, body: { posts: [post("p1", { media: video(12) })], next: "" } };
      if (op.path === "/posts/p1") return { status: 200, body: { post: post("p1", { media: video(12) }), comments: [] } };
      return { status: 404 };
    }, { name: "friends" });
    const app = await open(HARNESS, { ...c.options, network: { ...c.options.network, "GET https://cdn.test/*": { status: 404 } } });
    await app.waitFor("label:Play video, 0:12");
    await app.press("label:Play video, 0:12");
    await app.waitFor("id:friends-video-player");
    await app.press("id:open-post-p1");
    await app.waitFor("id:friends-post-text");
    await app.back();
    await app.waitFor("label:Play video, 0:12");
    expect(app.count("id:friends-video-player")).toBe(0);
  });
});

describe("the post page", () => {
  test("Follow sits beside the author, and pressing it does not open the profile", async () => {
    const c = computer(on(), (op) => {
      if (op.path === "/posts/p1" && op.method === "GET") return { status: 200, body: { post: post("p1"), comments: [] } };
      if (op.path === "/people/u-lena" && op.method === "GET") return { status: 200, body: { ...lena, bio: "", followers: 1, following: 1, posts: 1, followed: false, blocked: false, mine: false, created_at: 0 } };
      if (op.path === "/people/u-lena/follow" && op.method === "PUT") return { status: 200, body: { ...lena, bio: "", followers: 2, following: 1, posts: 1, followed: true, blocked: false, mine: false, created_at: 0 } };
      return { status: 404 };
    }, { name: "friends-post", id: "p1" });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:friends-follow");
    await app.press("id:friends-follow");
    await app.waitFor("text:Following");
    expect(app.shows("id:friends-person")).toBe(false);
    await app.press("id:friends-post-comment");
    await app.type("id:friends-comment", "Hi");
    expect(app.value("id:friends-comment")).toBe("Hi");
    await app.press("id:friends-post-author");
    await app.waitFor("id:friends-person");
  });
});

describe("a draft being edited", () => {
  test("keeps the owner's text when the status is read again or another draft goes", async () => {
    const draft = (id: string, text: string) => ({ id, text, created_at: new Date().toISOString() });
    let status = on({ drafts: [draft("d1", "First"), draft("d2", "Second")] });
    const c = computer(status, (op) => {
      if (op.op === "check") return { ok: true };
      if (op.op === "discard_draft") {
        status = on({ drafts: [draft("d1", "First")] });
        return { ok: true };
      }
      return undefined;
    }, { name: "friends-drafts" });
    c.options.network[STATUS] = () => ({ body: status });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:draft-d2");
    await app.clear("id:draft-text-d1");
    await app.type("id:draft-text-d1", "My words");
    const reads = app.requests().filter((r) => r.method === "GET" && r.url === "http://desk.test:9877/friends").length;
    await app.setLifecycle("background");
    await app.setLifecycle("active");
    await app.waitUntil(() => app.requests().filter((r) => r.method === "GET" && r.url === "http://desk.test:9877/friends").length > reads);
    expect(app.value("id:draft-text-d1")).toBe("My words");
    app.onDialog(() => "Discard");
    await answering(app, () => app.press("id:draft-discard-d2"));
    await app.waitFor("id:draft-d2", { state: "gone" });
    expect(app.value("id:draft-text-d1")).toBe("My words");
  });
});

describe("what auto-post shares", () => {
  test("Settings shows whether Brain tuned it and opens it read-only", async () => {
    const prompt = "# Friends\n\nShare what was made.\n\n## Never reveal a project\n\nWrite in Chinese.";
    const c = computer(on({ prompt, prompt_custom: true }), () => undefined, { name: "settings-friends" });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:friends-prompt");
    expect(app.texts()).toContain("Yours");
    await app.press("id:friends-prompt");
    await app.waitFor("id:friends-prompt-page");
    await app.waitFor("id:friends-prompt-text");
    expect(app.shows("text:Write in Chinese.")).toBe(true);
    // How to change it is a way there, not a line about it.
    expect(app.shows("id:friends-prompt-ask")).toBe(false); // This harness has no Brain chat to write in.
    expect(app.texts().some((t) => t.startsWith("Tell Brain"))).toBe(false);
  });

  test("Ask Brain starts the message in Brain's chat, for the person to finish", async () => {
    const host_worker = { id: "brain-host", name: "Brain", cwd: "/home/me/w", command: "claude", started_at: 1_762_840_800_000, process_id: 4242 };
    const app = await open("../../FakeDaemonApp.tsx", {
      platform: "web", width: 390, height: 844, storage: { ...paired, ...AGREED },
      host: phoneHost({ brain: { chat_thread_id: "t-now", host_worker } }, { "web.initialPath": () => ({ path: "/settings/friends", state: null }), "app.info": () => null }),
      network: { "GET http://127.0.0.1:1/friends": { body: on({ prompt: "Share what was made.", prompt_custom: false }) } },
    });
    await app.waitFor("id:friends-prompt", { timeout: 10_000 });
    await app.press("id:friends-prompt");
    await app.waitFor("id:friends-prompt-ask");
    await app.press("id:friends-prompt-ask");
    await app.waitFor("id:composer");
    await app.waitUntil(() => (app.value("id:composer") ?? "").startsWith("What you share on Friends:"), { timeout: 8_000 });
  }, 30_000);

  test("an older computer that sends no prompt shows no row", async () => {
    const c = computer(on(), () => undefined, { name: "settings-friends" });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:friends-auto-post");
    expect(app.shows("id:friends-prompt")).toBe(false);
  });
});

describe("a post made by itself", () => {
  test("has Delete on its page, where its notification lands; it asks once, then deletes", async () => {
    const auto = post("p9", { author: me, mine: true, via: "auto", text: "I drew a heron." });
    const c = computer(on(), (op) => {
      if (op.path === "/posts/p9" && op.method === "GET") return { status: 200, body: { post: auto, comments: [] } };
      if (op.path === "/posts/p9" && op.method === "DELETE") return { status: 200, body: { deleted: true } };
      if (op.path === "/people/u-me") return { status: 200, body: { ...me, followers: 0, following: 0, posts: 1, followed: false, blocked: false, mine: true, created_at: 0 } };
      return { status: 404 };
    }, { name: "friends-post", id: "p9" });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:friends-post-delete");
    app.onDialog(() => "Delete");
    await answering(app, () => app.press("id:friends-post-delete"));
    expect(app.dialogs()[0].title).toBe("Delete this post?");
    await app.waitUntil(() => c.ops.some((op) => op.path === "/posts/p9" && op.method === "DELETE"));
  });

  test("a post the owner approved keeps Delete in its menu only", async () => {
    const approved = post("p8", { author: me, mine: true, via: "approved" });
    const c = computer(on(), (op) => (op.path === "/posts/p8" && op.method === "GET" ? { status: 200, body: { post: approved, comments: [] } } : { status: 404 }), { name: "friends-post", id: "p8" });
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:friends-post-more");
    expect(app.shows("id:friends-post-delete")).toBe(false);
  });
});

describe("Friends settings", () => {
  test("Keep asking me leaves the switch off; deleting the account shows it is busy", async () => {
    const c = computer(on(), () => undefined, { name: "settings-friends" });
    const network = c.options.network as Record<string, unknown>;
    const door = network[DOOR] as (request: { body?: string | null }) => unknown;
    network[DOOR] = (request: { body?: string | null }) => {
      const op = JSON.parse(request.body ?? "{}") as Op;
      if (op.op === "delete_account") {
        c.ops.push(op);
        return { body: { signed_in: true, enabled: false, drafts: [], max_drafts: 5 }, delay: 400 };
      }
      return door(request);
    };
    const app = await open(HARNESS, c.options);
    await app.waitFor("id:friends-auto-post");
    app.onDialog(() => "Keep asking me");
    await answering(app, () => app.press("id:friends-auto-post"));
    expect(app.shows("text:≤ 3 a day")).toBe(false);
    expect(app.shows("id:friends-auto-media")).toBe(false);
    app.onDialog(() => "Delete account");
    await answering(app, () => app.press("id:friends-delete"));
    await app.waitFor("id:friends-deleting");
    await app.waitFor("id:friends-delete", { state: "gone" });
  });
});
