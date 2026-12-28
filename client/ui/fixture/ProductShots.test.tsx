import { expect, open, test } from "nsh/test";

// The fixture computer on a phone (the platform headless is iOS): Brain under the capsule header, not the desktop's
// header. On a device (`nsh test --target ios`, the ios lane of scripts/shots/product-shots.sh, run from the lane's capture
// directory) it then writes ios-ready.png there and holds still while the lane shoots the simulator in both schemes;
// headless, where nothing is drawn to screenshot, it ends there.
test("the fixture's Brain on a phone has the capsule header (and holds for the iOS product shots)", async () => {
  // No host handlers: a device target refuses them, and the fixture needs none of the phone host (FixtureApp.tsx).
  const app = await open("./FixtureApp.tsx");
  // home-title is the capsule's "Brain" over the computer's name (Home.tsx BrainCapsule); the desktop header has none.
  await app.waitFor("id:home-title", { timeout: 120_000 });
  await app.waitFor("id:work-card", { timeout: 60_000 });
  await app.waitUntil(() => !app.texts().some((text) => text.startsWith("Connecting")), { timeout: 60_000 });
  expect(app.shows("id:home-computer")).toBe(true);
  // The ring and a red count, whatever the count, as this runs on the real clock and the fixture's Calendar reminders (15:00, 18:00 and
  // 23:30 local) add to it once they are due.
  expect(app.shows("id:work-ring")).toBe(true);
  expect(app.texts("id:work-badge").join("")).toMatch(/^\d+$/);
  await app.wait(3000);
  const drawn = await app.screenshot("ios-ready.png").then(() => true, () => false);
  if (drawn) await app.wait(40_000);
}, 300_000);
