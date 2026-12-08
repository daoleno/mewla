// Renders the store art from captures/ in headless Chrome: OUT/phone-N-<name>.png (1080x1920) and OUT/feature-1024x500.png.
//   node render.mjs OUT [name...]     (playwright-core from PLAYWRIGHT_CORE, Chrome from CHROME)
import { createRequire } from "node:module";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { FRAMES, phoneFrame, featureGraphic } from "./frames.mjs";
const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_CORE ?? "playwright-core");
const [out, ...only] = process.argv.slice(2);
if (!out) throw new Error("usage: render.mjs OUT [name...]");
fs.mkdirSync(out, { recursive: true });
const browser = await chromium.launch({ executablePath: process.env.CHROME ?? "/usr/bin/google-chrome-stable", args: ["--allow-file-access-from-files"] });
const tmp = fs.mkdtempSync(path.join(process.env.TMPDIR ?? os.tmpdir(), "store-art-"));

async function shoot(html, w, h, file) {
  const src = path.join(tmp, "page.html");
  fs.writeFileSync(src, html);
  const page = await browser.newPage({ viewport: { width: w, height: h }, deviceScaleFactor: 1 });
  await page.goto("file://" + src);
  await page.waitForSelector("body[data-ready]");
  await page.waitForTimeout(200);
  await page.screenshot({ path: file });
  await page.close();
  console.log(path.basename(file));
}

for (const [i, f] of FRAMES.entries()) {
  if (only.length && !only.includes(f.name)) continue;
  if (!fs.existsSync(path.join(import.meta.dirname, "captures", `${f.name}.png`))) { console.log(`skip ${f.name}: no capture`); continue; }
  await shoot(phoneFrame(f), 1080, 1920, path.join(out, `phone-${i + 1}-${f.name}.png`));
}
if (!only.length || only.includes("feature")) await shoot(featureGraphic(), 1024, 500, path.join(out, "feature-1024x500.png"));
await browser.close();
fs.rmSync(tmp, { recursive: true, force: true });
