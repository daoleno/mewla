// Screen's keyboard and clipboard, end to end: run.sh starts this inside its private network.
//   node check.mjs desktop|mac|phone
// The person's web app (a PC's browser, one that says it is a Mac, a touch phone with a hardware keyboard) opens an
// agent's screen, clicks it once and types, copies and pastes; what arrived is read in the agent's own page. The
// keyboard button is never touched.
import { spawn, spawnSync } from "node:child_process";
import { createRequire } from "node:module";
import { readFileSync, writeFileSync } from "node:fs";
const { chromium } = createRequire(process.env.PWCORE + "/package.json")("playwright-core");
const kind = process.argv[2]; const V = process.env.V; const OUT = process.env.OUT; const env = JSON.parse(readFileSync(`${V}/env.json`));
const worker = env.VS_WORKER; const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const cfg = JSON.parse(readFileSync(`${V}/mcp-${worker}.json`)); const srv = Object.entries(cfg.mcpServers).find(([n]) => n.includes("chrome"))[1];
const child = spawn(srv.command, srv.args ?? [], { env: { ...process.env, ...(srv.env ?? {}), MEWLA_WORKER_ID: worker }, stdio: ["pipe", "pipe", "ignore"] });
let buf = "", id = 0; const pend = new Map();
child.stdout.on("data", (d) => { buf += d; let i; while ((i = buf.indexOf("\n")) >= 0) { const line = buf.slice(0, i); buf = buf.slice(i + 1); try { const m = JSON.parse(line); pend.get(m.id)?.(m); } catch {} } });
const rpc = (method, params) => new Promise((r) => { const i = ++id; pend.set(i, r); child.stdin.write(JSON.stringify({ jsonrpc: "2.0", id: i, method, params }) + "\n"); });
await rpc("initialize", { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "proof", version: "1" } });
child.stdin.write(JSON.stringify({ jsonrpc: "2.0", method: "notifications/initialized" }) + "\n");
const tool = async (name, args) => { const r = await rpc("tools/call", { name, arguments: args }); return (r.result?.content ?? []).map((c) => c.text ?? "").join("\n") || JSON.stringify(r.error ?? r.result); };
console.log("agent:", (await tool("browser_navigate", { url: "http://127.0.0.1:8765/" })).slice(0, 160).replace(/\n/g, " "));
const remote = async (js) => { const t = await tool("browser_evaluate", { function: `() => JSON.stringify(${js})` }); const m = /"((?:[^"\\]|\\.)*)"/.exec(t); try { return JSON.parse(JSON.parse(m[0])); } catch { return "?? " + t.slice(0, 200); } };
const state = () => remote(`({ v: t.value, log: log.splice(0) })`);
const reset = (v = "") => remote(`(t.value=${JSON.stringify(v)}, log.length=0, 1)`);

const phone = kind === "phone";
// With a process of its own, the viewer's frame can miss the platform set below, and headless Chrome miscounts an
// emulated tap's click by the frame's offset.
const browser = await chromium.launch({ executablePath: "/usr/bin/google-chrome-stable", args: ["--disable-features=IsolateSandboxedIframes"] });
const context = await browser.newContext(phone ? { viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true, userAgent: "Mozilla/5.0 (Linux; Android 15; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36" } : { viewport: { width: 1280, height: 800 } });
const base = "http://127.0.0.1:9971";
await context.grantPermissions(["clipboard-read", "clipboard-write"], { origin: base });
if (kind === "mac") await context.addInitScript(() => Object.defineProperty(navigator, "platform", { get: () => "MacIntel" }));
const page = await context.newPage();
page.on("console", (m) => { if (m.type() === "error" || m.type() === "warning") console.log("console:", m.text().slice(0, 200)); });
page.on("pageerror", (e) => console.log("page error:", String(e).slice(0, 200)));
const web = spawnSync(env.VS_BIN, ["web", "-print", "-state-dir", env.VS_STATE], { env: { HOME: env.VS_HOME, PATH: "/usr/bin:/bin" } });
const link = /https?:\/\/\S+\/p\/\S+/.exec(String(web.stdout) + web.stderr)[0];
await page.goto(link);
await page.getByText("Pair and grant access").first().click({ timeout: 40000 });
await sleep(2500);
await page.goto(base + "/screen");
await page.locator('[data-testid="stage-stop"]').first().waitFor({ timeout: 30000 });
const view = page.locator('[data-testid="remote-view"]').first();
await view.waitFor();
let frame; for (let i = 0; i < 60 && !frame; i++) { for (const f of page.frames()) if (await f.locator(".mewla-screen").count().catch(() => 0)) frame = f; await sleep(250); }
for (let i = 0; i < 80; i++) { if ((await frame.evaluate(() => getComputedStyle(document.querySelector(".cover")).display)) === "none") break; await sleep(250); }
await sleep(2500);
console.log("keyboard button on screen:", await page.locator('[data-testid="stage-keyboard"]').count(), "| view:", JSON.stringify(await view.boundingBox()), "| agent page:", JSON.stringify(await remote("[innerWidth,innerHeight,devicePixelRatio]")));
await page.screenshot({ path: `${OUT}/${kind}-1.png` });
const box = await view.boundingBox();
const press = async (x, y, opts) => (phone ? page.touchscreen.tap(box.x + x, box.y + y) : page.mouse.click(box.x + x, box.y + y, opts));
const clip = (t) => page.evaluate((s) => navigator.clipboard.writeText(s), t);
const mine = () => page.evaluate(() => navigator.clipboard.readText());
const clipPic = (w, h) => page.evaluate(async ([w, h]) => { const c = document.createElement("canvas"); c.width = w; c.height = h; const g = c.getContext("2d"); const d = g.createImageData(w, h); for (let i = 0; i < d.data.length; i++) d.data[i] = i % 4 === 3 ? 255 : Math.random() * 255; g.putImageData(d, 0, 0); const b = await new Promise((r) => c.toBlob(r, "image/png")); await navigator.clipboard.write([new ClipboardItem({ "image/png": b })]); }, [w, h]);
const mod = kind === "mac" ? "Meta" : "Control";
const ok = []; const check = (name, good, got) => { ok.push(good); console.log(`${good ? "PASS" : "FAIL"} ${name.padEnd(44)} ${good ? "" : JSON.stringify(got)}`); };
const until = async (js, want, ms = 4000) => { let got; for (const end = Date.now() + ms; Date.now() < end; await sleep(120)) { got = await remote(js); if (JSON.stringify(got) === JSON.stringify(want)) return [true, got]; } return [false, got]; };
await press(100, 90); await sleep(500);
await reset();
await page.keyboard.type("Hello 1"); check("typing after one click", ...(await until("t.value", "Hello 1")));
await page.keyboard.press("Enter"); await page.keyboard.press("ArrowUp"); await page.keyboard.press("End"); await page.keyboard.type("!"); check("Enter, arrows, End", ...(await until("t.value", "Hello 1!\n")));
await page.keyboard.down("x"); await page.keyboard.down("x"); await page.keyboard.down("x"); await page.keyboard.up("x"); check("a held key repeats", ...(await until("t.value", "Hello 1!xxx\n")));
await reset("copy 我 out"); await page.keyboard.press(`${mod}+a`); await page.keyboard.press(`${mod}+c`); await sleep(900);
check(`${mod}+A, ${mod}+C lands in this clipboard`, (await mine()) === "copy 我 out", await mine());
await page.keyboard.press(`${mod}+x`); { const [g, v] = await until("t.value", ""); check(`${mod}+X cuts`, g, v); }
await page.keyboard.press(`${mod}+z`); check(`${mod}+Z undoes`, ...(await until("t.value", "copy 我 out")));
await reset(); await clip("你好 from here 👋"); await page.keyboard.press(`${mod}+v`); check(`${mod}+V pastes this clipboard`, ...(await until("t.value", "你好 from here 👋")));
await page.screenshot({ path: `${OUT}/${kind}-2-typed.png` });
await reset(); await page.keyboard.press("Escape"); await page.keyboard.press(kind === "mac" ? "Alt+ArrowLeft" : "Alt+Shift+K"); await sleep(300); { const s = await state(); check("Esc and Alt reach the page", s.log.includes("key Escape") && s.log.some((l) => l.startsWith("key Alt+")), s.log); }
if (kind === "mac") { await reset(); await press(100, 90); }
// On Android the picture's field takes no text (its keyboard would show itself): an input method is the keyboard button's.
if (phone) check("the phone's keyboard has nothing to write to", await frame.evaluate(() => document.activeElement.readOnly && document.activeElement.inputMode === "none"), 0);
else { const cdp = await context.newCDPSession(page); await reset(); await press(100, 90); await sleep(200);
  await cdp.send("Input.dispatchKeyEvent", { type: "rawKeyDown", key: "Process", code: "KeyN", windowsVirtualKeyCode: 229 });
  await cdp.send("Input.imeSetComposition", { text: "nihao", selectionStart: 5, selectionEnd: 5 }); await sleep(150); await cdp.send("Input.insertText", { text: "你好" });
  check("Chinese input method: only what it commits", ...(await until("t.value", "你好"))); }
await reset(); await clipPic(1400, 900);
await page.keyboard.press(`${mod}+v`); check("a picture (4 MB) pastes", ...(await until("log.filter((l) => l.startsWith('picture'))", ["picture image/png 1400x900"], 12000)));
const at = async (sel) => remote(`(() => { const r = document.querySelector(${JSON.stringify(sel)}).getBoundingClientRect(); return [r.x + r.width / 2, r.y + r.height / 2]; })()`);
const inner = await remote("innerWidth"); const k = box.width / inner;
{ const [x, y] = await at("#copytext"); await press(x * k, y * k); await sleep(1200); check("the page's own Copy button", (await mine()) === "CODE-远端-42", await mine()); }
await clip("before the picture");
{ const [x, y] = await at("#copypic"); await press(x * k, y * k); await sleep(1500); const got = await page.evaluate(async () => (await navigator.clipboard.read()).flatMap((i) => i.types)); check("a picture copied there lands here", got.includes("image/png"), [got, await remote("log")]); }
if (!phone) {
  await press(100, 90); await reset(); await clip("右键 paste"); await press(100, 90, { button: "right" }); await sleep(900); await page.screenshot({ path: `${OUT}/${kind}-2-menu.png` });
  await page.keyboard.press("p"); { const r = await until("t.value", "右键 paste", 2500); check("right click > Paste on the remote", ...r); if (!r[0]) await page.keyboard.press("Escape"); }
  await reset("menu copy"); await press(100, 90); await page.keyboard.press(`${mod}+a`); await press(60, 22, { button: "right" }); await sleep(700); await page.keyboard.press("c"); await sleep(900); check("right click > Copy on the remote", (await mine()) === "menu copy", await mine());
  await press(100, 90); await reset(); await page.locator('[data-testid="screen-options"]').first().click(); await sleep(500); await page.keyboard.press("Escape"); await sleep(500); await page.keyboard.type("back"); check("after a menu closes, no click", ...(await until("t.value", "back")));
  await reset(); await page.keyboard.down("Shift"); await page.evaluate(() => { const i = document.createElement("input"); i.id = "elsewhere"; document.body.append(i); i.focus(); }); await page.keyboard.up("Shift"); await sleep(300); await press(100, 90); await page.keyboard.type("a"); { const [g, v] = await until("t.value", "a"); check("a held Shift is let go with the focus", g, v); }
} else {
  await press(100, 90); await reset(); await clip("从手机贴"); const b = frame.locator(".paste");
  check("Paste is by the thumb, keyboard down", await b.isVisible(), 0);
  await page.screenshot({ path: `${OUT}/${kind}-2-paste.png` });
  await b.tap(); check("Paste button", ...(await until("t.value", "从手机贴")));
  await reset(); await clipPic(300, 200); await b.tap(); check("Paste button, a picture", ...(await until("log.filter((l) => l.startsWith('picture'))", ["picture image/png 300x200"], 9000)));
  await clipPic(1400, 900); await reset(); await b.tap(); check("Paste button, a 4 MB picture", ...(await until("log.filter((l) => l.startsWith('picture'))", ["picture image/png 1400x900"], 9000)));
  await reset("从手机贴"); await press(100, 90); await page.keyboard.press("Control+End");
  await page.keyboard.type("+k"); check("a hardware keyboard after the button", ...(await until("t.value", "从手机贴+k")));
}
await page.screenshot({ path: `${OUT}/${kind}-3.png` });
console.log(`${ok.filter(Boolean).length}/${ok.length} pass`);
await browser.close(); child.kill(); process.exit(ok.every(Boolean) ? 0 : 1);
