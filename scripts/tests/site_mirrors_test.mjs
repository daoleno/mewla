// The site's Mac download mirror switch and its iPhone links (site/mirrors.js): only a mainland China visitor, only an https mirror, and
// GitHub otherwise. Run: node scripts/tests/site_mirrors_test.mjs
import { readFileSync } from "node:fs";
const src = readFileSync(new URL("../../site/mirrors.js", import.meta.url), "utf8");
const STORE = "https://apps.apple.com/app/mewla/id6846463285";
const DMG = "https://github.com/daoleno/mewla/releases/latest/download/Mewla-macos-arm64.dmg";
const TESTFLIGHT = "https://testflight.apple.com/join/mG4MkEp3";
async function run({ zone, list, ok = true, iphone = true }) {
  const link = { href: DMG, getAttribute: () => DMG };
  const button = { href: STORE, lastChild: { textContent: " iPhone · App Store" } };
  const elsewhere = { hidden: false };
  const mainland = { hidden: true };
  let fetched = 0;
  // A page without the iPhone button and its lines (get/android) has none of the three.
  const found = {
    'a.download[href^="https://apps.apple.com/"]': iphone ? [button] : [],
    ".elsewhere": iphone ? [elsewhere] : [],
    ".mainland": iphone ? [mainland] : [],
    'a[href^="https://github.com/daoleno/mewla/releases/latest/download/"]': [link],
  };
  const env = {
    Intl: { DateTimeFormat: () => ({ resolvedOptions: () => ({ timeZone: zone }) }) },
    fetch: async () => { fetched++; return { ok, text: async () => list }; },
    document: { baseURI: "https://mewla.ai/", querySelectorAll: (which) => found[which] ?? (() => { throw new Error(`unexpected selector ${which}`); })() },
    URL,
  };
  new Function(...Object.keys(env), src)(...Object.values(env));
  await new Promise((resolve) => setTimeout(resolve, 10));
  return { href: link.href, fetched, button: button.href, label: button.lastChild.textContent, elsewhere: elsewhere.hidden, mainland: mainland.hidden };
}

// Each page with an iPhone button: the App Store as written, and for the mainland a TestFlight line beside an App Store one.
for (const page of ["../../site/index.html", "../../site/get/ios/index.html"]) {
  const html = readFileSync(new URL(page, import.meta.url), "utf8");
  const count = (part) => html.split(part).length - 1;
  const buttons = [...html.matchAll(/<a class="download"[^>]*href="([^"]+)"/g)].filter(([, href]) => href === STORE).length;
  const elsewhere = [...html.matchAll(/<p class="small store-line elsewhere">.*<\/p>/g)].map(([line]) => line);
  const mainland = [...html.matchAll(/<p class="small store-line mainland" hidden>.*<\/p>/g)].map(([line]) => line);
  const ok = buttons > 0 && elsewhere.length === buttons && mainland.length === buttons && count("mirrors.js") === 1 &&
    elsewhere.every((line) => line.includes("https://testflight.apple.com/join/mG4MkEp3")) &&
    mainland.every((line) => line.includes(`href="${STORE}"`) && line.includes("needs an Apple Account from outside mainland China"));
  if (!ok) { console.log("FAIL page", page, buttons, elsewhere.length, mainland.length); process.exit(1); }
}
const cases = [
  [{ zone: "Asia/Shanghai", list: "# none\n" }, DMG],
  [{ zone: "Asia/Shanghai", list: "# a mirror\n https://dl.example.cn/mewla/ \n" }, "https://dl.example.cn/mewla/releases/latest/download/Mewla-macos-arm64.dmg"],
  [{ zone: "Asia/Urumqi", list: "http://plain.example\nhttps://ok.example" }, "https://ok.example/releases/latest/download/Mewla-macos-arm64.dmg"],
  [{ zone: "Asia/Shanghai", list: "https://evil.example/a b" }, DMG],
  [{ zone: "Asia/Shanghai", list: "https://ok.example", ok: false }, DMG],
  [{ zone: "Asia/Hong_Kong", list: "https://ok.example" }, DMG],
  [{ zone: "America/Los_Angeles", list: "https://ok.example" }, DMG],
];
// A page with no iPhone button still gets its mirror.
if ((await run({ zone: "Asia/Shanghai", list: "https://ok.example", iphone: false })).href !== "https://ok.example/releases/latest/download/Mewla-macos-arm64.dmg") {
  console.log("FAIL page without an iPhone button");
  process.exit(1);
}
let fail = 0;
for (const [input, want] of cases) {
  const got = await run(input);
  const { href, fetched } = got;
  // The App Store has no Mewla in mainland China, mirror or not: TestFlight is the button there, the App Store the line.
  const mainland = ["Asia/Shanghai", "Asia/Urumqi"].includes(input.zone);
  const iphone = mainland ? [TESTFLIGHT, " iPhone · TestFlight", true, false] : [STORE, " iPhone · App Store", false, true];
  if (JSON.stringify([got.button, got.label, got.elsewhere, got.mainland]) !== JSON.stringify(iphone)) { fail++; console.log("FAIL iPhone", input, got); }
  if (href !== want) { fail++; console.log("FAIL", input, href); }
  if (!["Asia/Shanghai", "Asia/Urumqi"].includes(input.zone) && fetched) { fail++; console.log("FAIL fetched outside mainland", input); }
}
if (fail) { console.log(`${fail} failed`); process.exit(1); }
console.log("all mirrors.js cases pass");
