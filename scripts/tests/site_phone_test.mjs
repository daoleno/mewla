// Which visitors get the phone's three steps on the homepage (the script in site/index.html's head), and that both
// orders lead to the same places. Run: node scripts/tests/site_phone_test.mjs
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
const html = readFileSync(new URL("../../site/index.html", import.meta.url), "utf8");
const src = html.match(/<script>\n(\/\/ A visitor on a phone[\s\S]*?)<\/script>/)[1];
const seen = (userAgent, maxTouchPoints = 0) => {
  const document = { documentElement: { dataset: {} } };
  new Function("navigator", "document", src)({ userAgent, maxTouchPoints }, document);
  return document.documentElement.dataset.phone ?? "";
};
const MAC = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.1 Safari/605.1.15";
const cases = [
  ["iPhone Safari", "Mozilla/5.0 (iPhone; CPU iPhone OS 26_1 like Mac OS X) AppleWebKit/605.1.15 Version/26.1 Mobile/15E148 Safari/604.1", 5, "ios"],
  ["iPhone, inside X", "Mozilla/5.0 (iPhone; CPU iPhone OS 26_1 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 Twitter for iPhone/11.40", 5, "ios"],
  ["iPad", MAC, 5, "ios"],
  ["Mac", MAC, 0, ""],
  ["Android Chrome", "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 Chrome/147.0.0.0 Mobile Safari/537.36", 5, "android"],
  ["Linux", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/147.0.0.0 Safari/537.36", 0, ""],
  ["Windows with a touch screen", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/147.0.0.0 Safari/537.36", 10, ""],
];
let fail = 0;
for (const [name, agent, touch, want] of cases) {
  const got = seen(agent, touch);
  if (got !== want) { fail++; console.log("FAIL", name, JSON.stringify(got)); }
}
const store = html.match(/https:\/\/apps\.apple\.com\/app\/mewla\/id\d+/g) ?? [];
// Each order has the button and the mainland line.
if (store.length !== 4 || new Set(store).size !== 1) { fail++; console.log("FAIL the App Store link differs between the computer's steps and the phone's", store); }
// A phone must reach the same guide as desktop without pinning the beta after Play goes public.
const android = html.match(/<div class="on-android">([\s\S]*?)<\/div>/)[1];
const links = [...android.matchAll(/<a ([^>]+)>(.*?)<\/a>/g)];
assert.equal(links.length, 2);
assert.match(links[0][1], /class="download"/);
assert.match(links[0][1], /data-count="app"/);
assert.match(links[0][1], /href="get\/android\/"/);
assert.match(links[0][2], /Google Play beta/);
assert.match(links[1][1], /href="get\/android\/#apk"/);
assert.match(links[1][2], /APK/);
assert.doesNotMatch(android, /allow the install|\.apk/i);
assert.equal(html.match(/href="get\/android\/"/g)?.length, 2);

if (fail) { console.log(`${fail} failed`); process.exit(1); }
console.log("all phone steps cases pass");
