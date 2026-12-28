import { describe, expect, open, test } from "nsh/test";
import { phoneHost } from "../testing/fixtures";

// The Feed as a person uses it (FeedApp.tsx): the cat that opens it, the page, what it tells the computer, and nothing of it while off.
async function scene(params: Record<string, unknown> = {}, shared: string[] = [], storage: Record<string, string> = {}) {
  const app = await open("./FeedApp.tsx", { platform: "android", width: 390, height: 844, host: { ...phoneHost({}, { "app.feedAsked": () => null, "files.shareText": (data: unknown) => { shared.push((data as { text: string }).text); return null; } }), params }, storage });
  await app.waitFor("id:composer", { timeout: 10_000 });
  await app.wait(500);
  return app;
}
type Scene = Awaited<ReturnType<typeof scene>>;
const asked = (app: Scene) => app.host.posts().filter((post) => post.name === "app.feedAsked").map((post) => post.data as Record<string, unknown>);
const openFeed = async (app: Scene) => {
  await app.press("id:box-cat");
  await app.waitFor("id:feed-list", { timeout: 5_000 });
  await app.wait(500);
};

describe("the cat on the message box", () => {
  test("a tap opens the Feed; what is new is a newspaper beside the sleeping cat, seen once", async () => {
    const app = await scene();
    expect([app.shows("id:box-cat"), app.shows("id:box-cat-news"), app.shows("id:home-cat")]).toEqual([true, true, false]);
    await openFeed(app);
    expect(app.shows("Kettle 4 rests at any degree you set")).toBe(true);
    expect(asked(app)).toEqual([{ action: "seen", round: "r2" }]);
    await app.press("id:page-back");
    await app.wait(500);
    expect([app.shows("id:feed-list"), app.shows("id:box-cat"), app.shows("id:box-cat-news")]).toEqual([false, true, false]);
  });

  test("the newspaper gives way to words in the box and to what Brain asks; the tap stays", async () => {
    const app = await scene();
    await app.type("id:composer", "And the shelf?");
    await app.wait(200);
    expect(app.shows("id:box-cat-news")).toBe(false);
    const asks = await scene({ ask: true });
    expect([asks.shows("id:box-cat"), asks.shows("id:box-cat-news")]).toEqual([true, false]);
    await openFeed(asks);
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
  test("Discuss asks Brain about a card in its place, and the words and the answer stand under it", async () => {
    const app = await scene();
    await openFeed(app);
    await app.press("id:feed-discuss-fc-1");
    await app.waitFor("id:about-work-chip", { timeout: 5_000 });
    await app.type("id:composer", "Is it sold here?");
    await app.press("id:send");
    await app.waitFor("id:feed-talk-fc-1", { timeout: 5_000 });
    expect(app.shows("id:about-work-chip")).toBe(false);
    await app.waitFor("It is sold here from March.", { timeout: 5_000 });
    // The card over the message in the chat leads back to it.
    await app.press("id:page-back");
    await app.waitFor("id:user-message-work", { timeout: 5_000 });
    await app.press("id:user-message-work");
    await app.waitFor("id:feed-card-fc-1", { timeout: 5_000 });
  });

  test("a card is kept, shared as its headline and link alone, and one wanted less folds in place and comes back", async () => {
    const shared: string[] = [];
    const app = await scene({}, shared);
    await openFeed(app);
    await app.press("id:feed-save-fc-1");
    await app.press("id:feed-share-fc-1");
    await app.wait(300);
    expect(shared).toEqual(["Kettle 4 rests at any degree you set\nhttps://example.com/fc-1"]);
    await app.press("id:feed-saved");
    await app.wait(300);
    expect([app.shows("id:feed-card-fc-1"), app.shows("id:feed-card-fc-2")]).toEqual([true, false]);
    await app.press("id:feed-saved");
    await app.wait(300);
    await app.press("id:feed-less-fc-1");
    await app.waitFor("id:feed-undo-fc-1", { timeout: 5_000 });
    expect(app.shows("Kettle 4 rests at any degree you set")).toBe(false);
    await app.press("id:feed-undo-fc-1");
    await app.waitFor("Kettle 4 rests at any degree you set", { timeout: 5_000 });
    expect(asked(app).filter((one) => one.action === "card").map((one) => one.did)).toEqual(["save", "less", "more"]);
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
    await app.press("id:feed-save-fc-1");
    await app.waitFor("id:feed-toast", { timeout: 5_000 });
    expect(app.shows("label:Saved")).toBe(true);
  });

  test("near its end the computer is asked once for more, which stands before the earlier days", async () => {
    const app = await scene();
    await openFeed(app);
    await app.scroll("id:feed-list", 900);
    await app.wait(1800);
    await app.scroll("id:feed-list", 500);
    await app.waitFor("A quiet hour at the harbour museum", { timeout: 5_000 });
    const more = asked(app).filter((one) => one.action === "more").map((one) => one.round);
    expect(more[0]).toBe("r2");
    expect(new Set(more).size).toBe(more.length);
    // Made while they read: no news of its own.
    await app.press("id:page-back");
    await app.wait(400);
    expect(app.shows("id:box-cat-news")).toBe(false);
  });

  test("one scroll asks for one round; the next is asked for when the person goes on", async () => {
    const app = await scene({ takes: 2500 });
    await openFeed(app);
    const more = () => asked(app).filter((one) => one.action === "more").map((one) => one.round);
    // Over before the round it asks for is there.
    await app.scroll("id:feed-list", 1000);
    expect(app.shows("id:feed-making")).toBe(true);
    await app.wait(3000);
    expect(app.shows("id:feed-making")).toBe(false);
    expect(more()).toEqual(["r2"]);
    await app.scroll("id:feed-list", 200);
    await app.wait(500);
    expect(more()).toEqual(["r2", "r2-2"]);
  });

  test("nothing yet offers a look now, and what it finds comes by itself", async () => {
    const app = await scene({ rounds: "none" });
    await openFeed(app);
    await app.press("id:feed-none-action");
    await app.waitFor("id:feed-making", { timeout: 5_000 });
    await app.waitFor("A pocket star map", { timeout: 5_000 });
  });

  test("closed and opened again it is where the person left it, and at its start when something newer is on top", async () => {
    const app = await scene();
    await openFeed(app);
    const y = () => app.layout("id:feed-card-fc-3")!.y;
    const start = y();
    await app.scroll("id:feed-list", 400);
    await app.wait(500);
    const left = y();
    expect(left).toBeLessThan(start - 200);
    await app.press("id:page-back");
    await app.wait(400);
    await openFeed(app);
    expect(Math.abs(y() - left)).toBeLessThan(4);
    await app.press("id:page-back");
    await app.host.send("feed.now", { rounds: [{ id: "r4", made_at: new Date().toISOString(), cards: [{ id: "fc-20", headline: "A lamp that follows the moon", why: "For your desk.", url: "https://example.com/fc-20", source: "light.example.com", published: "2030-03-04" }] }] });
    await app.waitFor("id:box-cat-news", { timeout: 5_000 });
    await openFeed(app);
    expect(app.shows("A lamp that follows the moon")).toBe(true);
  });
});
