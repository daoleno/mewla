import { describe, expect, open, test } from "nsh/test";
import { COLUMNS, WORDS } from "../../core/feed/columns";
import { phoneHost } from "../testing/fixtures";

// The Feed as a person uses it (FeedApp.tsx): the cat that opens it, the page, what it tells the computer, and nothing of it while off.
async function scene(params: Record<string, unknown> = {}, shared: string[] = [], storage: Record<string, string> = {}, width = 390, hosts: Record<string, (data: never) => unknown> = {}) {
  const app = await open("./FeedApp.tsx", { platform: "android", width, height: Number(params.high ?? 844), host: { ...phoneHost({}, { ...hosts, "app.feedAsked": () => null, "files.shareText": (data: unknown) => { shared.push((data as { text: string }).text); return null; } }), params }, storage });
  await app.waitFor("id:composer", { timeout: 10_000 });
  await app.wait(500);
  return app;
}
type Scene = Awaited<ReturnType<typeof scene>>;
const asked = (app: Scene) => app.host.posts().filter((post) => post.name === "app.feedAsked").map((post) => post.data as Record<string, unknown>);
/** The cat has a paper from the Feed with it. */
const fetched = (app: Scene) => app.shows("label:Feed, something new");
const openFeed = async (app: Scene) => {
  await app.press("id:box-cat");
  await app.waitFor("id:feed-list", { timeout: 5_000 });
  await app.wait(500);
};
/** A card's own page, out of the stream. */
const openCard = async (app: Scene, id = "fc-1") => {
  await app.press(`id:feed-card-${id}`);
  await app.waitFor("id:feed-card-page", { timeout: 5_000 });
  await app.wait(500);
};
const place = (app: Scene, id: string) => { const at = app.layout(`id:feed-card-${id}`); return at && [at.x, at.y, at.width, at.height].map(Math.round); };
/** The stream pulled down at its start. */
const pull = (app: Scene) => app.drag("id:feed-list", { y: 320 });

describe("the cat on the message box", () => {
  test("a tap opens the Feed; what is new the cat has fetched and reads, seen once", async () => {
    const app = await scene({ high: 480 });
    expect([app.shows("id:box-cat"), fetched(app), app.shows("id:home-cat")]).toEqual([true, true, false]);
    await openFeed(app);
    expect(app.shows("Kettle 4 rests at any degree you set")).toBe(true);
    expect(asked(app).filter((one) => one.action !== "read")).toEqual([{ action: "seen", round: "r2" }]);
    await app.wait(1_500);
    await app.press("id:page-back");
    await app.wait(500);
    // What they had before them was read; what stands further down is still something new.
    const read = () => asked(app).filter((one) => one.action === "read").flatMap((one) => one.cards as string[]);
    expect([app.shows("id:feed-list"), app.shows("id:box-cat"), fetched(app), read().includes("fc-1"), read().includes("fc-5")]).toEqual([false, true, true, true, false]);
    await openFeed(app);
    for (let i = 0; i < 2; i++) {
      await app.wait(1_200);
      await app.scroll("id:feed-list", 300);
    }
    await app.wait(1_500);
    expect([...read()].sort()).toEqual(["fc-1", "fc-2", "fc-3", "fc-4", "fc-5"]);
    await app.press("id:page-back");
    await app.wait(500);
    expect([app.shows("id:box-cat"), fetched(app)]).toEqual([true, false]);
  });

  test("it reads on under words in the box and while Brain works; for a question it pats first, then reads on", async () => {
    const app = await scene();
    await app.type("id:composer", "And the shelf?");
    await app.host.send("feed.cat", { works: true });
    await app.waitFor("id:box-cat-news", { timeout: 6_000 });
    await app.wait(800);
    expect([fetched(app), app.shows("id:box-cat-news"), app.shows("id:box-cat-work")]).toEqual([true, true, false]);
    const asks = await scene({ ask: true });
    await asks.waitFor("id:box-cat-ask", { timeout: 5_000 });
    await asks.waitFor("id:box-cat-news", { timeout: 8_000 });
    await openFeed(asks);
  });

  test("it reads on whatever lies on the box or stands in it, and covers none of its buttons, at 320 too", async () => {
    const app = await scene({}, [], {}, 320, {
      "files.pick": () => [1, 2, 3, 4].map((n) => ({ uri: `content://picker/plan${n}.pdf`, name: `plan ${n}.pdf`, mimeType: "application/pdf", size: 2048 })),
      "files.upload": ({ fileUri }: { fileUri: string }) => ({ status: 200, body: JSON.stringify({ path: `/state/uploads/${fileUri.split("/").at(-1)}`, name: "plan.pdf" }) }),
      "files.cancel": () => null, "files.thumbnail": () => null,
    });
    const clear = (target: string) => {
      const [cat, other] = [app.layout("id:box-cat")!, app.layout(target)!];
      expect([target, cat.y + cat.height <= other.y || other.x >= cat.x + cat.width || other.x + other.width <= cat.x]).toEqual([target, true]);
    };
    expect(fetched(app)).toBe(true);
    for (const [lies, close] of [["quote", "id:composer-quote-remove"], ["work", "id:about-work-remove"]] as const) {
      await app.host.send("feed.cat", { lies });
      await app.wait(300);
      expect([lies, fetched(app)]).toEqual([lies, true]);
      clear(close);
    }
    await app.host.send("feed.cat", { lies: "nothing" });
    await app.wait(300);
    expect(fetched(app)).toBe(true);
    await app.press("id:composer-plus");
    await app.waitFor("id:attach-files");
    await app.wait(300);
    await app.press("id:attach-files");
    await app.waitFor("id:attachment-state-ready", { timeout: 5_000 });
    expect(fetched(app)).toBe(true);
    clear("id:composer-field");
  });

  test("it takes the drawn ways with the page in front, and holds its still with the keyboard up, a page over it or reduced motion", async () => {
    const app = await scene({ seen: true });
    const clips = () => ["rest", "work", "ask", "news", "rest-work", "work-rest", "rest-ask", "ask-rest", "rest-type", "rest-down", "down-news"].filter((clip) => app.shows(`id:box-cat-${clip}`));
    const works = (on: boolean) => app.host.send("feed.cat", { works: on });
    await works(true);
    await app.waitFor("id:box-cat-rest-work", { timeout: 3_000 });
    await app.waitFor("id:box-cat-work", { timeout: 3_000 });
    await app.setKeyboardHeight(300);
    await app.wait(1_200);
    expect([clips(), app.shows("id:box-cat-work-still")]).toEqual([[], true]);
    await works(false);
    await app.wait(1_200);
    expect([clips(), app.shows("id:box-cat-type-still")]).toEqual([[], true]);
    await app.setKeyboardHeight(0);
    await app.waitFor("id:box-cat-rest", { timeout: 5_000 });
    await openFeed(app);
    await works(true);
    await app.wait(1_200);
    expect(clips()).toEqual([]);
    const calm = await open("./FeedApp.tsx", { platform: "android", width: 390, height: 844, reducedMotion: true, host: phoneHost({}, { "app.feedAsked": () => null }) });
    await calm.waitFor("id:box-cat-news-still", { timeout: 10_000 });
    await calm.host.send("feed.cat", { works: true });
    await calm.wait(1_200);
    expect(calm.shows("id:box-cat-news-still")).toBe(true);
    await openFeed(calm);
    // Nothing unread any more.
    await calm.host.send("feed.now", { rounds: [] });
    await calm.press("id:page-back");
    await calm.waitFor("id:box-cat-work-still", { timeout: 3_000 });
    expect(["news", "work", "rest-work", "news-down"].some((clip) => calm.shows(`id:box-cat-${clip}`))).toBe(false);
  });

  test("no clip begins while the thread moves: Android would draw it late, and the cat be gone meanwhile", async () => {
    const app = await scene({ seen: true });
    await app.host.send("feed.cat", { long: true });
    await app.waitFor("id:box-cat-rest", { timeout: 3_000 });
    const ways = () => ["rest-down", "down-rest"].filter((way) => app.shows(`id:box-cat-${way}`));
    await app.scroll("id:brain-chat", -300);
    await app.wait(300);
    expect([ways(), app.shows("id:box-cat-rest"), app.shows("id:box-cat-rest-still")]).toEqual([[], true, true]);
    await app.scroll("id:brain-chat", -300);
    await app.wait(400);
    expect([ways(), app.shows("id:box-cat-rest-still")]).toEqual([[], true]);
    await app.waitFor("id:box-cat-rest-down", { timeout: 3_000 });
  });

  test("the computer page keeps its ways in: the title, and a row in Brain's menu", async () => {
    const app = await scene();
    await app.press("id:brain-menu");
    await app.waitFor("id:brain-menu-computer", { timeout: 5_000 });
    await app.press("id:brain-menu-computer");
    await app.waitFor("id:cat-panel", { timeout: 5_000 });
    const again = await scene();
    await again.press("id:home-brain");
    await again.waitFor("id:cat-panel", { timeout: 5_000 });
  });

  test("on the web and the Mac the computer's name opens the computer page, and the key goes to the Feed and back", async () => {
    for (const [platform, width] of [["web", 1280], ["macos", 1280], ["macos", 900]] as const) {
      const app = await open("./FeedApp.tsx", { platform, width, height: 800, host: phoneHost({}, { "app.feedAsked": () => null }) });
      await app.waitFor("id:box-cat", { timeout: 10_000 });
      await app.wait(500);
      expect([app.shows("id:home-cat"), app.shows("id:home-cat-mark")]).toEqual([false, false]);
      const name = width === 900 ? "id:home-computer-open" : "id:pane-computer-open";
      await app.press("id:box-cat");
      await app.waitFor("id:feed-card-fc-1", { timeout: 5_000 });
      await app.keyboard.press("mod+j");
      await app.wait(500);
      expect(app.shows("id:feed-card-fc-1")).toBe(false);
      await app.keyboard.press("mod+j");
      await app.waitFor("id:feed-card-fc-1", { timeout: 5_000 });
      await app.keyboard.press("escape");
      await app.wait(500);
      expect(app.shows("id:feed-card-fc-1")).toBe(false);
      await app.press(name);
      await app.waitFor("id:computers", { timeout: 5_000 });
    }
  });

  test("in a wide window the Feed has its own place in the bar at the foot, marked while it or a card shows, with a dot while something is unread; none while it is off", async () => {
    const wide = async (params: Record<string, unknown>, width = 1280, platform: "web" | "macos" = "web") => {
      const app = await open("./FeedApp.tsx", { platform, width, height: 800, host: { ...phoneHost({}, { "app.feedAsked": () => null }), params } });
      await app.waitFor("id:mac-place-calendar", { timeout: 10_000 });
      await app.wait(500);
      return app;
    };
    const here = (app: Awaited<ReturnType<typeof wide>>, key: string) => app.shows(`id:mac-place-${key} >> id:selected-well`);
    // The pane's foot, and the Mac's rail when the pane is folded.
    for (const [width, platform] of [[1280, "web"], [900, "macos"]] as const) {
      const app = await wide({}, width, platform);
      expect([app.shows("id:mac-place-feed-dot"), here(app, "feed"), here(app, "brain")]).toEqual([true, false, true]);
      expect(app.accessibility("id:mac-place-feed")!.label).toBe("Feed");
      await app.press("id:mac-place-feed");
      await app.waitFor("id:feed-card-fc-1", { timeout: 5_000 });
      expect([here(app, "feed"), here(app, "brain")]).toEqual([true, false]);
      await app.press("id:feed-card-fc-1");
      await app.waitFor("id:feed-card-page", { timeout: 5_000 });
      expect(here(app, "feed")).toBe(true);
      await app.press("id:mac-place-calendar");
      await app.wait(400);
      expect([here(app, "feed"), here(app, "calendar")]).toEqual([false, true]);
    }
    expect((await wide({ seen: true })).shows("id:mac-place-feed-dot")).toBe(false);
    expect((await wide({ feed: "off" })).shows("id:mac-place-feed")).toBe(false);
  });

  test("off, or on a computer without a feed, the cat is in the header and nothing of the Feed is in the app", async () => {
    for (const feed of ["off", "old"]) {
      const app = await scene({ feed });
      expect([app.shows("id:home-cat"), app.shows("id:box-cat"), app.shows("id:home-brain")]).toEqual([true, false, false]);
      await app.press("id:brain-menu");
      await app.waitFor("id:brain-menu-workspace", { timeout: 5_000 });
      expect(app.shows("id:brain-menu-computer")).toBe(false);
      expect(asked(app)).toEqual([]);
    }
  });

  test("a computer that went back to a Mewla without a feed has its cat in the header again; one only out of reach keeps it on the box", async () => {
    const on = { "mewla:v1:feed_on": JSON.stringify(["s1"]) };
    for (const feed of ["old", "404"]) {
      const app = await scene({ feed }, [], on);
      await app.waitFor("id:home-cat", { timeout: 5_000 });
      expect(app.shows("id:box-cat")).toBe(false);
    }
    const away = await scene({ feed: "away" }, [], on);
    await away.wait(1500);
    expect([away.shows("id:box-cat"), away.shows("id:home-cat")]).toEqual([true, false]);
  });
});

describe("the Feed", () => {
  test("a card's page asks Brain about it, and the words and the answer stand there; a mark on the card says so", async () => {
    const app = await scene();
    await openFeed(app);
    await openCard(app);
    await app.type("id:composer", "Is it sold here?");
    await app.press("id:send");
    await app.waitFor("id:feed-talk", { timeout: 5_000 });
    await app.waitFor("It is sold here from March.", { timeout: 5_000 });
    await app.press("id:page-back");
    await app.waitFor("id:feed-card-fc-1", { timeout: 5_000 });
    expect(app.accessibility("id:feed-card-fc-1")!.label).toMatch(/Talked about$/);
    // Marks stand where there is something to mark; the site is on the card's page alone.
    expect(["fc-1", "fc-3"].map((id) => app.shows(`id:feed-marks-${id}`))).toEqual([true, false]);
    expect(app.shows("text:kitchen.example.com")).toBe(false);
    // The card over the message in the chat leads to its page, and back to the chat.
    await app.press("id:page-back");
    await app.waitFor("id:user-message-work", { timeout: 5_000 });
    await app.press("id:user-message-work");
    await app.waitFor("id:feed-card-page", { timeout: 5_000 });
    await app.press("id:page-back");
    await app.wait(400);
    expect([app.shows("id:feed-card-page"), app.shows("id:feed-list"), app.shows("id:user-message-work")]).toEqual([false, false, true]);
  });

  test("a question takes a file, and the answer stands clear of the page's foot", async () => {
    const app = await scene({ high: 600 }, [], {}, 390, {
      "files.pick": () => [{ uri: "content://picker/plan.pdf", name: "plan.pdf", mimeType: "application/pdf", size: 2048 }],
      "files.upload": () => ({ status: 200, body: JSON.stringify({ path: "/state/uploads/plan.pdf", name: "plan.pdf" }) }),
      "files.cancel": () => null, "files.thumbnail": () => null,
    });
    await openFeed(app);
    const end = (target: string) => { const at = app.layout(target)!; return at.y + at.height; };
    await openCard(app);
    await app.press("id:composer-plus");
    await app.waitFor("id:attach-files");
    await app.wait(300);
    await app.press("id:attach-files");
    await app.waitFor("id:attachment-state-ready", { timeout: 5_000 });
    await app.press("id:send");
    await app.waitFor("id:feed-talk-file", { timeout: 5_000 });
    expect(app.shows("label:You: plan.pdf")).toBe(true);
    await app.waitFor("It is sold here from March.", { timeout: 5_000 });
    await app.waitUntil(() => end("id:feed-talk-answer") <= 600, { timeout: 3_000 });
  });

  test("two columns, each day under its name, from top to bottom from new to old; a read card is where it is, only calmer", async () => {
    const app = await scene();
    await app.host.send("feed.days");
    await app.wait(300);
    await openFeed(app);
    await app.setViewport(390, 2600);
    await app.wait(500);
    const ids = ["fc-1", "fc-2", "fc-3", "fc-4", "fc-5", "fc-10", "fc-11", "fc-12", "fc-13", "fc-14", "fc-0"];
    const at = ids.map((id) => place(app, id)!);
    expect(new Set(at.map(([x]) => x)).size).toBe(2);
    // A picture may step in before a cover of words, by a few places: over all it is from new to old.
    at.forEach((one, i) => { if (i > 3) expect(one[1]!).toBeGreaterThanOrEqual(at[i - 4]![1]!); });
    expect(app.texts("id:feed-day").length).toBeGreaterThanOrEqual(2);
    expect(app.texts("id:feed-day")[0]).toMatch(/Today|Yesterday/);
    const colour = (words: string) => app.spanStyle(`text:${words}`).color;
    const [unread, was] = ["Kettle 4 rests at any degree you set", "The night train to the coast runs again in spring"];
    const ink = colour(unread);
    expect(ink === colour(was)).toBe(false);
    await app.wait(1_500);
    expect([colour(unread), asked(app).some((one) => one.action === "read")]).toEqual([ink, true]);
    // Opened again: quiet, and nothing has moved.
    await app.press("id:page-back");
    await app.wait(400);
    await openFeed(app);
    await app.wait(300);
    expect([ids.map((id) => place(app, id)!), colour(unread)]).toEqual([at, colour(was)]);
  });

  test("nothing moves while the pictures come, and the words have the room they were given", async () => {
    const app = await open("./FeedApp.tsx", { platform: "android", width: 390, height: 2000, host: { ...phoneHost({}, { "app.feedAsked": () => null }), params: {} } });
    await app.waitFor("id:box-cat", { timeout: 10_000 });
    await app.press("id:box-cat");
    await app.waitFor("id:feed-card-fc-1", { timeout: 5_000 });
    const all = () => ["fc-1", "fc-2", "fc-3", "fc-4", "fc-5", "fc-0"].map((id) => place(app, id));
    const first = all();
    await app.wait(1_500);
    expect(all()).toEqual(first);
    expect(first.every(Boolean)).toBe(true);
  });

  test("back from a card, and after a turn, the stream is where it was; far down only what is near the screen is drawn", async () => {
    const app = await scene();
    await app.host.send("feed.long", 300);
    await app.wait(300);
    await openFeed(app);
    for (let i = 0; i < 4; i++) await app.scroll("id:feed-list", 1_500);
    await app.wait(300);
    const drawn = () => Array.from({ length: 300 }, (_, i) => `fc-l${i}`).filter((id) => app.layout(`id:feed-card-${id}`));
    const seen = () => drawn().map((id) => [id, place(app, id)]);
    expect(drawn().length).toBeLessThan(40);
    const before = seen();
    const middle = drawn().find((id) => { const at = app.layout(`id:feed-card-${id}`)!; return at.y > 200 && at.y < 500; })!;
    await openCard(app, middle);
    await app.press("id:page-back");
    await app.wait(500);
    expect(seen()).toEqual(before);
    const top = drawn().find((id) => { const at = app.layout(`id:feed-card-${id}`)!; return at.y + at.height > 60; })!;
    await app.setViewport(700, 390);
    await app.wait(400);
    const now = app.layout(`id:feed-card-${top}`)!;
    expect(now.y < 390 && now.y + now.height > 0).toBe(true);
  });

  test("more columns on a wider window, one for very large text, and from the right in a language that is read so", async () => {
    const columns = async (width: number, more: object = {}, language = "") => {
      const app = await open("./FeedApp.tsx", { platform: "android", width, height: 1200, host: { ...phoneHost({}, { "app.feedAsked": () => null }), params: {} }, ...more });
      await app.waitFor("id:box-cat", { timeout: 10_000 });
      if (language) await app.host.send("feed.language", language);
      await app.press("id:box-cat");
      await app.waitFor("id:feed-card-fc-1", { timeout: 5_000 });
      await app.wait(300);
      return ["fc-1", "fc-2", "fc-3", "fc-4"].map((id) => place(app, id)).filter(Boolean).map((at) => at![0]!);
    };
    const [phone, tablet, large, mirrored] = await Promise.all([columns(390), columns(820), columns(390, { fontScale: 1.6 }), columns(390, {}, "ar")]);
    expect([new Set(phone).size, new Set(tablet).size, new Set(large).size]).toEqual([2, 4, 1]);
    expect([phone[0]! < phone[1]!, mirrored[0]! > mirrored[1]!]).toEqual([true, true]);
  });

  test("a card's page says when it came, and of an old page its day; a press there opens it", async () => {
    const app = await scene();
    await app.host.send("feed.days");
    await app.wait(300);
    await openFeed(app);
    await app.setViewport(390, 2600);
    await app.wait(300);
    await openCard(app, "fc-10");
    expect(app.texts().some((text) => /^7h · page from [A-Z][a-z]{2} \d+(, \d{4})?$/.test(text))).toBe(true);
    await app.press("id:feed-source");
    await app.wait(300);
    expect(asked(app).at(-1)).toEqual({ action: "card", card: "fc-10", did: "open" });
  });

  test("a card that flew past is unread still, one the page came to rest on was read", async () => {
    // So low a window that the test's slow scroll leaves no card in it for a second.
    const app = await scene({ high: 480 });
    await app.host.send("feed.long", 60);
    await app.press("id:box-cat");
    await app.waitFor("id:feed-stream", { timeout: 5_000 });
    const id = (one: number) => `fc-l${one}`;
    const all = Array.from({ length: 60 }, (_, i) => i);
    const there = () => all.filter((one) => { const at = app.layout(`id:feed-card-${id(one)}`); return at && at.y > -at.height && at.y < 480; });
    const before = there();
    await app.scroll("id:feed-list", 2800);
    const after = there();
    await app.wait(1_800);
    const read = asked(app).filter((one) => one.action === "read").flatMap((one) => one.cards as string[]);
    const flew = all.filter((one) => one < Math.min(...after) && !before.includes(one));
    expect(flew.length).toBeGreaterThan(3);
    expect([flew.filter((one) => read.includes(id(one))), after.some((one) => read.includes(id(one)))]).toEqual([[], true]);
  });

  test("on a card's page a picture opens large among its own, and a video plays there, with sound, then large", async () => {
    const app = await scene();
    await openFeed(app);
    await openCard(app);
    expect(app.shows("1 / 3")).toBe(true);
    await app.press("label:Picture 1 of 3");
    await app.waitFor("id:picture-viewer", { timeout: 5_000 });
    await app.press("label:Close");
    await app.wait(400);
    await app.press("id:page-back");
    await app.wait(400);
    // In the stream it is a still: nothing plays there.
    expect([app.shows("id:feed-marks-fc-2"), app.shows("id:feed-film-player")]).toEqual([true, false]);
    await openCard(app, "fc-2");
    await app.press("label:Play the video, 1:23");
    await app.waitFor("id:feed-film-player", { timeout: 5_000 });
    expect(asked(app)).toContainEqual({ action: "card", card: "fc-2", did: "open" });
    await app.press("id:feed-film-large");
    await app.waitFor("id:feed-film-close", { timeout: 5_000 });
    await app.press("id:feed-film-close");
    await app.wait(400);
    await app.press("id:feed-film-stop");
    await app.wait(300);
    expect([app.shows("id:feed-film-player"), app.shows("label:Play the video, 1:23")]).toEqual([false, true]);
  });

  // Owner 12-30: a title cut with "…" in the stream. The lines are the ones drawn, in the system's own font and size of text.
  for (const [width, fontScale] of [[320, 1], [390, 1], [390, 1.3], [390, 2], [1280, 1]] as const) {
    test(`a title of any length stands there whole, and its card is as high as it takes, at ${width} and text of ${fontScale}`, async () => {
      const app = await open("./FeedApp.tsx", { platform: "android", width, height: 6000, fontScale, host: { ...phoneHost({}, { "app.feedAsked": () => null }), params: {} } });
      await app.waitFor("id:box-cat", { timeout: 10_000 });
      const titles = [
        "The night train to the coast runs again from 23 March, with sleeping cars and a carriage for bicycles, dogs and very tall lamps",
        "山中钟声合唱团1月9日起在湖边老茶馆连唱六晚，《灯下听雨》全本首次公开，凭旧票根可以免费入场再听一遍",
        "Kettle 4.10.2 发布：默认水温改为 80°C，旧款 Kettle 3 仍可用 KETTLE_COMPAT 开关",
        "Donaudampfschifffahrtsgesellschaftskapitänsmütze gefunden",
        "A kettle",
      ];
      const cards = titles.flatMap((headline, i) => [[], [{ path: "/state/feed/1.jpg", width: 320, height: 200 }]].map((pictures, k) => (
        { id: `t${i}${k}`, headline, why: "", url: "https://example.com", source: "example.com", published: "", pictures, read: false })));
      await app.host.send("feed.now", { rounds: [{ id: "t", made_at: new Date().toISOString(), seen: true, cards }] });
      await openFeed(app);
      await app.wait(600);
      for (const { id, headline } of cards) {
        const [box, title] = [app.layout(`id:feed-card-${id}`)!, app.layout(`id:feed-title-${id}`)!];
        const style = app.texts().includes(headline);
        const left = box.y + box.height - (title.y + title.height);
        // Its foot is ten points under the last line: no line over the edge, none left empty.
        expect([id, style, left >= 8 && left <= 12]).toEqual([id, true, true]);
      }
    });
  }

  test("a good wide picture stands across both columns, whole, and its title large; it opens like any card", async () => {
    const app = await scene();
    await app.host.send("feed.wide");
    await openFeed(app);
    const [stream, card, title] = [app.layout("id:feed-stream")!, app.layout("id:feed-card-fc-1")!, app.layout("id:feed-title-fc-1")!];
    // Both columns are whole points wide: one point may be left at the side.
    expect(Math.round(card.x)).toBe(COLUMNS.side);
    expect(stream.width - 2 * COLUMNS.side - card.width).toBeLessThanOrEqual(1);
    // Its picture is 1200 x 675: the title begins under all of it.
    expect(Math.abs(title.y - card.y - card.width * 0.5625 - WORDS.spread.over)).toBeLessThan(1.5);
    await openCard(app);
    expect(Math.round(app.layout("id:feed-gallery")!.height)).toBe(Math.round(390 * 0.5625));
  });

  test("a card is kept and shared as its headline and link alone; one wanted less keeps its place, moves nothing, and comes back", async () => {
    const shared: string[] = [];
    const app = await scene({}, shared);
    await openFeed(app);
    await openCard(app);
    await app.press("id:feed-save");
    await app.press("id:feed-share");
    await app.wait(300);
    expect(shared).toEqual(["Kettle 4 rests at any degree you set\nhttps://example.com/fc-1"]);
    await app.press("id:page-back");
    await app.wait(300);
    await app.press("id:feed-saved");
    await app.wait(300);
    expect([app.shows("id:feed-card-fc-1"), app.shows("id:feed-card-fc-2")]).toEqual([true, false]);
    await app.press("id:feed-saved");
    await app.wait(300);
    const at = () => ["fc-1", "fc-2", "fc-3", "fc-4"].map((id) => place(app, id));
    const before = at();
    await openCard(app);
    await app.press("id:feed-less");
    await app.waitFor("id:feed-undo-fc-1", { timeout: 5_000 });
    await app.wait(400);
    expect([app.shows("id:feed-card-page"), app.shows("Kettle 4 rests at any degree you set"), at()]).toEqual([false, false, before]);
    await app.press("id:feed-undo-fc-1");
    await app.waitFor("Kettle 4 rests at any degree you set", { timeout: 5_000 });
    expect(asked(app).filter((one) => one.action === "card").map((one) => one.did)).toEqual(["save", "less", "more"]);
  });

  test("a long press on a card offers its few actions, and opens nothing", async () => {
    const app = await scene();
    await openFeed(app);
    let offered: string[] = [];
    app.onDialog((dialog) => { offered = dialog.buttons; return "Save"; });
    await app.longPress("id:feed-card-fc-1");
    await app.wait(500);
    expect(offered).toEqual(["Save", "Share", "Open its page", "Less like this", "Cancel"]);
    expect([app.shows("id:feed-card-page"), asked(app).at(-1)]).toEqual([false, { action: "card", card: "fc-1", did: "save" }]);
  });

  test("a wish said another way takes the place of the one before", async () => {
    const app = await scene();
    await openFeed(app);
    await app.press("id:feed-steer");
    await app.waitFor("id:feed-said-list", { timeout: 5_000 });
    await app.press("label:Change: More about trains, less about phones");
    await app.wait(300);
    await app.type("id:composer", " or films");
    await app.press("id:send");
    await app.wait(800);
    const told = asked(app).filter((one) => ["say", "unsay"].includes(String(one.action))).map((one) => [one.action, one.text, Boolean(one.at)]);
    expect(told).toEqual([["say", "More about trains, less about phones or films", true]]);
    expect([app.shows("label:Change: More about trains, less about phones"), app.shows("label:Change: More about trains, less about phones or films")]).toEqual([false, true]);
  });

  test("a change that is left takes nothing with it: the box emptied, or the wish taken back", async () => {
    const app = await scene();
    await openFeed(app);
    await app.press("id:feed-steer");
    await app.waitFor("id:feed-said-list", { timeout: 5_000 });
    await app.press("label:Change: More about trains, less about phones");
    await app.wait(300);
    app.clear("id:composer");
    await app.wait(300);
    await app.type("id:composer", "Museums");
    await app.press("id:send");
    await app.wait(800);
    await app.press("label:Change: The best of a site for makers");
    await app.wait(300);
    await app.press("label:Take back: The best of a site for makers");
    await app.wait(800);
    await app.type("id:composer", "Bridges");
    await app.press("id:send");
    await app.wait(800);
    expect(asked(app).filter((one) => ["say", "unsay"].includes(String(one.action))).map((one) => [one.action, one.text, Boolean(one.at)])).toEqual([["say", "Museums", false], ["unsay", undefined, true], ["say", "Bridges", false]]);
    expect(app.shows("label:Change: More about trains, less about phones")).toBe(true);
  });

  test("on a low screen with the keyboard up the wishes keep to the room there is, and their close within reach", async () => {
    const app = await scene({ high: 568 }, [], {}, 320);
    await openFeed(app);
    await app.press("id:feed-steer");
    await app.waitFor("id:feed-said-list", { timeout: 5_000 });
    await app.setKeyboardHeight(253);
    for (const words of ["Museums in cities I travel to", "Small films made by hand, the stranger the better", "Trains at night"]) {
      await app.type("id:composer", words);
      await app.press("id:send");
      await app.wait(700);
    }
    const [close, field] = [app.layout("id:feed-steer-close")!, app.layout("id:composer-field")!];
    expect(close.y).toBeGreaterThan(0);
    expect(field.y + field.height).toBeLessThanOrEqual(568 - 253);
  });

  test("what a scheduled action brings is in the Feed under its name, and its page in Calendar leads there and says where results are read", async () => {
    const app = await scene({ digest: true });
    await openFeed(app);
    await openCard(app, "fc-d1");
    expect(app.texts()).toContain("Makers’ digest · clock.example.com");
    await app.press("id:page-back");
    await app.wait(500);
    // What has no card is said, and is there in the whole result.
    await app.press("text:4 more in Makers’ digest");
    await app.waitFor("id:calendar-run-page", { timeout: 5_000 });
    await app.press("label:Back");
    await app.press("label:Back");
    await app.press("label:Back");
    await app.wait(400);
    await app.host.send("links.open", { url: "mewla://calendar?id=digest" });
    await app.waitFor("id:item-results", { timeout: 5_000 });
    expect([app.shows("id:item-results >> text:Feed"), app.shows("id:item-skipped")]).toEqual([true, false]);
    await app.press("id:item-open-feed");
    await app.waitFor("id:feed-card-fc-d1", { timeout: 5_000 });
    await app.press("label:Back");
    await app.waitFor("id:item-results", { timeout: 5_000 });
    await app.press("id:item-results");
    await app.waitFor("id:item-results >> text:Chat", { timeout: 5_000 });
  });

  test("an action that waits for its last result to be read says so, and nothing of the Feed is on its page while it is off", async () => {
    const waits = await scene({ digest: true });
    await waits.host.send("links.open", { url: "mewla://calendar?id=digest" });
    await waits.waitFor("id:item-skipped", { timeout: 5_000 });
    const off = await scene({ digest: true, feed: "off" });
    await off.host.send("links.open", { url: "mewla://calendar?id=digest" });
    await off.waitFor("id:edit-item", { timeout: 5_000 });
    expect(off.shows("id:item-results")).toBe(false);
  });

  test("what the person says about it is kept there and taken back; what the computer refuses is said and undone", async () => {
    const app = await scene();
    await openFeed(app);
    await app.press("id:feed-steer");
    await app.waitFor("More about trains, less about phones", { timeout: 5_000 });
    await app.type("id:composer", "Less about kettles");
    await app.press("id:send");
    await app.waitFor("label:Take back: Less about kettles", { timeout: 5_000 });
    await app.press("label:Take back: Less about kettles");
    await app.wait(400);
    expect(app.shows("Less about kettles")).toBe(false);
    await app.press("id:feed-steer-close");
    await app.host.send("feed.refuse", "The feed is off.");
    await openCard(app);
    await app.press("id:feed-save");
    await app.waitFor("id:feed-toast", { timeout: 5_000 });
    await app.wait(300);
    expect([app.shows("The feed is off."), app.shows("label:Save")]).toEqual([true, true]);
  });

  test("the end of the stream is quiet: nothing is asked of the computer there", async () => {
    const app = await scene();
    await openFeed(app);
    await app.scroll("id:feed-list", 200);
    await app.wait(500);
    expect(app.shows("Three ways to keep basil through winter")).toBe(true);
    expect(asked(app).filter((one) => one.action !== "read")).toEqual([{ action: "seen", round: "r2" }]);
    expect([app.shows("id:turning"), app.shows("id:feed-new")]).toEqual([false, false]);
  });

  test("asked to look, only the icon in the head turns: nothing is pushed down, and what comes waits behind its number", async () => {
    const app = await scene({ takes: 1200 });
    await openFeed(app);
    const at = () => ["fc-1", "fc-2", "fc-3"].map((id) => place(app, id));
    const before = at();
    await pull(app);
    await app.waitFor("id:turning", { timeout: 2_000 });
    expect([at(), app.shows("label:Looking for new things")]).toEqual([before, true]);
    // Asked again meanwhile it goes on as it is.
    await app.press("id:feed-again");
    await app.waitFor("1 new", { timeout: 5_000 });
    expect(app.shows("id:turning")).toBe(true);
    await app.waitFor("2 new", { timeout: 5_000 });
    await app.wait(300);
    expect([at(), app.shows("id:turning"), app.shows("label:Look again"), app.shows("A pocket star map")]).toEqual([before, false, true, false]);
    expect(asked(app).filter((one) => one.action === "again").length).toBe(1);
    await app.press("id:feed-new");
    await app.waitFor("A pocket star map", { timeout: 5_000 });
    expect(app.shows("id:feed-new")).toBe(false);
  });

  test("what comes while they read further down waits behind New, and moves nothing", async () => {
    const app = await scene({ takes: 1500 });
    // The computer has not taken in yet that the round on top was looked at, as a slow one: the page still watches that round.
    await app.host.send("feed.refuse", "Busy.");
    await openFeed(app);
    await app.host.send("feed.refuse", "");
    const start = app.layout("id:feed-card-fc-1")!.y;
    await pull(app);
    await app.waitFor("id:turning", { timeout: 2_000 });
    await app.scroll("id:feed-list", 500);
    await app.wait(100);
    const y = () => app.layout("id:feed-card-fc-3")!.y;
    const reading = y();
    await app.waitFor("id:feed-new", { timeout: 5_000 });
    await app.wait(2_000);
    expect(Math.abs(y() - reading)).toBeLessThan(1);
    expect(asked(app).some((one) => one.round === "r3")).toBe(false);
    await app.press("id:feed-new");
    await app.waitFor("A pocket star map", { timeout: 5_000 });
    await app.wait(500);
    expect([app.shows("id:feed-new"), app.shows("A lamp that follows the moon"), asked(app).some((one) => one.round === "r3")]).toEqual([false, true, true]);
    // All the way up: the first card stands where the first one stood.
    expect(Math.abs(app.layout("id:feed-card-fc-9")!.y - start)).toBeLessThan(1);
  });

  test("cards the computer brought by itself wait behind New, also at the start: nothing moves under the person", async () => {
    const app = await scene({ takes: 400 });
    await openFeed(app);
    const at = () => ["fc-1", "fc-2", "fc-3"].map((id) => place(app, id));
    const before = at();
    await app.host.send("feed.look", 400);
    await app.waitFor("id:feed-new", { timeout: 5_000 });
    await app.wait(900);
    expect(at()).toEqual(before);
    await app.press("id:feed-new");
    await app.waitFor("A pocket star map", { timeout: 5_000 });
    await app.wait(300);
    // They stand over the others, which are in the columns they were in.
    expect(at().map((one) => one![0])).toEqual(before.map((one) => one![0]));
  });

  test("opened while a round is still being made, its next cards wait too", async () => {
    const app = await scene({ takes: 2500 });
    await app.host.send("feed.look", 2500);
    await app.waitFor("label:Feed, something new", { timeout: 6_000 });
    await app.wait(2_600);
    await openFeed(app);
    const at = () => ["fc-9", "fc-1", "fc-2"].map((id) => place(app, id));
    const before = at();
    expect([before.every(Boolean), app.shows("id:turning")]).toEqual([true, true]);
    await app.waitFor("1 new", { timeout: 6_000 });
    expect([at(), app.shows("A lamp that follows the moon")]).toEqual([before, false]);
  });

  test("left while it looks, it goes on, and the cat has it afterwards", async () => {
    const app = await scene({ takes: 800 });
    await openFeed(app);
    await pull(app);
    await app.waitFor("id:turning", { timeout: 2_000 });
    await app.press("id:page-back");
    await app.wait(300);
    // Back while it still looks: the icon turns on.
    await openFeed(app);
    expect(app.shows("id:turning")).toBe(true);
    await app.press("id:page-back");
    await app.waitFor("label:Feed, something new", { timeout: 5_000 });
  });

  test("a failed background update leaves one notice above the old cards", async () => {
    const app = await scene();
    const trouble = "Web search failed.";
    await app.host.send("feed.now", { trouble });
    await app.wait(400);
    await openFeed(app);
    await app.waitFor("id:feed-issue", { timeout: 3000 });
    expect([app.shows(trouble), app.shows("id:feed-toast"), app.shows("id:feed-card-fc-1")]).toEqual([true, false, true]);
    expect(app.texts("id:feed-batch")[0]).toMatch(/^Latest cards · [A-Z][a-z]{2} \d+, \d{4}, \d+:\d{2} [AP]M$/);
    const at = app.layout("id:feed-issue")!;
    expect(at.y + at.height <= app.layout("id:feed-stream")!.y + 1).toBe(true);
    await app.host.send("feed.now", { trouble });
    await app.wait(400);
    expect(app.layout("id:feed-issue")!.height).toBe(at.height);
    expect(app.texts().filter((line) => line === trouble).length).toBe(1);
    await app.scroll("id:feed-list", 180);
    await app.wait(400);
    expect(app.layout("id:feed-issue")!.y).toBe(at.y);
    await app.press("id:feed-saved");
    await app.wait(400);
    expect(app.shows("id:feed-issue")).toBe(false);
    await app.press("id:feed-saved");
    await app.wait(400);
    expect([app.shows("id:feed-issue"), app.shows("id:feed-toast")]).toEqual([true, false]);
    await app.press("id:page-back");
    await app.wait(400);
    await openFeed(app);
    expect([app.shows("id:feed-issue"), app.shows("id:feed-toast")]).toEqual([true, false]);
    expect(asked(app).some((one) => one.action === "again")).toBe(false);
    await app.host.send("feed.now", { trouble: "", making: false });
    await app.wait(400);
    expect([app.shows("id:feed-issue"), app.shows("id:feed-card-fc-1")]).toEqual([false, true]);
  });

  test("the latest batch includes waiting cards without marking them seen", async () => {
    const app = await scene();
    const batch = (id: string, day: number) => ({
      id, made_at: new Date(2030, 2, day, 8, 15).toISOString(),
      cards: [{ id, headline: id, url: `https://example.org/${id}` }],
    });
    const previous = batch("previous", 5);
    const latest = batch("latest", 6);
    const trouble = "Web search failed.";
    await app.host.send("feed.now", { rounds: [previous], trouble });
    await app.wait(400);
    await openFeed(app);
    expect(app.texts("id:feed-batch")).toEqual(["Latest cards · Mar 5, 2030, 8:15 AM"]);
    await app.host.send("feed.now", { making: true, rounds: [latest, previous] });
    await app.waitFor("id:feed-new", { timeout: 3000 });
    expect(app.shows("id:feed-issue")).toBe(false);
    await app.host.send("feed.now", { making: false, trouble });
    await app.waitFor("id:feed-issue", { timeout: 3000 });
    expect(app.texts("id:feed-batch")).toEqual(["Latest cards · Mar 6, 2030, 8:15 AM"]);
    expect(asked(app).some((one) => one.round === latest.id)).toBe(false);
    await app.press("id:feed-new");
    await app.waitFor("id:feed-card-latest", { timeout: 3000 });
    expect(app.texts("id:feed-batch")).toEqual(["Latest cards · Mar 6, 2030, 8:15 AM"]);
    await app.host.send("feed.now", { making: true, trouble: "" });
    await app.wait(400);
    expect(app.shows("id:feed-issue")).toBe(false);
    await app.host.send("feed.now", { making: false, trouble: "" });
    await app.wait(400);
    expect([app.shows("id:feed-issue"), app.shows("id:feed-toast")]).toEqual([false, false]);
  });

  test("no cards keep the existing failure action without a batch time", async () => {
    const app = await scene({ rounds: "none" });
    await app.host.send("feed.now", { trouble: "Web search failed." });
    await app.wait(400);
    await openFeed(app);
    expect([app.shows("id:feed-trouble-action"), app.shows("id:feed-issue"), app.shows("id:feed-batch")]).toEqual([true, false, false]);
  });

  test("a legacy failure keeps its generic reason and never guesses a stage", async () => {
    const app = await scene();
    const trouble = "The last round could not be finished.";
    const batch = { id: "old", seen: true, cards: [{ id: "one", headline: "Old card", url: "https://example.org/old" }] };
    await app.host.send("feed.now", { trouble, rounds: [{ ...batch, made_at: "2026-12-31T19:25:00" }] });
    await app.wait(400);
    await openFeed(app);
    expect(app.texts("id:feed-batch")).toEqual(["Latest cards · Dec 31, 2026, 7:25 PM"]);
    await app.host.send("feed.now", { trouble, rounds: [batch] });
    await app.wait(400);
    expect(app.shows("id:feed-batch")).toBe(false);
    expect([app.shows(trouble), app.shows("Web search failed."), app.shows("id:feed-toast")]).toEqual([true, false, false]);
  });

  test("an empty look fades, and a failed look leaves the refresh action available", async () => {
    const none = await scene({ finds: "nothing" });
    await openFeed(none);
    await pull(none);
    await none.waitFor("Nothing new", { timeout: 5_000 });
    expect([none.shows("id:feed-toast"), none.shows("id:turning")]).toEqual([true, false]);
    await none.wait(4_500);
    expect(none.shows("Nothing new")).toBe(false);
    const fails = await scene({ finds: "trouble" });
    await openFeed(fails);
    await pull(fails);
    await fails.waitFor("The feed’s agent did not answer.", { timeout: 5_000 });
    await fails.press("id:feed-again");
    await fails.wait(300);
    expect(asked(fails).filter((one) => one.action === "again").length).toBe(2);
  });

  test("nothing yet offers a look now, and what it finds comes by itself", async () => {
    const app = await scene({ rounds: "none" });
    await openFeed(app);
    await app.press("id:feed-none-action");
    await app.waitFor("id:turning", { timeout: 5_000 });
    await app.waitFor("A pocket star map", { timeout: 5_000 });
    // An empty stream fills as things come: nothing waits.
    await app.waitFor("A lamp that follows the moon", { timeout: 5_000 });
    expect(app.shows("id:feed-new")).toBe(false);
  });

  test("closed and opened again it stands at its start", async () => {
    const app = await scene();
    await openFeed(app);
    const y = () => app.layout("id:feed-card-fc-1")!.y;
    const start = y();
    await app.scroll("id:feed-list", 400);
    await app.wait(500);
    await app.press("id:page-back");
    await app.wait(400);
    await openFeed(app);
    expect(y()).toBe(start);
  });
});
