// Night Shift: the Play listing's phone screenshots (1080x1920), feature graphic (1024x500) and tablet frames.
// Each frame is one feature, shown by a real device screenshot (captures/), under a big two-line headline.
import { page, phone, lines, stars, repoFile } from "./device.mjs";

// In Play's order: the first three carry the listing.
export const FRAMES = [
  { name: "plan", title: ["Naps all day.", "Ships all night."], cat: true },
  { name: "tray", title: ["One person.", "A whole team."] },
  { name: "lock", title: ["It calls you only", "when it matters."] },
  { name: "session", title: ["Every agent,", "one tap away."] },
  { name: "find-list", title: ["Find anything", "in Brain."] },
  { name: "computers", title: ["Every computer,", "one phone."] },
  { name: "calendar", title: ["It keeps going", "while you're away."] },
  { name: "providers", title: ["Your agents.", "Your models."] },
];

const SKY = "radial-gradient(120% 70% at 50% 0%,#33296A 0%,#171633 45%,#08091A 100%)";
const head = (t) => lines(t, (s, i) => (i ? `<span class="y">${s}</span>` : s));
const NAP = repoFile("site/pets/dango/idle-still.webp");

export function phoneFrame(f, W = 1080, H = 1920) {
  const pw = 600, top = 560;
  return page(W, H, `
.stage{background:${SKY}}
.moon{position:absolute;right:120px;top:96px;width:112px;height:112px;border-radius:50%;box-shadow:-24px 13px 0 0 #FFD98C;transform:rotate(-10deg);filter:drop-shadow(0 0 30px rgba(255,217,140,.45))}
h1{position:absolute;left:80px;right:80px;top:190px;margin:0;text-align:center;font:800 112px/1.04 "Inter Display";letter-spacing:-.035em;color:#fff}
h1 .fit{margin:0 auto}
h1 .y{color:#FFD98C}
.glow{position:absolute;left:50%;top:700px;width:960px;height:960px;margin-left:-480px;border-radius:50%;background:radial-gradient(circle,rgba(120,100,255,.32),rgba(120,100,255,0) 65%)}
.ph{position:absolute;left:50%;top:${top}px;transform:translateX(-50%)}
.cat{position:absolute;left:${W / 2 + 40}px;top:${top - 198}px;width:220px;filter:drop-shadow(0 10px 20px rgba(0,0,0,.4))}`,
    `<div class="stage">${stars(W, 900, 140)}<div class="moon"></div><div class="glow"></div>
<h1 data-fit>${head(f.title)}</h1>
<div class="ph">${phone(f.name, pw, "--shadow:0 0 0 1px rgba(255,255,255,.06),0 40px 120px -10px rgba(10,8,40,.9)")}</div>
${f.cat ? `<img class="cat" src="${NAP}">` : ""}</div>`);
}

export function featureGraphic() {
  const W = 1024, H = 500;
  return page(W, H, `
.stage{background:radial-gradient(90% 120% at 75% 0%,#33296A 0%,#171633 50%,#08091A 100%)}
h1{position:absolute;left:70px;top:150px;width:540px;margin:0;font:800 68px/1.06 "Inter Display";letter-spacing:-.035em;color:#fff}
h1 .y{color:#FFD98C}
.moon{position:absolute;left:72px;top:70px;width:54px;height:54px;border-radius:50%;box-shadow:-12px 6px 0 0 #FFD98C;transform:rotate(-10deg)}
.ph{position:absolute;left:660px;top:112px}
.cat{position:absolute;left:800px;top:-10px;width:130px}`,
    `<div class="stage">${stars(W, H, 70, 3)}<div class="moon"></div><h1 data-fit>${head(["Naps all day.", "Ships all night."])}</h1>
<div class="ph">${phone("plan", 290, "--shadow:0 30px 80px -10px rgba(0,0,0,.8)")}</div><img class="cat" src="${NAP}"></div>`);
}
