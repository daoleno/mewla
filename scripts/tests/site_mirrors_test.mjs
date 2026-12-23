// The site's Mac download mirror switch and its iPhone link (site/mirrors.js): only a mainland China visitor, only an https mirror, and
// GitHub otherwise. Run: node scripts/tests/site_mirrors_test.mjs
import { readFileSync } from "node:fs";
const src = readFileSync(new URL("../../site/mirrors.js", import.meta.url), "utf8");
const STORE = "https://apps.apple.com/app/mewla/id6846463285";
const DMG = "https://github.com/daoleno/mewla/releases/latest/download/Mewla-macos-arm64.dmg";
async function run({ zone, list, ok = true }) {
  const link = { href: DMG, getAttribute: () => DMG };
  const store = { href: STORE, lastChild: { textContent: " App Store" } };
  const line = { hidden: false };
  let fetched = 0;
  const env = {
    Intl: { DateTimeFormat: () => ({ resolvedOptions: () => ({ timeZone: zone }) }) },
    fetch: async () => { fetched++; return { ok, text: async () => list }; },
    document: { baseURI: "https://mewla.ai/", querySelectorAll: (which) => which === ".no-store" ? [line] : which.includes("apps.apple.com") ? [store] : [link] },
    URL,
  };
  new Function(...Object.keys(env), src)(...Object.values(env));
  await new Promise((resolve) => setTimeout(resolve, 10));
  return { href: link.href, fetched, store: store.href, label: store.lastChild.textContent, hidden: line.hidden };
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
let fail = 0;
for (const [input, want] of cases) {
  const { href, fetched, store, label, hidden } = await run(input);
  // The App Store has no Mewla in mainland China, mirror or not.
  const mainland = ["Asia/Shanghai", "Asia/Urumqi"].includes(input.zone);
  if (mainland !== (store === "https://testflight.apple.com/join/mG4MkEp3" && label === " TestFlight" && hidden) || (!mainland && (store !== STORE || hidden))) { fail++; console.log("FAIL iPhone link", input, store, label, hidden); }
  if (href !== want) { fail++; console.log("FAIL", input, href); }
  if (!["Asia/Shanghai", "Asia/Urumqi"].includes(input.zone) && fetched) { fail++; console.log("FAIL fetched outside mainland", input); }
}
if (fail) { console.log(`${fail} failed`); process.exit(1); }
console.log("all mirrors.js cases pass");
