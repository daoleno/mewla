// The site's visit counter (site/visit.js): what it sends, and that it sends nothing when off.
// Run: node scripts/tests/site_visit_test.mjs
import { readFileSync } from "node:fs";
const src = readFileSync(new URL("../../site/visit.js", import.meta.url), "utf8");
function run({ host = "mewla.ai", path = "/", referrer = "", dnt = null, gpc = false, Element = class {} }) {
  const sent = [];
  const listeners = {};
  const env = {
    navigator: { doNotTrack: dnt, globalPrivacyControl: gpc, sendBeacon: (url, body) => { sent.push([url, body]); return true; } },
    window: {},
    location: { hostname: host, pathname: path },
    document: { referrer, addEventListener: (t, f) => { listeners[t] = f; } },
    Element,
    URL,
  };
  new Function(...Object.keys(env), src)(...Object.values(env));
  return { sent, listeners };
}
const cases = [
  [{ path: "/" }, '{"page":"home","ref":"direct"}'],
  [{ path: "/docs/cli/", referrer: "https://news.ycombinator.com/item?id=1" }, '{"page":"docs","ref":"hackernews"}'],
  [{ path: "/privacy/zh/", referrer: "https://www.google.co.jp/" }, '{"page":"privacy","ref":"google"}'],
  [{ path: "/support/", referrer: "https://mewla.ai/" }, '{"page":"support","ref":"mewla"}'],
  [{ path: "/pets/x", referrer: "https://intranet.corp.example/secret" }, '{"page":"other","ref":"other"}'],
  [{ path: "/", referrer: "https://evilgithub.com/" }, '{"page":"home","ref":"other"}'],
];
// Communities: the bare host and its subdomains land in the same word; a look-alike does not.
for (const [url, ref] of [
  ["https://v2ex.com/t/1", "v2ex"], ["https://www.v2ex.com/t/1", "v2ex"],
  ["https://news.ycombinator.com/item?id=1", "hackernews"],
  ["https://www.reddit.com/r/ClaudeCode/", "reddit"], ["https://old.reddit.com/r/codex/", "reddit"],
  ["https://linux.do/t/topic/1", "linuxdo"],
  ["https://okjike.com/originalPosts/1", "jike"], ["https://m.okjike.com/originalPosts/1", "jike"], ["https://web.okjike.com/", "jike"],
  ["https://www.zhihu.com/question/1", "zhihu"], ["https://zhuanlan.zhihu.com/p/1", "zhihu"],
  ["https://juejin.cn/post/1", "juejin"],
  ["https://sspai.com/post/1", "sspai"],
  ["https://www.bilibili.com/video/BV1", "bilibili"], ["https://m.bilibili.com/video/BV1", "bilibili"],
  ["https://space.bilibili.com/1", "bilibili"], ["https://b23.tv/abc", "bilibili"],
  ["https://notlinux.do/", "other"], ["https://fakebilibili.com/", "other"], ["https://linux.do.example/", "other"],
]) cases.push([{ path: "/", referrer: url }, `{"page":"home","ref":"${ref}"}`]);
let fail = 0;
// A tap counts as what it is: the phone app, Share, or else a download; any other tap counts nothing.
class Tapped { constructor(dataset) { this.dataset = dataset ?? {}; this.hit = dataset; } closest() { return this.hit ? this : null; } }
for (const [dataset, want] of [[{ count: "app" }, "app"], [{ count: "share" }, "share"], [{}, "download"], [null, null]]) {
  const { sent, listeners } = run({ Element: Tapped });
  listeners.click({ target: new Tapped(dataset) });
  const got = sent[1]?.[1] ?? null;
  if (got !== (want && `{"page":"${want}","ref":"direct"}`)) { fail++; console.log("FAIL tap", dataset, got); }
}
for (const [input, want] of cases) {
  const { sent } = run(input);
  const got = sent[0]?.[1];
  if (got !== want || sent[0][0] !== "https://connect.mewla.ai/v1/visit") { fail++; console.log("FAIL", input, got); }
}
for (const input of [{ dnt: "1" }, { gpc: true }, { host: "localhost" }, { host: "daoleno.github.io" }]) {
  if (run(input).sent.length) { fail++; console.log("FAIL sent while off", input); }
}
if (fail) { console.log(`${fail} failed`); process.exit(1); }
console.log("all visit.js cases pass");
