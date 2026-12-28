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

/** The words of the row Find is at. */
const lit = (app: Awaited<ReturnType<typeof phone>>) => app.texts("id:find-lit-row").join("");

describe("Find goes to what the chat leaves to a Work's page", () => {
  test("each match is drawn and lit, in the view it opened and stepping in it; the chat around them stays as it is", async () => {
    const app = await phone();
    await findFromMenu(app);
    await app.type("id:find-field", "footer");
    await app.waitFor("id:find-lit-row", { timeout: 10_000 });
    expect(app.texts()).toContain("1 of 2");
    expect(lit(app)).toContain("The second Worker sent the footer back.");
    await app.press("id:find-older");
    await app.waitFor("text:2 of 2");
    await app.waitUntil(() => lit(app).includes("Handed the footer to a second Worker."));
    // Another word: neither is a match, and neither is drawn.
    await app.press("id:find-clear");
    await app.type("id:find-field", "rate-limit");
    await app.waitFor("id:find-lit-row", { timeout: 10_000 });
    await app.wait(300);
    expect(app.texts().join(" ")).not.toContain("second Worker");
  }, 40_000);
});

describe("Find lights the words in the thread (owner 12-04)", () => {
  test("a word in a bullet list item with bold, in a reply and in the person's own message, is bold ink; the lit row's is shaded as well", async () => {
    const app = await phone();
    await findFromMenu(app);
    await app.type("id:find-field", "宏观");
    await app.waitFor("id:find-lit-row", { timeout: 10_000 });
    expect(app.texts()).toContain("1 of 2");
    // The newest hit is the person's own words, the row Find is at: the word is bold on a shade, the rest of the message is not.
    const mine = app.spanStyle("id:find-lit-row >> text:宏观日历现在");
    expect(mine.fontWeight).toBeGreaterThanOrEqual(600);
    expect(mine.backgroundColor ?? null).not.toBeNull();
    expect(app.spanStyle("text:日历现在能用").fontWeight).toBeLessThan(600);
    expect(app.spanStyle("text:日历现在能用").backgroundColor ?? null).toBeNull();
    // The reply above it is another row of the thread, and its word is lit in the bullet too (a span reads from its first character).
    expect(app.spanStyle("text:宏观日历在对话里").fontWeight).toBeGreaterThanOrEqual(600);
    expect(app.spanStyle("text:日历在对话里先读").fontWeight).toBeLessThan(600);
    expect(app.spanStyle("text:宏观.md").fontWeight).toBeGreaterThanOrEqual(600);
    // ⌃: the reply is the row Find is at; its word is still lit, and the person's message keeps the bold alone.
    await app.press("id:find-older");
    await app.waitFor("text:2 of 2");
    expect(app.spanStyle("text:宏观日历在对话里").fontWeight).toBeGreaterThanOrEqual(600);
    expect(app.spanStyle("text:宏观日历现在").fontWeight).toBeGreaterThanOrEqual(600);
    expect(app.spanStyle("text:宏观日历现在").backgroundColor ?? null).toBeNull();
  }, 40_000);
});
