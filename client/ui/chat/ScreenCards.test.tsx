import { describe, expect, open, test, type StubResponse } from "nsh/test";
import { expoTokenService, paired, phoneHost } from "../testing/fixtures";

// Owner 12-30: 「我们操作 Computer，操作浏览器，能做到像 muse 这么丝滑得 uiux 吗」. An agent's screen is a card in the turn it works
// in: what it does now and the picture, moving; one press grows it into the full view, and closing is back in the chat.
const APP = "../screenfloat/testing/FloatViewerApp.tsx";
const BASE = "http://127.0.0.1:1";
const VIEWER = "ws://127.0.0.1:1/display/viewer";
const WEBP = "UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoBAAEAAoBCJaQAA3AA/vj0QAA=";
const json = (body: unknown): StubResponse => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
const picture = (seq: number, width = 390, height = 760) => json({ seq, at: Date.now(), width, height, webp: WEBP, edge: "#fafafa" });
/** The full view's shape on this phone (screenview/room.ts), which the page is laid out in while its card shows. */
const FIT = "390x776%401";
const linux = { supported: false, platform: "linux", name: "Desk", ready: false, video: "webrtc" };
const sockets = { "app.socketOpened": () => null, "app.socketClosed": () => null, "app.socketSent": () => null };
const ago = (seconds: number) => Date.now() - seconds * 1000;
const iso = (ms: number) => new Date(ms).toISOString();

const host_worker = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: 1_762_840_800_000, process_id: 4242 };
const said = (id: string, seq: number, ms: number, role: "user" | "assistant", body: string) => ({ id, seq, timestamp: iso(ms), kind: `${role}_message`, role, body });
const worker = { id: "%1", name: "Reader", status: "running", cwd: "/home/me", command: "claude", provider: "claude", delegated: true };
const live = { id: "%1", width: 390, height: 760, apps: 1, browser: 1, idle_s: 1, page: "en.wikipedia.org", work: "w1", step: { do: "scroll" } };

type Shape = { standby?: boolean; displays?: unknown[] | (() => unknown[]); kept?: unknown[]; pictures?: boolean; reply?: string; before?: string; after?: string; title?: string; platform?: "android" | "ios"; width?: number; height?: number; /** The Worker's turn is over. */ ended?: boolean; /** The daemon only knows its turn was handed to it. */ unsure?: boolean; /** Its page has nothing on it. */ nothing?: boolean; /** What the computer gives of the page as it was last. */ last?: StubResponse };
async function brainWith(shape: Shape = {}) {
  const events = [
    ...(shape.before ? [said("a0", 0, ago(3_600), "assistant", shape.before)] : []),
    said("u1", 1, ago(30), "user", "Read about wolves"), said("a1", 2, ago(28), "assistant", shape.reply ?? "[Wolves](mewla://brain/work/w1)\n\nReading it now."),
    ...(shape.after ? [said("a2", 3, ago(5), "assistant", shape.after)] : []),
  ];
  const app = await open(APP, {
    platform: shape.platform ?? "android", width: shape.width ?? 390, height: shape.height ?? 844, storage: paired,
    host: ((fixture) => ({ ...fixture, params: { ...fixture.params, recordViewer: shape.standby, mockDrain: shape.standby } }))(phoneHost({
      brain: { chat_thread_id: "t-now", host_worker, current_work: [{ work_id: "w1", revision: 1, title: shape.title ?? "Read about wolves", status: "running", progress_mode: "owned", unread_result: false, updated_at: iso(ago(20)) }] },
      conversations: { "brain-host": events, "%1": [] }, worker_sessions: [{ ...worker, status: shape.ended ? "done" : shape.unsure ? "unknown" : worker.status }],
    }, { ...sockets, "app.viewerSent": () => null })),
    network: {
      ...expoTokenService,
      [`GET ${BASE}/display`]: () => json({ displays: typeof shape.displays === "function" ? shape.displays() : shape.displays ?? [live], available: true, video: "webrtc", standby: shape.standby, pictures: shape.pictures ?? true, kept: shape.kept ?? [{ id: "%1", work: "w1", first: ago(20), last: ago(2), starts: [ago(20)] }] }),
      [`GET ${BASE}/screen?video=webrtc`]: json(linux),
      [`GET ${BASE}/display/picture?worker=%251&fit=${FIT}&live=0`]: shape.last ?? picture(0),
      [`GET ${BASE}/display/picture?worker=%251&live=0`]: shape.last ?? picture(0),
      [`GET ${BASE}/display/picture?worker=%251&fit=820x1112%401&live=0`]: shape.last ?? picture(0), // an iPad upright
      [`GET ${BASE}/display/picture?worker=%251&fit=${FIT}`]: shape.nothing ? { status: 204, body: "" } : picture(1),
      [`GET ${BASE}/display/picture?worker=%251&after=1&fit=${FIT}`]: picture(2),
      [`GET ${BASE}/display/picture?worker=%251&after=2&fit=${FIT}`]: { status: 204, body: "" },
    },
  });
  await app.waitFor("id:composer", { timeout: 10_000 });
  return app;
}
const viewers = (app: Awaited<ReturnType<typeof brainWith>>, name: "app.socketOpened" | "app.socketClosed") => app.host.posts().filter((p) => p.name === name && (p.data as { url: string }).url.startsWith(VIEWER)).length;

const preparations = (app: Awaited<ReturnType<typeof brainWith>>, name = "app.socketOpened") =>
  app.host.posts().filter((p) => p.name === name && (p.data as { url: string }).url.startsWith(BASE.replace("http", "ws") + "/display/standby")).length;

describe("a visible live card reserves one peer", () => {
  for (const platform of ["ios", "android"] as const) {
    test(platform + " reveals the peer only after a press and reuses it on immediate reopen", async () => {
      const app = await brainWith({ standby: true, platform });
      const sent = (type: string) => app.host.posts().filter((p) => p.name === "app.socketSent" && (p.data as { message: { type: string } }).message.type === type).length;
      await app.waitFor("id:agent-screen", { timeout: 10_000 });
      await app.waitUntil(() => preparations(app) === 1);
      expect(app.shows("id:agent-view")).toBe(false);
      expect(viewers(app, "app.socketOpened")).toBe(0);
      await app.host.send("app.viewer", { type: "size", width: 390, height: 776, dpr: 1 });
      expect(sent("fit") + sent("reveal")).toBe(0);
      await app.press("id:agent-screen");
      await app.waitUntil(() => sent("reveal") === 1);
      await app.waitUntil(() => sent("fit") === 1);
      await app.host.send("app.viewer", { type: "connected", width: 390, height: 776 });
      await app.host.send("app.socketPush", { message: { type: "reflow", on: true } });
      await app.waitFor("id:agent-view-back");
      await app.press("id:agent-view-back");
      await app.waitUntil(() => !app.shows("id:agent-view"));
      await app.waitUntil(() => sent("park") === 1);
      await app.host.send("app.socketPush", { message: { type: "parked", written: 4 } });
      await app.host.send("app.viewer", { type: "parked", attempt: 2, presented: 4, through: 0 });
      await app.press("id:agent-screen");
      await app.waitUntil(() => sent("reveal") === 2);
      expect(preparations(app)).toBe(1);
      expect(viewers(app, "app.socketOpened")).toBe(0);
    }, 25_000);
  }
  test("an early return without a drained view takes a fresh connection", async () => {
    const app = await brainWith({ standby: true });
    await app.waitUntil(() => preparations(app) === 1, { timeout: 10_000 });
    await app.press("id:agent-screen");
    await app.waitFor("id:agent-view-back");
    await app.host.send("app.viewer", { type: "connected", width: 390, height: 776 });
    await app.press("id:agent-view-back");
    await app.waitUntil(() => !app.shows("id:agent-view"));
    await app.press("id:agent-screen");
    await app.waitUntil(() => viewers(app, "app.socketOpened") === 1);
    expect(preparations(app, "app.socketClosed")).toBe(1);
  }, 25_000);
  test("a network change and background discard the idle reservation", async () => {
    const app = await brainWith({ standby: true });
    await app.waitUntil(() => preparations(app) === 1, { timeout: 10_000 });
    await app.host.send("link.network", { online: false });
    await app.waitUntil(() => preparations(app, "app.socketClosed") === 1);
    await app.wait(380);
    expect(preparations(app)).toBe(1);
    await app.host.send("link.network", { online: true });
    await app.waitUntil(() => preparations(app) === 2);
    await app.waitUntil(() => preparations(app, "app.socketClosed") >= 1);
    await app.setLifecycle("background");
    await app.waitUntil(() => preparations(app, "app.socketClosed") === preparations(app));
    expect(viewers(app, "app.socketOpened")).toBe(0);
  }, 25_000);
});

describe("an agent's screen in Brain's chat", () => {
  test("stands under its Work's header: the picture and what it does now; it does not float over the chat as well", async () => {
    const app = await brainWith();
    await app.waitFor("id:agent-screen", { timeout: 10_000 });
    expect(app.count("id:agent-screen")).toBe(1);
    await app.waitFor("text:/Scrolling en\\.wikipedia\\.org/", { timeout: 5_000 });
    // It asks for the next picture after the one it has.
    await app.waitUntil(() => app.requests().some((r) => r.url.includes("/display/picture?worker=%251&after=2")), { timeout: 10_000 });
    expect(app.shows("id:screen-float")).toBe(false);
  }, 25_000);

  test("the computer is told this phone's view once, for the pages nobody watches", async () => {
    const app = await brainWith({ displays: [], kept: [] });
    const told = () => app.requests().filter((r) => r.method === "POST" && r.url === `${BASE}/display`);
    await app.waitUntil(() => told().length === 1, { timeout: 10_000 });
    await app.wait(500);
    expect(told().length).toBe(1);
  }, 25_000);

  // 12-31, on the lane phone: the page went from a phone's shape to the size its agent pinned, and the last picture stuck out below.
  test("a picture covers the one before it, whatever their shapes", async () => {
    const app = await brainWith();
    await app.waitFor("id:agent-screen-2", { timeout: 10_000 });
    const box = app.layout("id:agent-screen")!;
    for (const layer of ["id:agent-screen-1", "id:agent-screen-2"]) expect(Math.abs(app.layout(layer)!.height - box.height)).toBeLessThan(3);
  }, 25_000);

  test("a reply that names no Work has the card where its Worker began", async () => {
    const app = await brainWith({ reply: "On it." });
    await app.waitFor("id:agent-screen", { timeout: 10_000 });
    expect(app.count("id:agent-screen")).toBe(1);
    expect(app.shows("id:screen-float")).toBe(false);
  }, 25_000);

  test("a Chinese task's step is said in Chinese", async () => {
    const app = await brainWith({ title: "查一下狼的资料" });
    await app.waitFor("text:/往下看 en\\.wikipedia\\.org/", { timeout: 10_000 });
  }, 25_000);

  test("one press opens the full view with the card's picture standing until the live one is there; Close is back in the chat", async () => {
    const app = await brainWith();
    await app.waitFor("id:agent-screen", { timeout: 10_000 });
    await app.waitUntil(() => app.requests().some((r) => r.url.includes("/display/picture")), { timeout: 5_000 });
    await app.press("id:agent-screen");
    await app.waitFor("id:agent-view-still", { timeout: 5_000 });
    expect(app.shows("id:agent-view-title")).toBe(true);
    await app.waitUntil(() => viewers(app, "app.socketOpened") === 1, { timeout: 10_000 });
    // First video can precede the layout. A separate time measures when the still gives way.
    const seen = () => app.host.posts().filter(p => p.name === "app.socketSent")
      .map(p => (p.data as { message: { first_ms?: number; reveal_ms?: number; before_ms?: number } }).message);
    await app.host.send("app.viewer", { type: "connected", width: 390, height: 760 });
    await app.waitUntil(() => seen().some(m => !!m.first_ms));
    expect(seen().some(m => !!m.reveal_ms)).toBe(false);
    await app.host.send("app.socketPush", { message: { type: "reflow", on: true, host: "example.test" } });
    await app.waitUntil(() => seen().some(m => !!m.reveal_ms && !!m.before_ms));
    // The view covers the chat, which stays as it is under it.
    expect(app.shows("id:composer")).toBe(true);
    await app.press("id:agent-view-back");
    await app.waitUntil(() => !app.shows("id:agent-view"), { timeout: 5_000 });
    await app.waitUntil(() => viewers(app, "app.socketClosed") === 1, { timeout: 5_000 });
    // The page keeps the phone's shape a while: the next opening finds it laid out.
    expect(app.host.posts().some((p) => p.name === "app.socketSent" && (p.data as { message: { type?: string } }).message.type === "away")).toBe(true);
    expect(app.shows("id:agent-screen")).toBe(true);
  }, 25_000);

  // 12-30, through a relay with no way for the video: the view stood 13 s on the card's picture as if it were live.
  test("with no live picture after a while the view says so, and its picture still keeps up with the page", async () => {
    const app = await brainWith();
    await app.waitFor("id:agent-screen", { timeout: 10_000 });
    await app.press("id:agent-screen");
    await app.waitFor("id:agent-view-still", { timeout: 5_000 });
    await app.wait(1_000);
    expect(app.shows("id:agent-view-wait")).toBe(false);
    const asked = () => app.requests().filter((r) => r.url.includes("/display/picture")).length;
    const before = asked();
    await app.waitFor("id:agent-view-wait", { timeout: 5_000 });
    await app.waitFor("text:Connecting", { timeout: 2_000 });
    await app.waitUntil(() => app.shows("id:agent-view-newer"), { timeout: 5_000 });
    expect(asked()).toBeGreaterThan(before);
    await app.press("id:agent-view-back");
    await app.waitUntil(() => !app.shows("id:agent-view"), { timeout: 5_000 });
  }, 25_000);

  // 12-30: the agent finished while the person looked on, and the view was "Nothing on screen", white on the page's white.
  test("an agent that finishes while its view is open leaves its last picture there, done; another's screen does not take its place", async () => {
    const other = { ...live, id: "%2", work: "w2" };
    let displays: unknown[] = [live, other];
    const app = await brainWith({ displays: () => displays });
    await app.waitFor("id:agent-screen", { timeout: 10_000 });
    await app.press("id:agent-screen");
    await app.waitFor("id:agent-view-still", { timeout: 5_000 });
    displays = [other];
    await app.waitFor("id:agent-view-last", { timeout: 10_000 });
    expect(app.texts()).toContain("Done");
    expect(app.shows("id:agent-view-live")).toBe(false);
    await app.waitUntil(() => app.requests().some((r) => r.url.endsWith("&live=0")), { timeout: 5_000 });
    await app.press("id:agent-view-back");
    await app.waitUntil(() => !app.shows("id:agent-view"), { timeout: 5_000 });
  }, 25_000);

  test("its header pulled down closes it; pulled a little, it stays", async () => {
    const app = await brainWith();
    await app.waitFor("id:agent-screen", { timeout: 10_000 });
    await app.press("id:agent-screen");
    await app.waitFor("id:agent-view-title", { timeout: 5_000 });
    await app.drag("id:agent-view-title", { x: 0, y: 16 });
    await app.wait(500);
    expect(app.shows("id:agent-view")).toBe(true);
    await app.drag("id:agent-view-title", { x: 0, y: 300 });
    await app.waitUntil(() => !app.shows("id:agent-view"), { timeout: 5_000 });
    expect(app.shows("id:composer")).toBe(true);
  }, 25_000);

  test("Android's Back closes the view, not the chat", async () => {
    const app = await brainWith();
    await app.waitFor("id:agent-screen", { timeout: 10_000 });
    await app.press("id:agent-screen");
    await app.waitFor("id:agent-view", { timeout: 5_000 });
    await app.back();
    await app.waitUntil(() => !app.shows("id:agent-view"), { timeout: 5_000 });
    expect(app.shows("id:composer")).toBe(true);
  }, 25_000);

  // 12-31, the owner's phone: 「这个 screen 都完结了，没有办法再给它展示一下这样一个空白的东西了吧？」
  test("done, the card is its line again, and one press opens the last picture: no live view is asked for", async () => {
    const app = await brainWith({ displays: [], ended: true });
    await app.waitFor("id:agent-screen-open", { timeout: 10_000 });
    expect(app.shows("id:agent-screen")).toBe(false);
    expect(app.shows("id:work-header")).toBe(true);
    expect(app.texts().some((t) => /Scrolling/.test(t))).toBe(false);
    await app.press("id:agent-screen-open");
    await app.waitFor("id:agent-view-last", { timeout: 5_000 });
    expect(app.texts()).toContain("Done");
    expect(viewers(app, "app.socketOpened")).toBe(0);
    // Laid out for the phone, it stands as the page did: as wide as the phone.
    expect(app.shows("id:agent-view-framed")).toBe(false);
    await app.press("id:agent-view-back");
    await app.waitUntil(() => !app.shows("id:agent-view"), { timeout: 5_000 });
  }, 25_000);

  // 12-31, the owner's phone: 「从这个界面来看，你并没有做自适应呢」. A desktop's whole window stood as the page, across an empty view.
  test("a last picture that can only be a desktop's is a picture in a frame, not the page", async () => {
    const app = await brainWith({ displays: [], ended: true, last: picture(0, 720, 402) });
    await app.waitFor("id:agent-screen-open", { timeout: 10_000 });
    await app.press("id:agent-screen-open");
    await app.waitFor("id:agent-view-framed", { timeout: 5_000 });
    await app.waitUntil(() => (app.layout("id:agent-view-framed")?.width ?? 0) > 0, { timeout: 5_000 });
    const frame = app.layout("id:agent-view-framed")!;
    expect(frame.x).toBe(16);
    expect(frame.width).toBe(390 - 32);
    expect(Math.abs(frame.height - (frame.width * 402) / 720)).toBeLessThan(2);
  }, 25_000);

  test("on an iPad a desktop's last picture is whole, in its frame, as large as it fits", async () => {
    for (const [width, height] of [[820, 1180], [1180, 820]] as const) {
      const app = await brainWith({ platform: "ios", width, height, displays: [], ended: true, last: picture(0, 720, 402) });
      await app.waitFor("id:agent-screen-open", { timeout: 10_000 });
      await app.press("id:agent-screen-open");
      await app.waitFor("id:agent-view-last", { timeout: 5_000 });
      await app.waitUntil(() => (app.layout("id:agent-view-last")?.width ?? 0) > 300, { timeout: 5_000 });
      const view = app.layout("id:agent-view")!;
      const shown = app.layout("id:agent-view-last")!;
      expect(shown.x).toBeGreaterThanOrEqual(view.x);
      expect(shown.x + shown.width).toBeLessThanOrEqual(width);
      expect(shown.y + shown.height).toBeLessThanOrEqual(height);
    }
  }, 40_000);

  test("on an iPhone it is the same: the last picture as wide as the phone, a desktop's in a frame", async () => {
    for (const [w, h, framed] of [[720, 1433, false], [720, 402, true]] as const) {
      const app = await brainWith({ platform: "ios", displays: [], ended: true, last: picture(0, w, h) });
      await app.waitFor("id:agent-screen-open", { timeout: 10_000 });
      await app.press("id:agent-screen-open");
      await app.waitFor("id:agent-view-last", { timeout: 5_000 });
      expect(app.shows("id:agent-view-framed")).toBe(framed);
    }
  }, 40_000);

  test("done with its page still open, one press opens the page itself, live and laid out for this phone", async () => {
    const app = await brainWith({ displays: [{ ...live, idle_s: 400, blank: false }], ended: true });
    await app.waitFor("id:agent-screen-open", { timeout: 10_000 });
    expect(app.shows("id:agent-screen")).toBe(false);
    await app.press("id:agent-screen-open");
    await app.waitUntil(() => viewers(app, "app.socketOpened") === 1, { timeout: 10_000 });
    await app.waitFor("id:agent-view-live", { timeout: 5_000 });
    expect(app.shows("id:agent-view-last")).toBe(false);
    await app.host.send("app.viewer", { type: "connected", width: 390, height: 760 });
    await app.host.send("app.socketPush", { message: { type: "reflow", on: true, host: "en.wikipedia.org" } });
    await app.waitFor("text:en.wikipedia.org", { timeout: 5_000 });
  }, 25_000);

  test("its picture goes from the chat as the agent ends, its window still there on an empty page", async () => {
    let displays: unknown[] = [live];
    const app = await brainWith({ displays: () => displays });
    await app.waitFor("id:agent-screen", { timeout: 10_000 });
    expect(app.shows("id:agent-screen-open")).toBe(false);
    displays = [{ ...live, idle_s: 200, blank: true }];
    await app.waitUntil(() => !app.shows("id:agent-screen"), { timeout: 10_000 });
    expect(app.shows("id:work-header")).toBe(true);
    await app.press("id:agent-screen-open");
    // What was last seen is there at once, and not the empty page.
    await app.waitFor("id:agent-view-last", { timeout: 5_000 });
    expect(viewers(app, "app.socketOpened")).toBe(0);
  }, 25_000);

  test("a page left for the person stays after its agent ended", async () => {
    const app = await brainWith({ displays: [{ ...live, left: true, idle_s: 600 }], ended: true });
    await app.waitFor("id:agent-screen", { timeout: 10_000 });
    expect(app.shows("id:agent-screen-open")).toBe(false);
  }, 25_000);

  // 12-31: one agent in four had its turn "unknown" to the daemon until it ended, and its card had no picture at all.
  test("an agent the daemon is not sure of has its picture while it uses its screen", async () => {
    const app = await brainWith({ unsure: true });
    await app.waitFor("id:agent-screen", { timeout: 10_000 });
    await app.waitFor("text:/Scrolling en\\.wikipedia\\.org/", { timeout: 5_000 });
  }, 25_000);

  test("live with nothing to show yet, the card is its line alone", async () => {
    const app = await brainWith({ nothing: true, kept: [] });
    await app.waitFor("text:/Scrolling en\\.wikipedia\\.org/", { timeout: 10_000 });
    await app.waitUntil(() => app.requests().some((r) => r.url.includes("/display/picture")), { timeout: 5_000 });
    await app.wait(500);
    expect(app.shows("id:agent-screen")).toBe(false);
    expect(app.shows("id:work-header")).toBe(true);
  }, 25_000);

  test("a Work's screen is in the chat once, at the newest reply about it", async () => {
    const app = await brainWith({ kept: [{ id: "%1", work: "w1", first: ago(3_000), last: ago(2), starts: [ago(3_000), ago(1_500), ago(20)] }], before: "[Wolves](mewla://brain/work/w1)\n\nStarted.", after: "The release is out." });
    await app.waitFor("id:agent-screen", { timeout: 10_000 });
    expect(app.count("id:agent-screen")).toBe(1);
    expect(app.count("id:work-header")).toBe(2);
    const y = (what: string) => app.layout(what)!.y;
    expect(y("id:agent-screen")).toBeGreaterThan(y("text:Started."));
    expect(y("id:agent-screen")).toBeLessThan(y("text:Reading it now."));
  }, 25_000);

  test("a computer that gives no pictures keeps the floating window", async () => {
    const app = await brainWith({ pictures: false, kept: [] });
    await app.waitFor("id:screen-float", { timeout: 10_000 });
    expect(app.shows("id:agent-screen")).toBe(false);
  }, 25_000);
});

describe("an agent's screen in its own Session", () => {
  const call = (id: string, seq: number, ms: number) => ({ id, seq, timestamp: iso(ms), kind: "tool", tool_name: "mcp__mewla_chrome__browser_navigate", status: "done", tool: { kind: "tool", status: "done", duration_ms: 400, name: "mcp__mewla_chrome__browser_navigate" } });

  test("one card in the turn that used it, after the last call that did, and no floating window over it", async () => {
    const app = await open(APP, {
      platform: "android", width: 390, height: 844, storage: paired,
      host: phoneHost({ brain: { chat_thread_id: "t-now", host_worker }, worker_sessions: [worker], conversations: { "%1": [
        said("u1", 1, ago(30), "user", "Read about wolves"), call("c1", 2, ago(20)), said("a1", 3, ago(15), "assistant", "The page is open."), call("c2", 4, ago(10)), said("a2", 5, ago(5), "assistant", "Reading its second half."),
      ] } }, sockets),
      network: {
        ...expoTokenService,
        [`GET ${BASE}/display`]: json({ displays: [live], available: true, video: "webrtc", pictures: true, kept: [] }),
        [`GET ${BASE}/screen?video=webrtc`]: json(linux),
        [`GET ${BASE}/display/picture?worker=%251&fit=${FIT}`]: picture(1),
        [`GET ${BASE}/display/picture?worker=%251&after=1&fit=${FIT}`]: { status: 204, body: "" },
      },
    });
    await app.waitFor("id:composer", { timeout: 10_000 });
    await app.host.send("links.open", { url: "mewla://sessions/%251" });
    await app.waitFor("text:Reading its second half.", { timeout: 10_000 });
    await app.waitFor("id:agent-screen", { timeout: 10_000 });
    expect(app.count("id:agent-screen")).toBe(1);
    await app.waitUntil(() => !app.shows("id:screen-float"), { timeout: 5_000 });
  }, 25_000);

  test("done, the Session has a line to its last picture", async () => {
    const app = await open(APP, {
      platform: "android", width: 390, height: 844, storage: paired,
      host: phoneHost({ brain: { chat_thread_id: "t-now", host_worker }, worker_sessions: [{ ...worker, status: "done" }], conversations: { "%1": [
        said("u1", 1, ago(30), "user", "Read about wolves"), call("c1", 2, ago(20)), said("a1", 3, ago(15), "assistant", "Read it."),
      ] } }, sockets),
      network: {
        ...expoTokenService,
        [`GET ${BASE}/display`]: json({ displays: [{ ...live, blank: true }], available: true, video: "webrtc", pictures: true, kept: [{ id: "%1", first: ago(20), last: ago(16), starts: [ago(20)] }] }),
        [`GET ${BASE}/screen?video=webrtc`]: json(linux),
        [`GET ${BASE}/display/picture?worker=%251&fit=${FIT}&live=0`]: picture(0),
      },
    });
    await app.waitFor("id:composer", { timeout: 10_000 });
    await app.host.send("links.open", { url: "mewla://sessions/%251" });
    await app.waitFor("id:session-screen-line", { timeout: 10_000 });
    expect(app.shows("id:agent-screen")).toBe(false);
    await app.press("id:session-screen-line");
    await app.waitFor("id:agent-view-last", { timeout: 5_000 });
  }, 25_000);

  test("a Session without a chat (its terminal) keeps the floating window", async () => {
    const shell = { ...worker, id: "%1", command: "zsh", provider: undefined, delegated: false };
    const app = await open(APP, {
      platform: "android", width: 390, height: 844, storage: paired,
      host: phoneHost({ brain: { chat_thread_id: "t-now", host_worker }, worker_sessions: [shell], conversations: {} }, sockets),
      network: {
        ...expoTokenService,
        [`GET ${BASE}/display`]: json({ displays: [{ ...live, work: undefined }], available: true, video: "webrtc", pictures: true, kept: [] }),
        [`GET ${BASE}/screen?video=webrtc`]: json(linux),
      },
    });
    await app.waitFor("id:composer", { timeout: 10_000 });
    await app.host.send("links.open", { url: "mewla://sessions/%251" });
    await app.waitFor("Reader", { timeout: 10_000 });
    await app.waitFor("id:screen-float", { timeout: 10_000 });
  }, 25_000);
});
