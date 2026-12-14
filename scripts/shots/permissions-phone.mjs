// Settings › Permissions as a phone shows it (scripts/shots/permissions-phone.sh): the fixture computer of
// client/ui/fixture/PermissionsApp.tsx in Chromium as a touch phone (isMobile, hasTouch: NSH's web runtime measures the
// phone idiom, as scripts/shots/web-phone.mjs does), tapped as a person would: the computer page's Needs fixing Open,
// then Permissions lands on that permission. Light and dark, each step one picture.
//   node permissions-phone.mjs PLAYWRIGHT_CORE URL OUTDIR WIDTH HEIGHT
import { createRequire } from "node:module";

const [core, url, out, width, height] = process.argv.slice(2);
const { chromium } = createRequire(import.meta.url)(core);
const id = (name) => `[data-testid="${name}"]`;
const browser = await chromium.launch();
try {
  for (const scheme of ["light", "dark"]) {
    const context = await browser.newContext({ viewport: { width: +width, height: +height }, deviceScaleFactor: 3, isMobile: true, hasTouch: true, colorScheme: scheme });
    const page = await context.newPage();
    await page.goto(url);
    await page.locator(id("home-cat")).first().waitFor({ timeout: 60_000 });
    if (!(await page.evaluate(() => matchMedia("(pointer: coarse)").matches))) throw new Error("the page is not a touch screen");
    if ((await page.locator(id("home-title")).count()) === 0) throw new Error("no capsule header: the page did not take the phone's layout");
    await page.locator(id("home-cat")).first().tap();
    await page.locator(id("fix-permissions")).first().waitFor({ timeout: 20_000 });
    await page.waitForTimeout(800);
    await page.screenshot({ path: `${out}/1-computer-${scheme}.png` });
    await page.locator(id("fix-permissions-button")).first().tap();
    await page.locator(id("permissions-screen_recording")).first().waitFor({ timeout: 20_000 });
    await page.waitForTimeout(1200);
    await page.screenshot({ path: `${out}/2-permissions-${scheme}.png` });
    await context.close();
  }
} finally {
  await browser.close();
}
