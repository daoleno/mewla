// The web-phone lane of scripts/shots/product-shots.sh: Mewla web as a phone's browser shows it. A fresh load of the
// fixture computer in Chromium as a touch phone (isMobile, hasTouch: NSH's web runtime measures the phone idiom, so the
// app takes the phone's layout, core/shell/capsule.ts phoneLayout), Brain's thread at its end, light and dark.
//   node web-phone.mjs PLAYWRIGHT_CORE URL OUTDIR WIDTH HEIGHT
import { createRequire } from "node:module";

const [core, url, out, width, height] = process.argv.slice(2);
const { chromium } = createRequire(import.meta.url)(core);
const browser = await chromium.launch();
try {
  for (const scheme of ["light", "dark"]) {
    const context = await browser.newContext({ viewport: { width: +width, height: +height }, deviceScaleFactor: 3, isMobile: true, hasTouch: true, colorScheme: scheme });
    const page = await context.newPage();
    await page.goto(url);
    await page.locator('[data-testid="work-card"]').first().waitFor({ timeout: 60_000 });
    if (!(await page.evaluate(() => matchMedia("(pointer: coarse)").matches))) throw new Error("the page is not a touch screen");
    if ((await page.locator('[data-testid="home-title"]').count()) === 0) throw new Error("no capsule header: the page did not take the phone's layout");
    await page.waitForTimeout(2500);
    // A thread still loading can be left at its top: its jump control takes it to the end, as the app opens it.
    for (let i = 0; i < 5; i++) {
      const jump = page.locator('[data-testid="jump-latest"], [data-testid="jump-requests"]').first();
      if (!(await jump.isVisible().catch(() => false))) break;
      await jump.tap();
      await page.waitForTimeout(1200);
    }
    await page.waitForTimeout(800);
    await page.screenshot({ path: `${out}/web-phone-brain-${scheme}.png` });
    await context.close();
  }
} finally {
  await browser.close();
}
