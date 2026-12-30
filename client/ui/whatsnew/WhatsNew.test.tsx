import { describe, expect, open, test } from "nsh/test";
import { expoTokenService, framesOf, paired, phoneHost } from "../testing/fixtures";
import manifest from "../nsh.json";
import notes from "./notes.json";
import { knowsScene } from "./scenes";

/**
 * What's New (Brain's SPEC 11-16): after an update, the first quiet moment on Brain home shows the sheet once; every
 * update leaves a line in Brain's chat. The fake computer keeps the record as the daemon does (daemon/whatsnew). This
 * app is at the release's version (nsh.json, APP_VERSION), which release preparation moves, and the bundled notes grow
 * with every release: so the tests bring their own releases (NEWS), newer than any real one, from the computer, and
 * count from past every bundled release (BASELINE), so no bundled note and no release number is in them.
 */

const APP = "../FakeDaemonApp.tsx";
/** The app's own version: release preparation moves it, so no test names it. */
const APP_VERSION: string = manifest.version;
const later = (a: string, b: string) => {
  const [x, y] = [a, b].map((v) => v.split(".").map(Number));
  for (let i = 0; i < 3; i++) if (x[i] !== y[i]) return x[i] > y[i] ? a : b;
  return a;
};
/**
 * Past every bundled release: the app's version, or the next release's notes when they are in before its version is
 * (a feature lands with its What's New before release preparation moves the version).
 */
const BASELINE: string = (notes as { releases: { version: string }[] }).releases.reduce((top, r) => later(top, r.version), APP_VERSION);
const json = (body: unknown) => ({ status: 200, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
const DAEMON_UPDATE = "GET http://127.0.0.1:1/daemon-update";
const host = { id: "brain-host", name: "Brain", cwd: "/home/me", command: "claude", started_at: "2026-11-16T07:00:00.000Z" };
const brain = { chat_thread_id: "t-now", host_worker: host };
const at = (minute: number) => Date.UTC(2026, 10, 16, 7, minute);
const say = (i: number, body: string, minute: number) => ({ id: `m${i}`, seq: i, kind: i % 2 ? "assistant_message" : "user_message", role: i % 2 ? "assistant" : "user", timestamp: new Date(at(minute)).toISOString(), body });
/** This device already ran this app: no fresh install, and no update of its own. */
const ranBefore = { "mewla:whats_new": JSON.stringify({ app: APP_VERSION }) };

const page = (id: string, title: string, scene: string, target: string) =>
  ({ id, title, line: `${title}.`, media: { scene }, try: { kind: "open", target } });
/** Three releases the person missed, newest first: 3, 1 and 3 highlights. */
const TOP = "99.9.0";
const NEWS = {
  releases: [
    {
      version: TOP, date: "2026-11-20", fixes: [],
      highlights: [
        page("t-diagrams", "Diagrams in Chat", "chat-diagram", "brain"),
        page("t-network", "Back after a network switch", "network-hop", "computer"),
        page("t-update-line", "Updates told in Chat", "update-line", "brain"),
      ],
    },
    { version: "99.8.0", date: "2026-11-19", fixes: [], highlights: [page("t-browser", "Pages survive updates", "browser-survives", "screen")] },
    {
      version: "99.7.0", date: "2026-11-18", fixes: [],
      highlights: [
        page("t-questions", "Questions in Chat", "chat-card", "new-session"),
        page("t-restarts", "Updates restart", "update-restart", "computer"),
        page("t-worker-page", "A Worker's page waits", "agent-windows", "screen"),
      ],
    },
  ],
};
/** The record of a computer at TOP whose person last saw `baseline` (by default this app's version: all three are news). */
const news = (baseline = BASELINE, seen?: string[]): Kept => ({ baseline, releases: NEWS, ...(seen ? { seen } : {}) });
/** Only TOP's three highlights are news. */
const NEWEST_ONLY = "99.8.0";

type Kept = { baseline: string; seen?: string[]; updates?: { version: string; at: number }[]; replay?: boolean; releases?: unknown };

function setup(options: { record?: Kept; computer?: string; storage?: { [key: string]: string }; platform?: "android" | "ios" | "web"; paired?: boolean; conversation?: unknown[]; width?: number; height?: number } = {}) {
  const daemon = {
    brain,
    conversations: { "brain-host": options.conversation ?? [say(0, "Morning", 1), say(1, "Morning! All quiet.", 2)] },
    ...(options.record ? { whats_new: options.record } : {}),
  };
  return {
    platform: options.platform ?? ("android" as const),
    ...(options.width ? { width: options.width, height: options.height } : {}),
    // A manual clock: the quiet moment and the waits after it pass at once.
    clock: {},
    storage: { ...(options.paired === false ? {} : paired), ...ranBefore, ...options.storage },
    network: { ...expoTokenService, [DAEMON_UPDATE]: json({ version: options.computer ?? APP_VERSION, supported: true }) },
    host: phoneHost(daemon),
  };
}

describe("What's New: when it shows", () => {
  test("after an update a quiet Brain home shows one sheet, newest first, at most three pages, and only once", async () => {
    const app = await open(APP, setup({ record: news(), computer: TOP }));
    await app.waitFor("id:whats-new-page-0", { timeout: 15_000 });
    await app.wait(700); // the sheet slides in from below the screen
    // Three releases were missed: each one's headline, newest first.
    expect(app.shows("text:Diagrams in Chat")).toBe(true);
    expect(app.count("id:whats-new-dot-2")).toBe(1);
    expect(app.shows("id:whats-new-dot-3")).toBe(false);
    expect(app.shows(`text:Mewla ${TOP}`)).toBe(true);
    // Shown is seen, on the computer: the phone and the web share it.
    await app.waitUntil(() => framesOf(app.host.posts(), "whats_new_seen").length === 1);
    // The sheet settles the three releases: the highlights it had no room for are not offered after it.
    const settled = framesOf(app.host.posts(), "whats_new_seen")[0].ids as string[];
    expect(settled.slice(0, 3)).toEqual(["t-diagrams", "t-browser", "t-questions"]);
    expect(settled.length).toBe(7);
    // The last page has Done; it closes and does not come back.
    await app.press("id:whats-new-dot-2");
    await app.waitFor("id:whats-new-done");
    await app.press("id:whats-new-done");
    await app.waitUntil(() => !app.shows("id:whats-new"));
    await app.wait(2_500);
    expect(app.shows("id:whats-new")).toBe(false);
  }, 40_000);

  test("a release with fixes only shows no sheet, only its line in Brain's chat, which lists the fixes", async () => {
    const release = { version: TOP, date: "2026-11-20", highlights: [], fixes: ["Sessions open faster."] };
    // The baseline is this app's version, past every bundled release, so only this one is news.
    const record: Kept = { baseline: BASELINE, updates: [{ version: TOP, at: at(3) }], releases: { releases: [release] } };
    const app = await open(APP, setup({ record, computer: TOP }));
    await app.waitFor("id:update-line", { timeout: 15_000 });
    expect(app.shows(`text:Updated to ${TOP} ·`)).toBe(true);
    await app.wait(2_500);
    expect(app.shows("id:whats-new")).toBe(false);
    await app.press("id:update-line");
    await app.waitFor("id:whats-new-fixes");
    expect(app.shows("text:Sessions open faster.")).toBe(true);
  }, 40_000);

  test("a version released without notes leaves only \"Updated to\": no What's new that opens nothing, or older notes", async () => {
    const record: Kept = { baseline: BASELINE, updates: [{ version: TOP, at: at(3) }], releases: { releases: [] } };
    const app = await open(APP, setup({ record, computer: TOP }));
    await app.waitFor("id:update-line", { timeout: 15_000 });
    expect(app.shows(`text:Updated to ${TOP}`)).toBe(true);
    expect(app.shows("text:What's new")).toBe(false);
    // Nothing to open: the line is not a button.
    const pressed = await app.press("id:update-line").then(() => true, () => false);
    expect(pressed).toBe(false);
    expect(app.shows("id:whats-new")).toBe(false);
  }, 40_000);

  test("opened from a link, it waits: the person came for that; back on Brain on their own, it shows", async () => {
    const app = await open(APP, setup({ record: news(NEWEST_ONLY), computer: TOP }));
    await app.waitFor("id:composer", { timeout: 15_000 });
    await app.host.send("links.open", { url: "mewla://calendar?serverId=s1" });
    await app.wait(3_000);
    expect(app.shows("id:whats-new")).toBe(false);
    await app.press("id:page-back");
    await app.waitFor("id:whats-new-page-0", { timeout: 10_000 });
  }, 40_000);

  test("seen on another device (the web) is not shown here", async () => {
    const seen = ["t-diagrams", "t-network", "t-update-line"];
    const app = await open(APP, setup({ record: news(NEWEST_ONLY, seen), computer: TOP }));
    await app.waitFor("id:composer", { timeout: 15_000 });
    await app.wait(3_000);
    expect(app.shows("id:whats-new")).toBe(false);
  }, 30_000);

  test("on the web it is a card, and what the phone saw stays seen", async () => {
    const app = await open(APP, setup({ record: news(NEWEST_ONLY), computer: TOP, platform: "web" }));
    await app.waitFor("id:whats-new-page-0", { timeout: 15_000 });
    await app.wait(700); // it rises from below the screen
    // No swipe on the web: arrows move the pages.
    await app.press("id:whats-new-next");
    await app.waitFor("id:whats-new-page-1");
    expect(app.shows("text:Back after a network switch")).toBe(true);
    expect(framesOf(app.host.posts(), "whats_new_seen")[0].ids).toEqual(["t-diagrams", "t-network", "t-update-line"]);
  }, 30_000);

  test("never over a draft: the sheet waits while Brain's composer holds text", async () => {
    const app = await open(APP, setup({ record: news(NEWEST_ONLY), computer: TOP }));
    await app.waitFor("id:composer", { timeout: 15_000 });
    await app.type("id:composer", "Draft");
    await app.wait(3_000);
    expect(app.shows("id:whats-new")).toBe(false);
  }, 30_000);

  test("never over a card that needs the person: an approval in Brain's thread holds it back", async () => {
    const approval = { id: "a1", tool: "Bash", summary: "git push origin main", options: [{ id: "allow", label: "Allow", scope: "once" }, { id: "deny", label: "Deny", scope: "deny" }] };
    const docs = { id: "docs", name: "docs", status: "blocked", cwd: "/home/me/mewla", command: "claude", provider: "claude", updated_at: Date.now(), delegated: true, approvals: [approval] };
    const options = setup({ record: news(NEWEST_ONLY), computer: TOP });
    const daemon = (options.host.params as { daemon: Record<string, unknown> }).daemon;
    const app = await open(APP, { ...options, host: { ...options.host, params: { daemon: { ...daemon, worker_sessions: [docs] } } } });
    await app.waitFor("id:request-card", { timeout: 15_000 });
    await app.wait(3_000);
    expect(app.shows("id:whats-new")).toBe(false);
  }, 30_000);

  test("a fresh install shows nothing and keeps its own start: onboarding is first", async () => {
    const app = await open(APP, { ...setup({ record: { baseline: "0.4.6" }, paired: false }), storage: {} });
    await app.wait(3_000);
    expect(app.shows("id:whats-new")).toBe(false);
    expect(JSON.parse(app.storage()["mewla:whats_new"])).toEqual({ app: APP_VERSION, since: APP_VERSION });
  }, 30_000);

  test("the app's own update is told to the computer once, for its chat line", async () => {
    const record: Kept = { baseline: "0.4.6", seen: [] };
    const app = await open(APP, setup({ record, storage: { "mewla:whats_new": JSON.stringify({ app: "0.4.7" }) } }));
    await app.waitUntil(() => framesOf(app.host.posts(), "whats_new_note").length === 1, { timeout: 15_000 });
    expect(framesOf(app.host.posts(), "whats_new_note")[0].version).toBe(APP_VERSION);
    expect(JSON.parse(app.storage()["mewla:whats_new"]).app).toBe(APP_VERSION);
  }, 30_000);
});

/** The smallest phone the app is drawn for (an iPhone SE's first size), and a short browser window. */
const SMALL = { width: 320, height: 568 };
/** 0.4.19's fixes as they shipped: nine paragraphs, two to four lines each on a phone. */
const WALL = Array.from({ length: 9 }, (_, i) => `Fix ${i + 1}: something that changed in this release, written as a paragraph that runs on for two or three lines on a phone.`);

describe("What's New: whatever it shows fits the screen (owner 11-22: 0.4.19's nine fixes ran off it and did not scroll)", () => {
  const fixesOnly = (fixes: string[]): Kept => ({ baseline: BASELINE, updates: [{ version: TOP, at: at(3) }], releases: { releases: [{ version: TOP, date: "2026-11-20", highlights: [], fixes }] } });

  for (const [name, options] of [["the smallest phone", { ...SMALL }], ["a short browser window", { platform: "web" as const, width: 1280, height: 600 }]] as const) {
    test(`on ${name} a long fixes list scrolls to its end and Done stays on screen`, async () => {
      const app = await open(APP, setup({ record: fixesOnly(WALL), computer: TOP, ...options }));
      await app.waitFor("id:update-line", { timeout: 15_000 });
      await app.press("id:update-line");
      await app.waitFor("id:whats-new-fixes");
      // Done is pinned under the list: on screen before any scroll (it was under the screen's edge, clipped).
      expect(app.shows("id:whats-new-done")).toBe(true);
      await app.scroll("id:whats-new-scroll", 4_000);
      expect(app.shows(`text:${WALL[8]}`)).toBe(true);
      await app.press("id:whats-new-done");
      await app.waitUntil(() => !app.shows("id:whats-new"));
    }, 40_000);
  }

  test("on the smallest phone held sideways the pages scroll and the last one's Done is on screen", async () => {
    const app = await open(APP, setup({ record: news(NEWEST_ONLY), computer: TOP, width: SMALL.height, height: SMALL.width }));
    await app.waitFor("id:whats-new-page-0", { timeout: 15_000 });
    await app.scroll("id:whats-new-scroll", 400);
    await app.press("id:whats-new-dot-2");
    await app.waitFor("id:whats-new-page-2");
    expect(app.shows("id:whats-new-done")).toBe(true);
    await app.press("id:whats-new-done");
    await app.waitUntil(() => !app.shows("id:whats-new"));
  }, 40_000);
});

describe("What's New: a feature of one platform", () => {
  const ONLY = {
    releases: [{
      version: TOP, date: "2026-11-22", fixes: [],
      highlights: [
        { ...page("t-share", "Share to Mewla", "share-in", "brain"), platforms: ["android"] },
        page("t-git", "Git turns amber", "git-button", "sessions"),
      ],
    }],
  };
  const record = (): Kept => ({ baseline: BASELINE, releases: ONLY });

  test("Android is offered it", async () => {
    const app = await open(APP, setup({ record: record(), computer: TOP }));
    await app.waitFor("id:whats-new-page-0", { timeout: 15_000 });
    expect(app.shows("text:Share to Mewla")).toBe(true);
    await app.waitUntil(() => framesOf(app.host.posts(), "whats_new_seen").length === 1);
    expect(framesOf(app.host.posts(), "whats_new_seen")[0].ids).toEqual(["t-share", "t-git"]);
  }, 30_000);

  for (const os of ["web", "ios"] as const) {
    test(`${os} is not, and its sheet leaves it unseen for the person's Android phone`, async () => {
      const app = await open(APP, setup({ record: record(), computer: TOP, platform: os }));
      await app.waitFor("id:whats-new-page-0", { timeout: 15_000 });
      expect(app.shows("text:Git turns amber")).toBe(true);
      expect(app.shows("text:Share to Mewla")).toBe(false);
      expect(app.shows("id:whats-new-dots")).toBe(false);
      await app.waitUntil(() => framesOf(app.host.posts(), "whats_new_seen").length === 1);
      expect(framesOf(app.host.posts(), "whats_new_seen")[0].ids).toEqual(["t-git"]);
    }, 30_000);
  }
});

describe("What's New: Try it", () => {
  test("Try it closes the sheet and opens the place", async () => {
    const app = await open(APP, setup({ record: news(NEWEST_ONLY), computer: TOP }));
    await app.waitFor("id:whats-new-try", { timeout: 15_000 });
    // TOP's second page: the network, on the computer page.
    await app.press("id:whats-new-dot-1");
    await app.waitFor("id:whats-new-page-1");
    await app.wait(500);
    await app.press("id:whats-new-try");
    await app.waitFor("id:computer-page");
    expect(app.shows("id:whats-new")).toBe(false);
  }, 30_000);

  test("About's What's new reopens the latest notes any time", async () => {
    // Its own notes, not the latest real ones: those change with every release and may be fixes only.
    const release = {
      version: TOP, date: "2026-11-20", fixes: [],
      highlights: [{ id: "t-about-page", title: "A test page", line: "Shown again from About.", media: { scene: "chat-diagram" }, try: { kind: "open", target: "brain" } }],
    };
    const record: Kept = { baseline: BASELINE, seen: ["t-about-page"], updates: [{ version: TOP, at: at(3) }], releases: { releases: [release] } };
    const app = await open(APP, setup({ record, computer: TOP }));
    // The computer's notes and version are in once its update line is.
    await app.waitFor("id:update-line", { timeout: 15_000 });
    await app.press("id:home-cat");
    await app.waitFor("id:computer-settings");
    await app.press("id:computer-settings");
    await app.waitFor("id:settings-whats-new");
    await app.press("id:settings-whats-new");
    await app.waitFor("id:whats-new-page-0");
    expect(app.shows("text:A test page")).toBe(true);
  }, 30_000);
});

test("every bundled page draws a scene this app knows", () => {
  for (const release of (notes as { releases: { highlights: { media: { scene: string } }[] }[] }).releases) {
    for (const highlight of release.highlights) expect(knowsScene(highlight.media.scene)).toBe(true);
  }
});
