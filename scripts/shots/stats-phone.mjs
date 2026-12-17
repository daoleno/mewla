// Stats as a phone shows it (scripts/shots/stats-phone.sh): the fixture computer of client/ui/fixture/StatsApp.tsx in
// Chromium as a touch phone (isMobile, hasTouch: NSH's web runtime measures the phone idiom, as web-phone.mjs does).
// Per scheme: the page as opened (the capsule over the first screen), the page scrolled by a finger's wheel to its
// middle (the capsule over content), and the whole page in one tall window (every block, top to end).
//   node stats-phone.mjs PLAYWRIGHT_CORE URL OUTDIR WIDTH HEIGHT [TALL] [RANGE_TEXT]
import { createRequire } from "node:module";

const [core, url, out, width, height, tall = "3400"] = process.argv.slice(2);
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
    // The way a person goes: the cat brings the computer page, Back takes it away, the cat again, then its Stats row.
    await page.locator(id("home-cat")).first().tap();
    await page.locator(id("cat-panel")).first().waitFor({ timeout: 20_000 });
    await page.getByRole("button", { name: "Back" }).first().tap();
    await page.locator(id("cat-panel")).first().waitFor({ state: "detached", timeout: 20_000 });
    await page.locator(id("home-cat")).first().tap();
    await page.locator(id("computer-stats")).first().tap();
    await page.locator(id("stats-where")).first().waitFor({ timeout: 20_000 });
    await page.waitForTimeout(1000);
    await page.screenshot({ path: `${out}/1-top-${scheme}.png` });
    await page.mouse.move(+width / 2, +height / 2);
    await page.mouse.wheel(0, 900);
    await page.waitForTimeout(700);
    await page.screenshot({ path: `${out}/2-scrolled-${scheme}.png` });
    await page.mouse.wheel(0, 900);
    await page.waitForTimeout(700);
    await page.screenshot({ path: `${out}/3-scrolled-${scheme}.png` });
    await page.setViewportSize({ width: +width, height: +tall });
    await page.mouse.wheel(0, -5000);
    await page.waitForTimeout(1200);
    await page.screenshot({ path: `${out}/4-whole-${scheme}.png` });
    await context.close();
  }
} finally {
  await browser.close();
}
