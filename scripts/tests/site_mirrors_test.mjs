// The site's Mac and Android download mirror switch (site/mirrors.js): only a mainland China visitor, only an https mirror, and
// GitHub otherwise. Run: node scripts/tests/site_mirrors_test.mjs
import { readFileSync } from "node:fs";
const src = readFileSync(new URL("../../site/mirrors.js", import.meta.url), "utf8");
const DMG = "https://github.com/daoleno/mewla/releases/latest/download/Mewla-macos-arm64.dmg";
async function run({ zone, list, ok = true }) {
  const link = { href: DMG, getAttribute: () => DMG };
  let fetched = 0;
  // The downloads are all it may touch: no link or line of the page changes with the country.
  const found = { 'a[href^="https://github.com/daoleno/mewla/releases/latest/download/"]': [link] };
  const env = {
    Intl: { DateTimeFormat: () => ({ resolvedOptions: () => ({ timeZone: zone }) }) },
    fetch: async () => { fetched++; return { ok, text: async () => list }; },
    document: { baseURI: "https://mewla.ai/", querySelectorAll: (which) => found[which] ?? (() => { throw new Error(`unexpected selector ${which}`); })() },
    URL,
  };
  new Function(...Object.keys(env), src)(...Object.values(env));
  await new Promise((resolve) => setTimeout(resolve, 10));
  return { href: link.href, fetched };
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
  const { href, fetched } = await run(input);
  if (href !== want) { fail++; console.log("FAIL", input, href); }
  if (!["Asia/Shanghai", "Asia/Urumqi"].includes(input.zone) && fetched) { fail++; console.log("FAIL fetched outside mainland", input); }
}
if (fail) { console.log(`${fail} failed`); process.exit(1); }
console.log("all mirrors.js cases pass");
