// The switch between computers in a real browser (scripts/shots/quick-switch.sh): a finger that holds, slides and lets
// go on a touch phone, and a mouse and keys (their release too) on a desktop window. Pictures, a video of the phone, and
// the seconds each way took.
//   node quick-switch.mjs PLAYWRIGHT_CORE URL OUTDIR
import { createRequire } from "node:module";
import { renameSync } from "node:fs";

const [core, url, out] = process.argv.slice(2);
const { chromium } = createRequire(import.meta.url)(core);
const id = (name) => `[data-testid="${name}"]`;
const browser = await chromium.launch();
const problems = [];
const must = (ok, what) => { console.log(ok ? "ok  " : "FAIL", what); if (!ok) problems.push(what); };

async function phone(scheme, video) {
  const size = { width: 390, height: 844 };
  const context = await browser.newContext({ viewport: size, deviceScaleFactor: video ? 1 : 3, isMobile: true, hasTouch: true, colorScheme: scheme, ...(video ? { recordVideo: { dir: out, size } } : {}) });
  const page = await context.newPage();
  await page.goto(url);
  await page.locator(id("home-title")).first().waitFor({ timeout: 40_000 });
  await page.waitForTimeout(1200);
  const cdp = await context.newCDPSession(page);
  const touch = (type, x, y) => cdp.send("Input.dispatchTouchEvent", { type, touchPoints: type === "touchEnd" ? [] : [{ x, y }] });
  const name = () => page.locator(id("home-computer")).first().innerText();
  const at = await page.locator(id("home-cat")).first().boundingBox();
  const x = at.x + at.width / 2, y = at.y + at.height / 2;
  // Held: the list; slid two rows down; let go.
  await touch("touchStart", x, y);
  await page.locator(id("computer-hold")).waitFor({ timeout: 3000 });
  await page.waitForTimeout(video ? 700 : 250);
  if (!video) await page.screenshot({ path: `${out}/phone-1-hold-${scheme}.png` });
  for (let i = 1; i <= 12; i += 1) { await touch("touchMove", x + i * 3, y + (i * 104) / 12); await page.waitForTimeout(video ? 40 : 10); }
  await page.waitForTimeout(video ? 500 : 150);
  if (!video) await page.screenshot({ path: `${out}/phone-2-slide-${scheme}.png` });
  await touch("touchEnd");
  await page.waitForTimeout(250);
  if (!video) await page.screenshot({ path: `${out}/phone-3-there-${scheme}.png` });
  const there = await name();
  must(there !== "workbench", `phone ${scheme}: slid to ${there}`);
  await page.waitForTimeout(1200);
  // Held and let go at once: back.
  const from = Date.now();
  await touch("touchStart", x, y);
  await page.locator(id("computer-hold")).waitFor({ timeout: 3000 });
  await touch("touchEnd");
  await page.waitForFunction((sel) => document.querySelector(sel)?.textContent?.includes("workbench"), id("home-computer"), { timeout: 3000 });
  must(true, `phone ${scheme}: hold and let go went back in ${Date.now() - from} ms`);
  await page.waitForTimeout(video ? 1500 : 100);
  const file = video ? await page.video().path() : null;
  await context.close();
  if (file) renameSync(file, `${out}/phone-gesture.webm`);
}

async function desktop(scheme) {
  const context = await browser.newContext({ viewport: { width: 1280, height: 800 }, deviceScaleFactor: 2, colorScheme: scheme });
  const page = await context.newPage();
  await page.goto(url);
  await page.locator(id("pane-computer")).first().waitFor({ timeout: 40_000 });
  await page.waitForTimeout(1200);
  const name = () => page.locator(id("pane-computer")).first().innerText();
  await page.locator(id("pane-computer-switch")).first().hover();
  await page.waitForTimeout(200);
  await page.screenshot({ path: `${out}/desktop-1-hover-${scheme}.png` });
  await page.locator(id("pane-computer-switch")).first().click();
  await page.locator(id("computer-menu")).waitFor({ timeout: 3000 });
  await page.waitForTimeout(250);
  await page.screenshot({ path: `${out}/desktop-2-menu-${scheme}.png` });
  await page.locator(id("menu-s2")).click();
  await page.waitForTimeout(300);
  must((await name()) === "studio", `desktop ${scheme}: name, one click: ${await name()}`);
  // A quick press: down, key, up. No panel, the last computer.
  await page.mouse.move(700, 700);
  await page.waitForTimeout(1200);
  await page.keyboard.down("Control"); await page.keyboard.press("Backquote"); await page.waitForTimeout(40); await page.keyboard.up("Control");
  await page.waitForTimeout(300);
  must((await name()) === "workbench", `desktop ${scheme}: Ctrl+\` once, let go: ${await name()}`);
  await page.waitForTimeout(1200);
  await page.keyboard.down("Control"); await page.keyboard.press("Backquote"); await page.waitForTimeout(80); await page.keyboard.press("Backquote"); await page.waitForTimeout(300);
  await page.screenshot({ path: `${out}/desktop-3-held-${scheme}.png` });
  const before = await name();
  must(before === "workbench", `desktop ${scheme}: held, still ${before}`);
  await page.keyboard.up("Control");
  await page.waitForTimeout(300);
  must((await name()) === "laptop", `desktop ${scheme}: let go: ${await name()}`);
  await context.close();
}

try {
  await Promise.all([phone("light", false), desktop("light")]);
  await Promise.all([phone("dark", false), desktop("dark")]);
  await phone("light", true);
} finally {
  await browser.close();
}
if (problems.length) process.exit(1);
