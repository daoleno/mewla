// The landing page's hero phone: Brain's reply typing out, recorded from the app. The dev server runs the fixture
// entry ui/fixture/LandingLiveApp.tsx (a live reply growing a few words at a time, which the app types out); this
// opens it in Chrome as a 390x844 phone at 2x, taps the jump-to-latest pill, and saves a screenshot a frame
// (about 14 a second) with the time of each, for scripts/site-live-reply.py to cut and encode.
//   cd client && nsh dev --server-only --port 8861 ui/fixture/LandingLiveApp.tsx      (never 8790: the phone's)
//   PLAYWRIGHT_CORE=/path/to/node_modules/playwright-core node scripts/shots/landing-live.mjs http://127.0.0.1:8861/ DIR light 11
//   (and dark; Chrome from CHROME, default google-chrome-stable)
import { createRequire } from "node:module";
import fs from "node:fs";
const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_CORE ?? "playwright-core");
const [url, out, scheme, secs] = process.argv.slice(2);
if (!url || !out || !scheme || !secs) throw new Error("usage: landing-live.mjs URL DIR light|dark SECONDS");
fs.mkdirSync(out, { recursive: true });
const browser = await chromium.launch({ executablePath: process.env.CHROME ?? "/usr/bin/google-chrome-stable", args: ["--hide-scrollbars"] });
const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, colorScheme: scheme, isMobile: true, hasTouch: true });
const page = await ctx.newPage();
await page.goto(url);
await page.waitForTimeout(1500);
await page.touchscreen.tap(338, 741); // the jump-to-latest pill: the thread opens at its start
const t0 = Date.now();
const log = [];
for (let i = 0; Date.now() - t0 < Number(secs) * 1000; i++) {
  const name = `f${String(i).padStart(4, "0")}.png`;
  const t = Date.now() - t0;
  await page.screenshot({ path: `${out}/${name}` });
  log.push({ name, t });
}
fs.writeFileSync(`${out}/log.json`, JSON.stringify(log));
console.log(log.length, "frames");
await browser.close();
