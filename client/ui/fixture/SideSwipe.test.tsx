import { expect, open, test } from "nsh/test";

// Brain's sideways swipes on the fixture computer, on a device: `nsh test --target ios --device <udid>` in the iOS
// simulator (no host handlers: a device target refuses them). Headless it runs the same steps; on a device each step also
// leaves a picture in the current directory. The lane phone's proof of the same is scripts/side-swipe-proof.sh.
test("on a phone, Brain's chat swipes left to the cat's page and right to Work; drift, a code block and a table do not", async () => {
  const app = await open("./SideSwipeApp.tsx");
  await app.waitFor("id:home-title", { timeout: 120_000 });
  await app.waitUntil(() => app.shows("id:brain-chat") && app.texts().some((t) => t.startsWith("End of the table reply")), { timeout: 60_000 });
  await app.wait(1500);
  const shot = (name: string) => app.screenshot(`side-swipe-${name}.png`).then(() => true, () => false);
  const nothing = () => !app.shows("id:computer-page") && !app.shows("id:tray-overlay");
  await shot("1-brain");

  // Reading: a vertical drag with a sideways drift scrolls and opens nothing.
  for (const by of [{ x: 40, y: 300 }, { x: -40, y: -300 }, { x: 60, y: 260 }, { x: -60, y: -260 }]) {
    await app.drag("id:brain-chat", by);
    await app.wait(400);
    expect([by, nothing()]).toEqual([by, true]);
  }

  // A code block and a table take a sideways drag either way, even at their start; nothing opens.
  for (const [on, x] of [["id:code-block", 160], ["id:code-block", -160], ["text:Browsing takes 13–17 s", 160], ["text:Browsing takes 13–17 s", -160]] as const) {
    await app.drag(on, { x });
    await app.wait(400);
    expect([on, x, nothing()]).toEqual([on, x, true]);
  }
  await shot("2-scrolled-code-and-table");

  // Finger right: Work comes in from the left; its scrim closes it.
  await app.drag("text:End of the table reply.", { x: 180 });
  await app.waitFor("id:tray-title", { timeout: 10_000 });
  await app.wait(800);
  await shot("3-work");
  await app.press("id:tray-scrim", { position: { x: 24, y: 8 } });
  await app.waitUntil(() => !app.shows("id:tray-overlay"), { timeout: 10_000 });

  // Short and slow: it springs back.
  await app.drag("text:End of the table reply.", { x: -40 }, { hold: 400 });
  await app.wait(600);
  expect(nothing()).toBe(true);
  await shot("4-short-back");

  // Finger left: the cat's page comes in (last: a device target has no back step, and the page's back is the system's).
  await app.drag("text:End of the table reply.", { x: -180 });
  await app.waitFor("id:computer-page", { timeout: 10_000 });
  await app.wait(800);
  await shot("5-computer-page");
}, 300_000);
