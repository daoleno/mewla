import { createRequire } from "node:module";
import fs from "node:fs";
import path from "node:path";
import { pathToFileURL } from "node:url";
import { PICTURES } from "./pictures.mjs";
const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_CORE);
const here = import.meta.dirname, repo = path.resolve(here, "../../..");
const [out, design, captures] = process.argv.slice(2);
const url = (p) => pathToFileURL(path.resolve(repo, p)).href;
const shape = { w: 440, h: 956, scale: 3 };
const FLIGHT = { a: "M-6 74C10 52 40 52 62 57S92 74 104 66S146 48 168 57S192 78 206 66S246 50 266 57S292 74 306 62", b: "" };

function page(p, i, n) {
  const cat = (c) => `<img class="cat" src="${url(c.src)}" style="${Object.entries(c.at).map(([k, v]) => `${k}:${k === "transform" ? v : v + "vw"}`).join(";")}">`;
  const d = p[design];
  return `<!doctype html><meta charset="utf-8"><link rel="stylesheet" href="${url("site/paper.css")}"><link rel="stylesheet" href="${url("docs/internal/store-art/style.css")}">
<body class="${design} ${d.ground ?? ""}" style="--h:${d.h ?? 14}">
${design === "a" ? `<div class="stripe" style="background-position-x:${-i * shape.w}px"></div>` : `<div class="felt"></div><div class="seam"></div>`}
${FLIGHT[design] ? `<svg class="flight" viewBox="0 0 ${n * 100} 217.3" style="left:${-i * 100}vw;width:${n * 100}vw" preserveAspectRatio="none"><path d="${FLIGHT[design]}"/></svg>` : ""}
<div class="words"><h1><span>${p.head[0]}</span><em>${p.head[1]}</em></h1>${p.line ? `<p class="line">${p.line}</p>` : ""}</div>
<div class="phone"><div class="screen"><div class="island"></div><img src="${pathToFileURL(path.resolve(captures, p.capture + ".png")).href}"></div></div>
${d.cats.map(cat).join("")}</body>`;
}

const browser = await chromium.launch({ executablePath: process.env.CHROME ?? "/usr/bin/google-chrome-stable", args: ["--allow-file-access-from-files"] });
fs.mkdirSync(out, { recursive: true });
await Promise.all(PICTURES.map(async (p, i) => {
  const tab = await browser.newPage({ viewport: { width: shape.w, height: shape.h }, deviceScaleFactor: shape.scale, colorScheme: "light" });
  const src = path.join(out, `.${p.name}.html`);
  fs.writeFileSync(src, page(p, i, PICTURES.length));
  tab.on("requestfailed", (r) => { throw new Error(`missing ${r.url()}`); });
  await tab.goto(pathToFileURL(src).href, { waitUntil: "load" });
  await tab.evaluate(async () => {
    await Promise.all([...document.images].map((img) => img.decode()));
    await document.fonts.ready;
    const missing = [...document.fonts].filter((f) => f.status === "error").map((f) => f.family);
    if (missing.length || !document.fonts.check("italic 700 20px Fraunces")) throw new Error(`fonts: ${missing}`);
  });
  await tab.screenshot({ path: path.join(out, `${i + 1}-${p.name}.png`) });
  fs.rmSync(src);
}));
await browser.close();
