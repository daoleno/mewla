import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, paired, phoneHost } from "../testing/fixtures";

// The phone is in Shanghai (testing/fixtures.ts), the engine in UTC: its 24th begins at 16:00 UTC on the 23rd.
const APP = "../FakeDaemonApp.tsx";
const SLOW = { timeout: 40_000 };
const CHRISTMAS = "2026-12-25T02:00:00Z";
const inSeason = (daemon: Record<string, unknown> = {}) => {
  const host = phoneHost(daemon);
  return { ...host, params: { ...host.params, christmas: true } };
};
const phone = (time: string, options: Record<string, unknown> = {}) =>
  open(APP, { host: inSeason(), storage: paired, platform: "android", network: expoTokenService, clock: { time: Date.parse(time) }, width: 390, height: 844, ...options });
type Phone = Awaited<ReturnType<typeof phone>>;
/** The rest of the page has come, and the season had its chance. */
const settled = async (app: Phone) => {
  await app.waitFor("id:composer", SLOW);
  await app.wait(1_500);
};

describe("Christmas on the phone", () => {
  test("on the 25th: the rim, the cat and snow; the snow is over by itself, the rest stays", async () => {
    const app = await phone(CHRISTMAS);
    await settled(app);
    expect(app.count("id:snow-rim")).toBe(1);
    expect(app.count("id:christmas-cat")).toBe(1);
    await app.waitUntil(() => app.count("id:snowfall") === 0, SLOW);
    expect(app.count("id:snow-rim")).toBe(1);
  }, 30_000);

  test("it begins at the phone's own midnight of the 24th and is gone at the 27th's, with the app open", async () => {
    const before = await phone("2026-12-23T15:59:00Z");
    await settled(before);
    expect(before.count("id:snow-rim")).toBe(0);
    await before.wait(90_000);
    expect(before.count("id:snow-rim")).toBe(1);
    const last = await phone("2026-12-26T15:59:00Z");
    await settled(last);
    expect(last.count("id:christmas-cat")).toBe(1);
    await last.wait(90_000);
    expect(last.count("id:christmas-cat")).toBe(0);
    expect(last.count("id:snow-rim")).toBe(0);
    expect(last.count("id:snowfall")).toBe(0);
  }, 60_000);

  test("a tap sings, another stops; nothing plays by itself; leaving the app or the page stops it", async () => {
    const app = await phone(CHRISTMAS);
    await settled(app);
    const plays = () => app.count("id:christmas-song") === 1;
    expect(plays()).toBe(false);
    await app.press("id:christmas-cat");
    expect(plays()).toBe(true);
    await app.press("id:christmas-cat");
    expect(plays()).toBe(false);
    await app.press("id:christmas-cat");
    await app.setLifecycle("background");
    expect(plays()).toBe(false);
    await app.setLifecycle("active");
    expect(plays()).toBe(false);
    await app.press("id:christmas-cat");
    expect(plays()).toBe(true);
    await app.host.send("links.open", { url: "mewla://calendar" });
    await app.waitUntil(() => !plays(), SLOW);
  }, 30_000);

  test("a test that does not ask for it has none of it, whatever the day", async () => {
    const app = await phone(CHRISTMAS, { host: phoneHost({}) });
    await settled(app);
    expect(app.count("id:snow-rim")).toBe(0);
  }, 30_000);

  test("less motion: no snow, the rim whole at once", async () => {
    const app = await phone(CHRISTMAS, { reducedMotion: true });
    await settled(app);
    expect(app.count("id:snowfall")).toBe(0);
    expect(app.count("id:snow-rim")).toBe(1);
    expect(app.count("id:christmas-cat")).toBe(1);
  }, 30_000);

  test("the cat keeps clear of the field, and goes where the keyboard leaves a small phone little room", async () => {
    const app = await phone(CHRISTMAS, { width: 360, height: 640 });
    await settled(app);
    const cat = app.layout("id:christmas-cat")!;
    const field = app.layout("id:composer-field")!;
    expect(cat.y + cat.height).toBeLessThanOrEqual(field.y + 0.5);
    await app.setKeyboardHeight(280);
    await app.wait(100);
    expect(app.count("id:christmas-cat")).toBe(0);
    expect(app.count("id:snow-rim")).toBe(1);
    await app.setKeyboardHeight(0);
    await app.wait(100);
    expect(app.count("id:christmas-cat")).toBe(1);
  }, 30_000);

  test("nothing is under the cat, asleep or singing: the jump to the newest, a chip's ×, a file's ×, Send", async () => {
    const at = (i: number) => new Date(Date.parse(CHRISTMAS) - 3_600_000 + i * 1_000).toISOString();
    const body = "A long line of words that wraps over several rows in a phone-sized chat. ".repeat(4);
    const thread = Array.from({ length: 16 }, (_, i) => ({ id: `m${i}`, seq: i + 1, kind: i % 2 ? "assistant_message" : "user_message", timestamp: at(i), body: `Message ${i}. ${body}` }));
    const brain = { chat_thread_id: "t-now", host_worker: { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: at(0) } };
    const app = await phone(CHRISTMAS, { host: inSeason({ brain, conversations: { "brain-host": thread } }) });
    await settled(app);
    await app.waitFor("id:christmas-cat", SLOW);
    const clear = (what: string) => {
      const [cat, other] = [app.layout("id:christmas-cat")!, app.layout(what)!];
      const over = Math.min(cat.x + cat.width, other.x + other.width) > Math.max(cat.x, other.x) && Math.min(cat.y + cat.height, other.y + other.height) > Math.max(cat.y, other.y) + 0.5;
      expect([what, over]).toEqual([what, false]);
    };
    const all = (what: string[]) => {
      for (const id of what) clear(id);
    };
    await app.scroll("id:brain-chat", -900);
    await app.waitFor("id:jump-latest", SLOW);
    // A full tray.
    await app.paste("id:composer", { files: Array.from({ length: 8 }, () => "assets/pets/p13/working.webp") });
    await app.waitFor("id:attachment-tray", SLOW);
    const seen = ["id:jump-latest", "id:attachment-tray", "id:send"];
    all(seen);
    await app.press("id:christmas-cat");
    expect(app.layout("id:christmas-cat")!.height).toBeGreaterThan(55);
    all(seen);
    await app.press("id:jump-latest");
    await app.press("id:christmas-cat");
    // A message opened to edit: its chip stands right over the ledge.
    await app.press("id:user-message-text >> nth=3");
    await app.waitFor("id:edit-chip", SLOW);
    all(["id:edit-chip", "id:edit-cancel"]);
    await app.press("id:christmas-cat");
    all(["id:edit-chip", "id:edit-cancel"]);
    await app.press("id:edit-cancel");
    await app.waitFor("id:edit-chip", { state: "gone" });
  }, 60_000);
});
