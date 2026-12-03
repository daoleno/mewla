import { describe, expect, open, test } from "nsh/test";
import { phoneHost } from "../testing/fixtures";
import { FIXTURE_NOW, storage } from "../fixture/scenario";

const APP = "../fixture/FixtureApp.tsx";

/** The fixture's computer (fixture/scenario.ts): Brain's thread now, and an earlier one with the Chinese word in it. */
async function phone() {
  const app = await open(APP, { platform: "android", storage, host: phoneHost({}), clock: { time: FIXTURE_NOW } });
  await app.waitFor("id:composer", { timeout: 10_000 });
  return app;
}

async function findFromMenu(app: Awaited<ReturnType<typeof phone>>) {
  await app.press("id:brain-menu");
  await app.waitFor("id:brain-menu-find");
  await app.press("id:brain-menu-find");
  await app.waitFor("id:find-field");
}

describe("Find in Brain (history/Find.tsx)", () => {
  test("⋯ → Find: a Chinese word in an earlier thread opens there, lit; ☰ lists it; Cancel is back in the live chat", async () => {
    const app = await phone();
    await findFromMenu(app);
    // The header is the field, the composer's place the bar.
    expect(app.shows("id:composer")).toBe(false);
    expect(app.shows("id:find-bar")).toBe(true);
    await app.type("id:find-field", "技术栈");
    await app.waitFor("id:find-lit-row", { timeout: 10_000 });
    expect(app.texts()).toContain("1 of 2");
    expect(app.texts().join(" ")).toContain("不需要另起技术栈");
    expect(app.shows("id:find-earlier")).toBe(true);
    // ⌃ is the older hit: the question, in the same view.
    await app.press("id:find-older");
    await app.waitFor("text:2 of 2");
    expect(app.enabled("id:find-older")).toBe(false);
    // ☰: both, who and when, by day.
    await app.press("id:find-list");
    await app.waitFor("id:find-hit");
    expect(app.texts()).toContain("You");
    expect(app.texts()).toContain("Brain");
    expect(app.shows("id:find-filter-user")).toBe(true);
    await app.press("id:find-filter-user");
    await app.waitFor("text:1 of 1");
    // A tap shows it in the chat.
    await app.press("id:find-hit");
    await app.waitFor("id:find-lit-row");
    expect(app.shows("id:find-hits")).toBe(false);
    await app.press("id:find-cancel");
    await app.waitFor("id:composer");
    expect(app.shows("id:find-cover")).toBe(false);
    expect(app.texts().join(" ")).toContain("When does tonight's deploy go out?");
  }, 40_000);

  test("an English word in Brain's current thread; no match leaves the thread where it is", async () => {
    const app = await phone();
    await findFromMenu(app);
    await app.type("id:find-field", "DEPLOY");
    await app.waitFor("id:find-lit-row", { timeout: 10_000 });
    expect(app.shows("id:find-earlier")).toBe(false);
    expect(app.texts().some((text) => /^1 of \d+$/.test(text))).toBe(true);
    await app.press("id:find-clear");
    await app.type("id:find-field", "zzqx");
    await app.waitFor("text:No results", { timeout: 10_000 });
    expect(app.shows("id:find-cover")).toBe(false);
    expect(app.enabled("id:find-older")).toBe(false);
  }, 40_000);

  test("on a wide window ⌘F floats the bar over the thread and Esc closes it", async () => {
    const app = await open(APP, { platform: "web", width: 1280, height: 800, storage, host: phoneHost({}), clock: { time: FIXTURE_NOW } });
    await app.waitFor("id:composer", { timeout: 10_000 });
    await app.keyboard.press("mod+f");
    await app.waitFor("id:find-float");
    // The composer stays on a wide window.
    expect(app.shows("id:composer")).toBe(true);
    await app.type("id:find-field", "技术栈");
    await app.waitFor("id:find-lit-row", { timeout: 10_000 });
    // One Esc, from the field.
    await app.keyboard.press("escape");
    await app.waitUntil(() => !app.shows("id:find-float"));
    expect(app.shows("id:find-cover")).toBe(false);
  }, 40_000);
});
