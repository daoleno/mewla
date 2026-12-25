// Draws the store pictures in headless Chrome: each is a page of style.css over site/paper.css, a capture and a cat.
//   node render.mjs [set...]   a set: appstore, phone, tablet7, tablet10, feature (default all). STORE_OUT writes elsewhere.
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";
import { pathToFileURL } from "node:url";
import { FEATURE, PICTURES } from "./pictures.mjs";

const { chromium } = createRequire(import.meta.url)(process.env.PLAYWRIGHT_CORE);
const here = import.meta.dirname, repo = path.resolve(here, "../../..");
const url = (file) => pathToFileURL(path.resolve(repo, file)).href;

// Page size in CSS pixels at a scale, the captures and frame it uses, where it goes. `cat`: the stickers' size against the 6.9" iPhone's.
const SETS = {
  appstore: { w: 440, h: 956, scale: 3, captures: "ios", frame: "iphone", cat: 1, out: "app-store-listing", file: (i, p) => `${i}-${p.name}.jpg` },
  phone: { w: 432, h: 768, scale: 2.5, captures: "phone", frame: "android", place: "phone", cat: 0.74, out: "play-listing", file: (i, p) => `phone-${i}-${p.name}.png` },
  tablet7: { w: 960, h: 540, scale: 2, captures: "tablet7", frame: "tablet", place: "tablet", cat: 0.4, out: "play-listing", file: (i, p) => `tablet7-${i}-${p.name}.png` },
  tablet10: { w: 960, h: 540, scale: 2, captures: "tablet10", frame: "tablet", place: "tablet", cat: 0.4, out: "play-listing", file: (i, p) => `tablet10-${i}-${p.name}.png` },
  feature: { w: 1024, h: 500, scale: 1, out: "play-listing" },
};
// The dashed flight line of the whole row, a hundred wide a picture: it enters each where it left the one before.
const wave = (n) => `M0 68${Array.from({ length: n }, (_, i) => `C${i * 100 + 25} 68 ${i * 100 + 25} 53 ${i * 100 + 50} 53S${i * 100 + 75} 68 ${i * 100 + 100} 68`).join("")}`;

const head = (body, cls, style) => `<!doctype html><meta charset="utf-8"><link rel="stylesheet" href="${url("site/paper.css")}">
<link rel="stylesheet" href="${pathToFileURL(path.join(here, "style.css")).href}"><body class="${cls}" style="${style}">${body}</body>`;
const words = (p) => `<div class="words"><h1><span>${p.head[0]}</span>${p.head.slice(1).map((line) => `<em>${line}</em>`).join("")}</h1>${p.line ? `<p class="line">${p.line}</p>` : ""}</div>`;
const flight = (i, n) => `<svg class="flight" viewBox="0 0 ${n * 100} 100" style="left:${-i * 100}vw;width:${n * 100}vw"><path d="${wave(n)}"/></svg>`;

function picture(set, p, i) {
  const cats = p.cats.map((cat) => ({ ...cat, ...cat[set.place], gone: cat[set.place] === null })).filter((c) => !c.gone).map((c) => {
    const edge = c.left === undefined ? `right:${c.right * set.cat}vw` : `left:${set.place === "tablet" ? c.left : 50 - (50 - c.left) * set.cat}vw`;
    return `<img class="cat" src="${url(c.src)}" style="width:${c.width * set.cat}vw;bottom:${c.bottom * set.cat}vw;${edge}">`;
  }).join("");
  return head(`<div class="stripe" style="background-position-x:${-i * set.w}px"></div>${flight(i, PICTURES.length)}${words(p)}
<div class="device"><div class="screen"><i class="camera"></i><img src="${pathToFileURL(path.join(here, "captures", set.captures, `${p.capture}.png`)).href}"></div></div>${cats}`,
  `${set.frame} ${p.cream ? "cream" : ""}`, `--h:${p.h}`);
}
const feature = () => head(`<div class="stripe"></div><svg class="flight" viewBox="0 0 1024 500"><path d="M-10 372C120 452 330 440 440 400S590 330 700 350"/></svg>${words(FEATURE)}<img class="cat" src="${url(FEATURE.cat)}">`, "feature", "");

const asked = process.argv.slice(2);
for (const name of asked) if (!SETS[name]) throw new Error(`no set ${name}: ${Object.keys(SETS).join(", ")}`);
const browser = await chromium.launch({ executablePath: process.env.CHROME ?? "/usr/bin/google-chrome-stable", args: ["--allow-file-access-from-files"] });
const tmp = fs.mkdtempSync(path.join(process.env.TMPDIR ?? "/tmp", "store-art-"));

async function draw(set, html, file, dark) {
  const page = await browser.newPage({ viewport: { width: set.w, height: set.h }, deviceScaleFactor: set.scale, colorScheme: dark ? "dark" : "light" });
  const lost = [], source = path.join(tmp, `${path.basename(path.dirname(file))}-${path.basename(file)}.html`), shot = `${source}.png`;
  page.on("requestfailed", (request) => lost.push(request.url()));
  fs.writeFileSync(source, html);
  await page.goto(pathToFileURL(source).href, { waitUntil: "load" });
  await page.evaluate(async () => {
    await Promise.all([...document.images].map((img) => img.decode()));
    await Promise.all(["800 20px InterDisplay", "italic 700 20px Fraunces", "20px DM"].map((font) => document.fonts.load(font)));
    await document.fonts.ready;
  });
  // A font or picture that did not load, or a headline over the edge, must stop here: the picture would only look a little off.
  const wrong = await page.evaluate(() => [
    ...["800 20px InterDisplay", "italic 700 20px Fraunces", "20px DM"].filter((font) => !document.fonts.check(font)),
    ...[...document.querySelectorAll("h1 span, h1 em, .line")].filter((row) => {
      const range = document.createRange(); range.selectNodeContents(row); const box = range.getBoundingClientRect();
      return box.width > 0 && (box.left < innerWidth * 0.02 || box.right > innerWidth * 0.98);
    }).map((row) => `over the edge: ${row.textContent}`)]);
  if (lost.length || wrong.length) throw new Error(`${path.basename(file)}: ${[...lost, ...wrong].join("; ")}`);
  await page.screenshot({ path: shot });
  await page.close();
  fs.mkdirSync(path.dirname(file), { recursive: true });
  // Neither store takes an alpha channel.
  execFileSync("magick", [shot, "-alpha", "off", "-strip", ...(file.endsWith(".jpg") ? ["-quality", "92", "-sampling-factor", "4:4:4"] : ["-define", "png:color-type=2"]), file]);
  console.log(path.relative(repo, file));
}

try {
  await Promise.all((asked.length ? asked : Object.keys(SETS)).flatMap((name) => {
    const set = SETS[name], out = path.join(process.env.STORE_OUT ?? path.dirname(here), set.out);
    if (name === "feature") return [draw(set, feature(), path.join(out, "feature-1024x500.png"), false)];
    return PICTURES.filter((p) => p[set.place] !== false).map((p, i) => draw(set, picture(set, p, i), path.join(out, set.file(i + 1, p)), p.dark));
  }));
} finally {
  await browser.close();
  fs.rmSync(tmp, { recursive: true, force: true });
}
