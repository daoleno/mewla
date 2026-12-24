import { expect, open, test } from "nsh/test";
import { IDS } from "./scenario";

// The App Store's iPhone pictures (scripts/shots/product-shots.sh appstore): the fixture computer on a phone, walked
// through five scenes. On a device (`nsh test --target ios`, run from the lane's capture directory) each scene writes
// appstore-N-NAME.ready.png there and holds still while the lane shoots the simulator (status bar and all); headless,
// where nothing is drawn, it only checks that every scene opens.
const HOLD_MS = 8_000;

test("the App Store scenes open on a phone: Brain, the Sessions tray, a Session, a Work, the computer", async () => {
  // No host handlers: a device target refuses them, and the fixture needs none of the phone host (FixtureApp.tsx).
  const app = await open("./FixtureApp.tsx");
  let drawn = true;
  const shoot = async (name: string) => {
    await app.wait(2_500);
    drawn = drawn && (await app.screenshot(`${name}.ready.png`).then(() => true, () => false));
    if (drawn) await app.wait(HOLD_MS);
  };

  await app.waitFor("id:home-title", { timeout: 120_000 });
  await app.waitFor("id:work-card", { timeout: 60_000 });
  await app.waitUntil(() => !app.texts().some((text) => text.startsWith("Connecting")), { timeout: 60_000 });
  await shoot("appstore-1-brain");

  await app.press("id:state-control");
  await app.waitFor("text:Cache layer for the catalogue API", { timeout: 10_000 });
  await shoot("appstore-2-sessions");

  await app.host.send("links.open", { url: `mewla://sessions/${IDS.ratelimit}` });
  await app.waitFor("id:request-card", { timeout: 10_000 });
  expect(app.texts()).toContain("Asks permission to run a command: Push the fix branch.");
  await shoot("appstore-3-session");

  await app.host.send("links.open", { url: `mewla://brain/work/${IDS.docsWork}` });
  await app.waitFor("id:work-process", { timeout: 10_000 });
  await app.press("id:work-process");
  await app.waitFor("id:work-workers-row", { timeout: 10_000 });
  await shoot("appstore-4-work");

  await app.host.send("links.open", { url: "mewla://brain" });
  await app.waitFor("id:home-cat", { timeout: 10_000 });
  await app.wait(500);
  await app.press("id:home-cat");
  await app.waitFor("text:Resources", { timeout: 10_000 });
  await shoot("appstore-5-computer");
}, 600_000);
