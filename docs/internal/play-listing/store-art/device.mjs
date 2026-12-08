// The store art's shared pieces: the headline face, a Pixel 6-shaped phone around a raw device screenshot
// (captures/: 1080x2400 from the Android app on the lane phone, real status bar and gesture bar), the night sky.
// Only hardware is drawn: body, rails, buttons and the punch-hole camera. Everything on the screen is the device's own.
import path from "node:path";
import { fileURLToPath } from "node:url";

export const HERE = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(HERE, "../../../..");
const url = (p) => "file://" + p;
export const capture = (name) => url(path.join(HERE, "captures", `${name}.png`));
export const repoFile = (p) => url(path.join(REPO, p));

const fontsCss = `@font-face{font-family:"Inter Display";src:url(${repoFile("site/fonts/inter-display-800.woff2")}) format("woff2");font-weight:800}`;

const deviceCss = `
.dev{--u:calc(var(--w)/100);position:relative;width:var(--w);padding:calc(2.1*var(--u));border-radius:calc(11.4*var(--u));
  background:var(--body,#0d0e10);box-shadow:inset 0 0 0 calc(.45*var(--u)) var(--rail,#5a5d6e),inset 0 0 0 calc(.66*var(--u)) #000,var(--shadow,none)}
.dev .btn{position:absolute;right:calc(-.62*var(--u));width:calc(.7*var(--u));border-radius:0 calc(.5*var(--u)) calc(.5*var(--u)) 0;background:var(--rail,#5a5d6e)}
.dev .pw{top:21%;height:7.5%}
.dev .vol{top:32%;height:14%}
.dev .scr{position:relative;overflow:hidden;border-radius:calc(9.3*var(--u));background:#000}
.dev .scr img{display:block;width:100%}
/* Pixel 6 punch-hole: centered in the status bar (32 of 2400 px down, 38 px across on the 1080-wide screen) */
.dev .cam{position:absolute;left:50%;top:1.333%;width:3.5%;aspect-ratio:1;transform:translate(-50%,-50%);border-radius:50%;
  background:radial-gradient(circle at 38% 36%,#2c3442 0 16%,#07080a 42%,#000 70%)}
/* A tablet held wide: even bezels, the camera in the middle of the long top edge, no buttons on the face */
.tab{--u:calc(var(--w)/100);position:relative;width:var(--w);padding:calc(2.1*var(--u));border-radius:calc(3.4*var(--u));
  background:var(--body,#0d0e10);box-shadow:inset 0 0 0 calc(.28*var(--u)) var(--rail,#5a5d6e),inset 0 0 0 calc(.42*var(--u)) #000,var(--shadow,none)}
.tab .scr{position:relative;overflow:hidden;border-radius:calc(1.3*var(--u));background:#000}
.tab .scr img{display:block;width:100%}
.tab .cam{position:absolute;left:50%;top:calc(1.05*var(--u));width:calc(.62*var(--u));aspect-ratio:1;transform:translate(-50%,-50%);border-radius:50%;
  background:radial-gradient(circle at 38% 36%,#2c3442 0 16%,#07080a 42%,#000 70%)}
.fit{white-space:nowrap;display:block;width:max-content}
`;

// One phone around a device screenshot. w: outer width in px.
export function phone(name, w, style = "") {
  return `<div class="dev" style="--w:${w}px;${style}"><i class="btn pw"></i><i class="btn vol"></i>
  <div class="scr"><img src="${capture(name)}"><i class="cam"></i></div></div>`;
}

// One tablet in landscape (16:9 capture) around a device screenshot. name: captures/ path without .png. w: outer width in px.
export function tablet(name, w, style = "") {
  return `<div class="tab" style="--w:${w}px;${style}"><i class="cam"></i><div class="scr"><img src="${capture(name)}"></div></div>`;
}

// Shrinks a headline until each .fit line fits its box (after the face has loaded).
const fitScript = `<script>
document.fonts.ready.then(() => {
  for (const h of document.querySelectorAll("[data-fit]")) {
    const lines = h.querySelectorAll(".fit"), cs = getComputedStyle(h);
    const max = h.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight);
    let size = parseFloat(cs.fontSize);
    while (size > 20 && [...lines].some(l => l.getBoundingClientRect().width > max)) { size -= 2; h.style.fontSize = size + "px"; }
  }
  document.body.dataset.ready = "1";
});
</script>`;

export const lines = (title, wrap = (t) => t) => title.map((t, i) => `<span class="fit">${wrap(t, i)}</span>`).join("");

export function page(w, h, css, body) {
  return `<!doctype html><html><head><meta charset="utf-8"><style>${fontsCss}
html,body{margin:0;width:${w}px;height:${h}px;overflow:hidden}
*{box-sizing:border-box}
.stage{position:relative;width:${w}px;height:${h}px;overflow:hidden}
${deviceCss}${css}</style></head><body>${body}${fitScript}</body></html>`;
}

// A deterministic star field.
export function stars(w, h, n, seed = 7) {
  let s = seed; const r = () => (s = (s * 16807) % 2147483647) / 2147483647;
  let out = "";
  for (let i = 0; i < n; i++) {
    const x = r() * w, y = r() * h, rad = r() < 0.08 ? 2.4 : r() * 1.3 + 0.4, o = (0.35 + r() * 0.65).toFixed(2);
    out += `<circle cx="${x.toFixed(1)}" cy="${y.toFixed(1)}" r="${rad.toFixed(2)}" fill="#fff" opacity="${o}"/>`;
  }
  return `<svg width="${w}" height="${h}" viewBox="0 0 ${w} ${h}" style="position:absolute;inset:0">${out}</svg>`;
}
