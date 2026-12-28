// Answered asks as a phone shows them (scripts/shots/answered-phone.sh): the fixture computer of
// client/ui/fixture/AnsweredApp.tsx in Chromium as a touch phone (NSH's web runtime measures the phone idiom, as
// scripts/shots/web-phone.mjs does). Each look, light and dark: the foot of Brain's thread, then its top.
//   node answered-phone.mjs PLAYWRIGHT_CORE URL OUTDIR WIDTH HEIGHT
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
    await page.locator(id("user-message")).first().waitFor({ timeout: 60_000 });
    if ((await page.locator(id("home-title")).count()) === 0) throw new Error("no capsule header: the page did not take the phone's layout");
    await page.waitForTimeout(1500);
    await page.screenshot({ path: `${out}/foot-${scheme}.png` });
    await page.mouse.move(+width / 2, +height / 2);
    await page.locator(id("user-message")).first().scrollIntoViewIfNeeded();
    await page.waitForTimeout(800);
    await page.screenshot({ path: `${out}/top-${scheme}.png` });
    await context.close();
  }
} finally {
  await browser.close();
}
