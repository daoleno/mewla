import { expect, open, test } from "nsh/test";

// The App Store's iPhone captures (scripts/shots/product-shots.sh appstore): the store scenes (scene.ts) on a phone. On a
// device (`nsh test --target ios`, run from the lane's capture directory) each scene writes store-NAME.ready.png there and
// holds still while the lane shoots the simulator (status bar and all); headless, where nothing is drawn, it checks that
// every scene opens and names no phone, store or other platform, which either store would refuse in the other's pictures.
const HOLD_MS = 4_000;
const OTHERS = /android|google play|\bpixel\b|iphone|\bios\b|app store|testflight/i;

type App = Awaited<ReturnType<typeof open>>;
let drawn = true;

async function shoot(app: App, name: string): Promise<void> {
  await app.wait(1_500);
  expect(app.texts().filter((text) => OTHERS.test(text))).toEqual([]);
  drawn = drawn && (await app.screenshot(`store-${name}.ready.png`).then(() => true, () => false));
  if (drawn) await app.wait(HOLD_MS);
}

async function brain(entry: string, shows: string): Promise<App> {
  const app = await open(entry);
  await app.waitFor("text:Brain", { timeout: 120_000 });
  await app.waitFor(`text:${shows}`, { timeout: 60_000 });
  return app;
}

test("the morning after", async () => {
  await shoot(await brain("./MorningApp.tsx", "Good morning! All three are done."), "morning");
}, 300_000);

test("one goal, many agents, and the pages around it", async () => {
  const app = await brain("./GoalApp.tsx", "Monday's sales meeting");
  await shoot(app, "goal");
  await app.host.send("links.open", { url: "mewla://sessions" });
  await app.waitFor("id:tray-progress >> text:Monday's sales meeting", { timeout: 20_000 });
  await shoot(app, "work");
  await app.host.send("links.open", { url: "mewla://brain" });
  await app.waitFor("id:home-cat", { timeout: 20_000 });
  await app.wait(500);
  await app.press("id:home-cat");
  await app.waitFor("text:studio", { timeout: 20_000 });
  await shoot(app, "computers");
  await app.host.send("links.open", { url: "mewla://calendar" });
  await app.waitFor("text:Call Garden Hall", { timeout: 20_000 });
  await shoot(app, "calendar");
}, 300_000);

test("take over a Session", async () => {
  const app = await brain("./SessionApp.tsx", "Monday's sales meeting");
  await app.host.send("links.open", { url: "mewla://sessions/server" });
  await app.waitFor("id:request-card", { timeout: 20_000 });
  await shoot(app, "session");
}, 300_000);

test("Brain needs you", async () => {
  await shoot(await brain("./AskApp.tsx", "Book Garden Hall for Friday evening?"), "ask");
}, 300_000);

test("more than code", async () => {
  await shoot(await brain("./VenuesApp.tsx", "River Loft"), "venues");
}, 300_000);
