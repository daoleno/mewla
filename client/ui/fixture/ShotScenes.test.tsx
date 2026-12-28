import { expect, open, test } from "nsh/test";
import type { App } from "nsh/test";
import { FIXTURE_NOW } from "./scenario";
import recorded from "./shotScenes.json";

// What each product screenshot shows (scripts/shots/product-shots.sh), rendered headless and reduced to a fingerprint: its
// texts, its accessibility tree, where its chrome and each text sit and in which colors. shotScenes.json holds them, and
// every phone picture in scripts/shots/manifest.json records the fingerprint it was taken at: the site build fails when the
// two differ (scripts/shots/manifest.py check). An edit the shots never render (a branch of Home.tsx no shot reaches, a
// comment) leaves every fingerprint as it was; a header, a color or a row that moves in a shot changes it.
//
// When this test fails, the app now renders a shot's scene differently: `scripts/shots/manifest.py scenes` writes the new
// fingerprints, then the pictures are retaken (product-shots.sh android; ios on a Mac, or web-phone without one).
// The fingerprints hold on any machine with the same NSH (Linux and macOS give the same ones) in the same time zone, and a
// new NSH can move them all. The zone is in them: the fixture's Calendar is made of local wall times (`today("15:00")`)
// stamped with the zone's name, while headless NSH formats times in UTC, so Etc/UTC, CI's, is the zone they are written
// in (manifest.py scenes sets it). Elsewhere the test prints them and says it cannot compare.
const ZONE = "Etc/UTC";

interface Scene { entry: string; platform: "android" | "ios"; width: number; height: number; ready: string[]; step?: (app: App) => Promise<void> }

// The scenes, by the device each lane shoots: the lane phone (1080x2400 at 420 dpi: 411x914), the same phone unfolded
// (2208x1840: 841x701), the iPhone 17 (402x874), and a phone's browser at 393x852 (headless cannot measure a touch browser's
// idiom, so the phone idiom stands in for it at that size).
const SCENES: Record<string, Scene> = {
  "android-phone-brain": { entry: "./FixtureApp.tsx", platform: "android", width: 411, height: 914, ready: ["id:home-title", "id:work-card"] },
  "android-phone-work": {
    entry: "./FixtureApp.tsx", platform: "android", width: 411, height: 914, ready: ["id:home-title", "id:work-card"],
    step: async (app) => { await app.press("id:state-control"); await app.waitFor("id:tray"); },
  },
  "android-fold-brain": { entry: "./FixtureApp.tsx", platform: "android", width: 841, height: 701, ready: ["id:work-card"] },
  "android-first-run": { entry: "./FirstRunApp.tsx", platform: "android", width: 411, height: 914, ready: ["id:scan-now"] },
  "android-pair-ask": { entry: "./FirstRunAskApp.tsx", platform: "android", width: 411, height: 914, ready: ["text:Pair this phone?"] },
  // The homepage's (product-shots.sh home): the store pictures' everyday stories, and two of its own.
  "android-phone-day": { entry: "./store/DayApp.tsx", platform: "android", width: 411, height: 914, ready: ["id:home-title", "text:Three things today:"] },
  "android-phone-venues": { entry: "./store/VenuesApp.tsx", platform: "android", width: 411, height: 914, ready: ["id:home-title", "text:River Loft"] },
  "android-phone-tickets": { entry: "./store/TicketsApp.tsx", platform: "android", width: 411, height: 914, ready: ["id:home-title"] },
  "android-phone-ask": { entry: "./store/AskApp.tsx", platform: "android", width: 411, height: 914, ready: ["id:home-title", "text:Book it"] },
  "android-phone-computer": {
    entry: "./store/GoalApp.tsx", platform: "android", width: 411, height: 914, ready: ["id:home-title", "id:work-card"],
    step: async (app) => { await app.press("id:home-cat"); await app.waitFor("text:studio"); },
  },
  "ios-phone-brain": { entry: "./FixtureApp.tsx", platform: "ios", width: 402, height: 874, ready: ["id:home-title", "id:work-card"] },
  "web-phone-brain": { entry: "./FixtureApp.tsx", platform: "ios", width: 393, height: 852, ready: ["id:home-title", "id:work-card"] },
};

// The frame around the content: header and capsule, the page, the panes, the tray, the composer, the cards, the first run.
// Every name here is in every fingerprint: taking one out makes all the pictures stale ("set-up" is gone from the app).
const CHROME = [
  "home-header", "home-title", "home-computer", "state-control", "brain-menu", "composer", "tray", "capsule-page", "page-paper",
  "right-pane", "request-card", "work-card", "jump-latest", "jump-requests", "onboarding", "set-up", "scan-now", "step-tall", "cat",
];

const round = (n: number) => Math.round(n);

function fingerprint(app: App): string {
  const box = (selector: string) => {
    const l = app.layout(selector);
    return l && [round(l.x), round(l.y), round(l.width), round(l.height), l.hidden, l.clipped];
  };
  const chrome = CHROME.map((id) => {
    const views = app.count(`id:${id}`);
    if (views > 1) return [id, views]; // a page pushed over Brain has a capsule of its own
    const style = app.viewStyle(`id:${id}`);
    return [id, box(`id:${id}`), style && [style.backgroundColor ?? null, style.opacity]];
  });
  const texts = app.texts();
  // Each text once on screen: where it sits and how it is drawn (a text shown twice is in `texts`, not placed).
  const spans = [...new Set(texts)].filter((text) => app.count(`text:${text}`) === 1).map((text) => {
    try {
      const span = app.spanStyle(`text:${text}`);
      return [text, box(`text:${text}`), span.color, span.fontSize, span.fontWeight];
    } catch {
      return [text, null]; // one view, several spans of it
    }
  });
  return hash(JSON.stringify({ texts, accessibility: app.accessibility(), chrome, spans }));
}

// FNV-1a and a second multiplier side by side: 64 bits, the same in every JS engine.
function hash(text: string): string {
  let a = 0x811c9dc5;
  let b = 0x9747b28c;
  for (let i = 0; i < text.length; i++) {
    const c = text.charCodeAt(i);
    a = Math.imul(a ^ c, 0x01000193) >>> 0;
    b = Math.imul(b ^ c, 0x5bd1e995) >>> 0;
  }
  return a.toString(16).padStart(8, "0") + b.toString(16).padStart(8, "0");
}

test("the product shots' scenes render as their pictures were taken (shotScenes.json)", async () => {
  const now: Record<string, string> = {};
  for (const [name, scene] of Object.entries(SCENES)) {
    for (const scheme of ["light", "dark"] as const) {
      const app = await open(scene.entry, {
        platform: scene.platform, width: scene.width, height: scene.height, colorScheme: scheme, clock: { time: FIXTURE_NOW },
      });
      for (const selector of scene.ready) await app.waitFor(selector, { timeout: 20_000 });
      if (scene.step) await scene.step(app);
      await app.wait(3000); // the fixture's own timers (a pairing ask at 1.5 s) and every animation done
      const key = `${name}-${scheme}`;
      now[key] = fingerprint(app);
      console.log(`SHOT-SCENE ${key} ${now[key]}`); // manifest.py scenes reads these
    }
  }
  const zone = new Intl.DateTimeFormat().resolvedOptions().timeZone;
  if (zone !== ZONE) {
    console.log(`SHOT-SCENE not compared: this machine is in ${zone}, the fingerprints are ${ZONE}'s (TZ=${ZONE} nsh test ...)`);
    return;
  }
  // Not toEqual's diff: the message says what to run.
  const stale = Object.keys(now).filter((key) => recorded.scenes[key as keyof typeof recorded.scenes] !== now[key]);
  const gone = Object.keys(recorded.scenes).filter((key) => !(key in now));
  if (stale.length || gone.length) {
    throw new Error(`the product shots' scenes render differently now (${[...stale, ...gone].join(", ")}): run `
      + "scripts/shots/manifest.py scenes, then retake the pictures (scripts/shots/product-shots.sh --help)");
  }
  expect(Object.keys(now).length).toBe(Object.keys(SCENES).length * 2);
}, 300_000);
