// Everybody gets the same "Get Mewla", whatever they hold and wherever they are: both phones, every computer.
// Run: node scripts/tests/site_phone_test.mjs
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
const site = new URL("../../site/", import.meta.url);
const read = (path) => readFileSync(new URL(path, site), "utf8");

// Nothing on the site is shown or left out by device or country.
const files = readdirSync(site, { recursive: true }).map((path) => path.replaceAll("\\", "/")).filter((path) => /\.(html|css|js)$/.test(path));
assert.ok(files.includes("index.html") && files.includes("get/ios/index.html"));
for (const path of files) {
  assert.doesNotMatch(read(path), /data-phone|dataset\.phone|from-phone|from-computer|on-ios|on-android|store-line|class="[^"]*\b(elsewhere|mainland)\b/, path);
}
// The browser's name only picks which computer tab is open first.
const main = read("main.js");
const guesses = main.split("\n").filter((line) => line.includes("userAgent"));
assert.equal(guesses.length, 1);
assert.match(guesses[0], /^pickPlatform\(/);
for (const path of files.filter((path) => path !== "main.js")) assert.doesNotMatch(read(path), /userAgent|maxTouchPoints/, path);
const first = (userAgent) => {
  let got;
  new Function("navigator", "pickPlatform", guesses[0])({ userAgent }, (platform) => { got = platform; });
  return got;
};
assert.equal(first("Mozilla/5.0 (Windows NT 10.0; Win64; x64)"), "ps");
assert.equal(first("Mozilla/5.0 (X11; Linux x86_64)"), "sh");
for (const agent of ["(Macintosh; Intel Mac OS X 10_15_7)", "(iPhone; CPU iPhone OS 26_1 like Mac OS X)", "(Linux; Android 10; K)"]) assert.equal(first(`Mozilla/5.0 ${agent}`), "mac");

// One list of steps, nothing folded: the app, the computer, the code.
const html = read("index.html");
const get = html.slice(html.indexOf('<section id="get">'), html.indexOf("</main>"));
assert.equal(html.match(/<ol class="steps">/g)?.length, 1);
assert.doesNotMatch(get, /<details|\shidden[\s>]/);
assert.deepEqual([...get.matchAll(/<h3><b>(\d)<\/b> ([^<]+)<\/h3>/g)].map(([, n, name]) => `${n} ${name}`), ["1 Get the app", "2 On your computer", "3 Scan the code"]);

// Every way to the app, each counted as one.
const apps = [...get.matchAll(/<a class="(\w+)" data-count="app" href="([^"]+)">([^<]+)<\/a>/g)].map(([, ...link]) => link);
assert.deepEqual(apps, [
  ["download", "https://apps.apple.com/app/mewla/id6846463285", "App Store"],
  ["also", "https://testflight.apple.com/join/mG4MkEp3", "TestFlight"],
  ["download", "get/android/", "Google Play beta"],
  ["also", "get/android/#apk", "APK"],
]);
// Every computer, with what visit.js counts as a download, and the way there from a phone.
assert.deepEqual([...get.matchAll(/data-platform="(\w+)"/g)].map(([, name]) => name), ["mac", "sh", "ps"]);
assert.match(get, /class="mac-get" data-for="mac"><a class="download" href="https:\/\/github\.com\/daoleno\/mewla\/releases\/latest\/download\/Mewla-macos-arm64\.dmg"/);
assert.match(get, /class="cmd cmd-card" data-link="installScript"><code data-cmd="curl -fsSL \{\} \| sh">/);
assert.match(get, /class="cmd cmd-card"><code>irm https:\/\/mewla\.ai\/install\.ps1 \| iex</);
assert.match(get, /class="also send" data-count="share"/);

// Google Play's page of Mewla is a 404 for whoever has not joined the testers: only their own page leads there, or
// get/moved.json once Play is public.
for (const path of files) assert.doesNotMatch(read(path), /play\.google\.com\/store|market:\/\//, path);

// The iPhone page has both ways too, and the Android page never hides the APK.
const ios = read("get/ios/index.html");
for (const [, href] of apps.slice(0, 2)) assert.ok(ios.includes(`href="${href}"`), href);
// Newcomers first, moving from the old app after them; who comes from the old app finds the way there at the top.
assert.deepEqual([...ios.matchAll(/<li class="step(?: note)?" id="([^"]+)"/g)].map(([, id]) => id), ["step-install", "step-computer", "step-pair", "step-move"]);
assert.ok(ios.indexOf('href="#step-move"') > 0 && ios.indexOf('href="#step-move"') < ios.indexOf('id="step-install"'));
assert.ok(html.includes('id="computer-step"') && ios.includes('href="../../#computer-step"'));
// The Android page says how Mewla gets onto the computer before it asks for the code, whichever way the app came.
const android = read("get/android/index.html");
const computer = android.match(/<li class="step" id="step-computer" data-ch="([^"]+)">[\s\S]*?<\/li>/);
assert.equal(computer[1], "beta apk play");
assert.ok(computer[0].includes('href="../../#computer-step"') && computer.index < android.indexOf('id="step-pair"'));
const tabs = [...android.matchAll(/<button class="tab[^>]*>/g)].map(([tag]) => tag);
assert.equal(tabs.length, 3);
for (const tab of tabs) assert.doesNotMatch(tab, /\shidden/);
console.log("everybody gets the same Get Mewla");
