// Settings as a phone and a desktop window show it, on client/ui/fixture/SettingsApp.tsx (scripts/shots/settings-phone.sh).
//   node settings-phone.mjs PLAYWRIGHT_CORE URL OUTDIR SCENES.json
// SCENES: [{ name, page?: testID to press, at?: testID to bring into view, width, height, touch, scheme, zoom?, feed, usage, update, press? }]
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";

const [core, url, out, file] = process.argv.slice(2);
const { chromium } = createRequire(import.meta.url)(core);
const id = (name) => `[data-testid="${name}"]`;
const browser = await chromium.launch();
let failed = 0;
async function shoot(scene) {
  const touch = scene.touch !== false;
  const context = await browser.newContext({ viewport: { width: scene.width ?? 390, height: scene.height ?? 844 }, deviceScaleFactor: 2, isMobile: touch, hasTouch: touch, colorScheme: scene.scheme ?? "dark", locale: scene.locale ?? "en-US", timezoneId: "Asia/Shanghai" });
  try {
    // NSH reads the text scale off the root font (16 px is 1).
    if (scene.text) await context.addInitScript((size) => { const set = () => document.documentElement?.style.setProperty("font-size", size); set(); document.addEventListener("DOMContentLoaded", set); }, `${scene.text * 100}%`);
    const page = await context.newPage();
    const headers = { "access-control-allow-origin": "*", "access-control-allow-headers": "*", "access-control-allow-methods": "*" };
    await page.route("https://scene.invalid/**", (route) => {
      if (route.request().method() === "OPTIONS") return route.fulfill({ status: 204, headers });
      const path = new URL(route.request().url()).pathname.slice(1);
      const body = { "scene.json": { update: scene.update ?? { kind: "current" } }, feed: scene.feed, usage: scene.usage, genui: { enabled: true }, comics: { enabled: true } }[path];
      return body ? route.fulfill({ status: 200, headers, contentType: "application/json", body: JSON.stringify(body) }) : route.fulfill({ status: 404, headers, body: "404" });
    });
    await page.goto(url);
    const press = async (name) => {
      const at = page.locator(id(name)).last();
      await at.waitFor({ timeout: 12_000 });
      await at.scrollIntoViewIfNeeded({ timeout: 4_000 });
      await (touch ? at.tap() : at.click());
    };
    await page.locator(id("settings")).last().waitFor({ timeout: 20_000 });
    await page.waitForTimeout(900);
    for (const name of scene.press ?? []) await press(name);
    if (scene.at) await page.locator(id(scene.at)).last().evaluate((node) => node.scrollIntoView({ block: "end" }));
    await page.waitForTimeout(900);
    await page.screenshot({ path: `${out}/${scene.name}.png` });
    if (scene.say) console.log(scene.name, JSON.stringify(await page.locator(id(scene.say)).last().innerText()));
  } catch (error) {
    failed += 1;
    console.error(`${scene.name}: ${String(error).split("\n")[0]}`);
    await context.pages()[0]?.screenshot({ path: `${out}/${scene.name}.failed.png` }).catch(() => {});
  } finally {
    await context.close();
  }
}
const scenes = JSON.parse(readFileSync(file, "utf8"));
// Three at a time: a browser page each.
const queue = [...scenes];
await Promise.all([1, 2, 3].map(async () => { while (queue.length) await shoot(queue.shift()); }));
await browser.close();
process.exit(failed ? 1 : 0);
