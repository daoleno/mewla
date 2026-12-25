import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, paired, phoneHost } from "../testing/fixtures";

// The phone is in Shanghai (testing/fixtures.ts), the engine in UTC: its 24th begins at 16:00 UTC on the 23rd.
const APP = "../FakeDaemonApp.tsx";
const SLOW = { timeout: 40_000 };
const CHRISTMAS = "2026-12-25T02:00:00Z";
const inSeason = () => {
  const host = phoneHost({});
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
});
