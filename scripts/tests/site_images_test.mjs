// The homepage's image loading policy (site/index.html): the hero cat is the one high-priority picture, every other
// picture below it loads lazily (main.js fetches a hidden case or the Get picture just ahead, never all at once),
// and every picture reserves its box. Run: node scripts/tests/site_images_test.mjs
import { readFileSync } from "node:fs";
const html = readFileSync(new URL("../../site/index.html", import.meta.url), "utf8");
const js = readFileSync(new URL("../../site/main.js", import.meta.url), "utf8");
const imgs = [...html.matchAll(/<img\b[^>]*>/g)].map(([tag]) => {
  const attr = name => tag.match(new RegExp(`\\s${name}="([^"]*)"`))?.[1];
  return { tag, src: attr("src"), loading: attr("loading"), priority: attr("fetchpriority"), w: attr("width"), h: attr("height") };
});
let fail = 0;
const check = (ok, message) => { if (!ok) { fail++; console.log("FAIL", message); } };
const hero = imgs.filter(i => i.priority === "high");
check(hero.length === 1 && /flight-/.test(hero[0].src) && hero[0].loading !== "lazy", "exactly one high-priority, eager picture: the hero cat");
// The logo is tiny and shared by the header, the Needs-you card and the dock, so the header fetch serves them all.
for (const i of imgs.filter(i => i.priority !== "high" && i.src !== "mark.png")) check(i.loading === "lazy", `lazy: ${i.src}`);
for (const i of imgs) check(i.w && i.h, `width and height: ${i.src}`);
check(imgs.length > 20, `found ${imgs.length} pictures`);
// main.js warms only what is about to be needed: a pane, the next pane, the Get section.
const warms = [...js.matchAll(/warm\(([^)]*)\)/g)].map(m => m[1]).filter(a => a !== "node");
check(warms.length && warms.every(a => /panes\[|#get|viewer$/.test(a)), `warm targets: ${warms.join(", ")}`);
check((js.match(/eager/g) || []).length === 1, "main.js switches pictures to eager in one place: warm()");
if (fail) { console.log(`${fail} failed`); process.exit(1); }
console.log(`site images: ${imgs.length} pictures, 1 eager hero, ${imgs.filter(i => i.loading === "lazy").length} lazy`);
