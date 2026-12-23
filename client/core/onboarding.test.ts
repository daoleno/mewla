import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import {
  INSTALL_COMMAND,
  INSTALL_NOTE,
  OTHER_WAYS_URL,
  PairLatch,
  START_COMMAND,
  START_NOTE,
  COMPUTER_ADDRESS,
  COMPUTER_LINK,
  STEPS,
  WELCOME_TITLE,
  cameraRuns,
  cameraSearching,
  catBoxForStep,
  catClipFor,
  connectedCopy,
  cornerCatBox,
  finderState,
  cameraFailure,
  heroCatBox,
  heroZoneWidth,
  isCompactFrame,
  previousOnboardingStep,
  readCameraPermission,
  sealShown,
} from "./onboarding";
import { NOT_A_CODE, alreadyPairedWith, pairWith, pairingProblem, pairingScopeCopy, readPairingLink } from "./pairFlow";
import { installMemoryPlatform } from "./testing/memoryPlatform";

const site = readFileSync(join(import.meta.dir, "../../site/index.html"), "utf8");
const siteScript = readFileSync(join(import.meta.dir, "../../site/main.js"), "utf8");
const text = (html: string) => html.replace(/<br>/g, " ").replace(/<[^>]+>/g, "").replace(/\s+/g, " ").trim();
const directLink = (url = "http://10.0.0.5:9876", key = "b".repeat(64)) =>
  `mewla://settings?u=${encodeURIComponent(url)}&k=${key}&t=${"c".repeat(64)}&n=Desk`;

describe("onboarding copy follows the homepage", () => {
  test("welcome is the hero", () => {
    expect(text(site.match(/<h1>(.*?)<\/h1>/)![1])).toBe(WELCOME_TITLE);
  });
  test("the steps are the homepage's steps on a phone, in its order and words", () => {
    const steps = site.slice(site.indexOf('<ol class="steps from-phone">'), site.indexOf("</ol>"));
    expect([...steps.matchAll(/<h3><b>\d<\/b> (.*?)<\/h3>/g)].map((step) => step[1])).toEqual([STEPS.app, STEPS.computer, STEPS.code]);
    expect(steps).toContain(`<span>Open</span><strong>${COMPUTER_ADDRESS}</strong>`);
    expect(siteScript).toContain(`url: '${COMPUTER_LINK}'`);
  });
  test("install and start are the homepage's install steps", () => {
    const script = siteScript.match(/installScript: '([^']+)'/)![1];
    const pattern = site.match(/data-link="installScript"[^>]*><code data-cmd="([^"]+)"/)![1];
    expect(INSTALL_COMMAND).toBe(pattern.replace("{}", script));
    expect(site).toContain(`<p class="small">${INSTALL_NOTE}</p>`);
    expect(site).toContain(`<code>${START_COMMAND}</code>`);
    expect(site).toContain(`<p class="small">${START_NOTE} <a href="docs/connect-and-pair/#choose-an-address">Other ways to connect</a>`);
    expect(OTHER_WAYS_URL).toBe("https://mewla.ai/docs/connect-and-pair/#choose-an-address");
  });
});

describe("onboarding steps", () => {
  test("Back walks the steps, then leaves", () => {
    expect(previousOnboardingStep("install", "welcome")).toBe("welcome");
    expect(previousOnboardingStep("scan", "install")).toBe("install");
    expect(previousOnboardingStep("scan", "welcome")).toBe("welcome");
    expect(previousOnboardingStep("welcome", null)).toBeNull();
    expect(previousOnboardingStep("connected", "scan")).toBeNull();
  });

  test("the cat follows the step and the connection; the seal is in only on Welcome and once Brain is home", () => {
    expect(catClipFor("welcome", false, undefined)).toBe("attention");
    expect(catClipFor("install", false, undefined)).toBe("working");
    expect(catClipFor("scan", false, undefined)).toBe("delegating");
    expect(catClipFor("scan", true, undefined)).toBe("attention");
    expect(catClipFor("connected", false, "connected")).toBe("attention");
    expect(catClipFor("connected", false, "connecting")).toBe("delegating");
    expect(catClipFor("connected", false, "waiting")).toBe("offline");
    expect(sealShown("welcome", undefined)).toBe(true);
    expect(sealShown("connected", "connecting")).toBe(false);
    expect(sealShown("connected", "connected")).toBe(true);
    expect(sealShown("scan", "connected")).toBe(false);
  });

  test("Can't reach says what the computer gave, never the transport's own words", () => {
    for (const word of ["error", "silent", "closed (1006)", "network changed", ""]) {
      expect(connectedCopy("waiting", "Desk", word)).toEqual({ title: "Can't reach your computer", lede: "Check that mewla is running on Desk." });
    }
    expect(connectedCopy("waiting", "Desk", "This device was removed").lede).toBe("This device was removed");
  });
});

const frame = (width: number, height: number, top: number, bottom: number) => ({ width, height, top, bottom });

describe("onboarding layout", () => {
  test("a phone upright keeps the cat above the text", () => {
    for (const f of [frame(402, 874, 62, 34), frame(360, 800, 24, 0), frame(820, 1180, 24, 20)]) {
      expect(isCompactFrame(f)).toBe(false);
      expect(heroZoneWidth(f)).toBe(0);
      const usable = f.height - f.top - f.bottom;
      expect(heroCatBox(f)).toEqual({ cx: f.width / 2, cy: f.top + Math.max(132, Math.round(usable * 0.27)), size: 164 });
      expect(catBoxForStep("welcome", f)).toEqual(heroCatBox(f));
    }
  });

  test("a short phone upright gets a smaller cat, so the three steps and their buttons fit under it", () => {
    for (const f of [frame(375, 667, 20, 0), frame(360, 780, 24, 24), frame(320, 640, 24, 24)]) {
      expect(isCompactFrame(f)).toBe(false);
      expect(heroCatBox(f).size).toBe(104);
      expect(heroCatBox(f).cy - 52).toBeGreaterThanOrEqual(f.top);
    }
  });

  test("short windows put the cat in a column of its own, inside the usable height", () => {
    for (const f of [frame(594, 466, 0, 34), frame(750, 402, 0, 21), frame(800, 360, 24, 0)]) {
      expect(isCompactFrame(f)).toBe(true);
      const usable = f.height - f.top - f.bottom;
      const zone = heroZoneWidth(f);
      const box = heroCatBox(f);
      expect(zone).toBeGreaterThan(0);
      expect(zone).toBeLessThanOrEqual(260);
      expect(box.cx + box.size / 2).toBeLessThanOrEqual(zone);
      expect(box.cy - box.size / 2).toBeGreaterThanOrEqual(f.top);
      expect(box.cy + box.size / 2).toBeLessThanOrEqual(f.top + usable);
    }
    expect(isCompactFrame(frame(600, 560, 0, 0))).toBe(false);
  });

  test("the corner cat stays inside the frame on install and scan", () => {
    for (const f of [frame(390, 844, 47, 34), frame(750, 402, 0, 21)]) {
      const corner = cornerCatBox(f);
      expect(corner.cx + corner.size / 2).toBeLessThanOrEqual(f.width);
      expect(catBoxForStep("scan", f)).toEqual(corner);
      expect(catBoxForStep("install", f)).toEqual(corner);
    }
  });

  test("the cat stays clear of a side safe area (the iPhone Duo's 84 pt status rail, an island on its side)", () => {
    // Cover screen upright: the rail is at the right. Inner screen on its side: at the right too. A phone on its side: both.
    for (const f of [{ ...frame(466, 678, 0, 34), right: 84 }, { ...frame(951, 669, 0, 34), right: 84 }, { ...frame(874, 402, 0, 21), left: 62, right: 62 }]) {
      const inner = { left: f.left ?? 0, right: f.width - (f.right ?? 0) };
      const corner = cornerCatBox(f);
      expect(corner.cx + corner.size / 2).toBeLessThanOrEqual(inner.right);
      const hero = heroCatBox(f);
      expect(hero.cx - hero.size / 2).toBeGreaterThanOrEqual(inner.left);
      expect(hero.cx + hero.size / 2).toBeLessThanOrEqual(inner.right);
    }
  });
});

describe("the viewfinder", () => {
  test("never a dark window that promises a camera", () => {
    expect(finderState(null, null, false)).toBe("loading");
    expect(finderState("undetermined", null, true)).toBe("loading");
    expect(finderState("undetermined", null, false)).toBe("request");
    expect(finderState("denied", null, false)).toBe("denied");
    expect(finderState("granted", "failed", false)).toBe("failed");
    expect(finderState("granted", null, false)).toBe("camera");
    // A device with no camera (the Simulator) is not a Settings problem: it says so (audit 11-13 r18-04, duo-06).
    expect(finderState("granted", cameraFailure("missing"), false)).toBe("missing");
    expect(finderState("granted", cameraFailure("camera"), false)).toBe("failed");
  });

  test("runs the camera only in front and on screen: a page under another tab keeps it off", () => {
    expect(cameraRuns("camera", true, true)).toBe(true);
    expect(cameraRuns("camera", true, false)).toBe(false);
    expect(cameraRuns("camera", false, true)).toBe(false);
    expect(cameraRuns("denied", true, true)).toBe(false);
  });

  test("the Pair page is told when it is on screen: the top of the one stack", () => {
    const shell = readFileSync(join(import.meta.dir, "../ui/shell/Shell.tsx"), "utf8");
    expect(shell).toMatch(/case "pair": return <PairPage onScreen=\{\(\) => isTop\(index\(\)\)\}/);
  });

  test("says it is looking only while the camera runs in front and nothing pairs", () => {
    expect(cameraSearching("camera", true, false)).toBe(true);
    expect(cameraSearching("camera", false, false)).toBe(false);
    expect(cameraSearching("camera", true, true)).toBe(false);
    expect(cameraSearching("denied", true, false)).toBe(false);
  });

  test("reads the host's permission answer strictly", () => {
    expect(readCameraPermission("granted")).toBe("granted");
    expect(readCameraPermission({ granted: true })).toBeNull();
  });
});

describe("one pairing at a time", () => {
  test("camera and paste share one latch; a refused code in view is reported once", () => {
    const latch = new PairLatch();
    expect(latch.claim("A", true)).toBe(true);
    expect(latch.claim("B", false)).toBe(false);
    latch.release("A");
    expect(latch.claim("A", true)).toBe(false);
    expect(latch.claim("A", false)).toBe(true);
    latch.release();
    expect(latch.claim("C", true)).toBe(true);
  });
});

describe("pairing", () => {
  test("only a link with the computer's key and a one-time code is a pairing code", () => {
    expect(readPairingLink(`  ${directLink()}\n`)?.url).toBe("ws://10.0.0.5:9876/ws");
    expect(readPairingLink("hello")).toBeNull();
    expect(readPairingLink("mewla://brain")).toBeNull();
    expect(NOT_A_CODE.detail).toContain("mewla pair --details");
  });

  test("asks before granting access, except for a computer this phone already paired", () => {
    const copy = pairingScopeCopy();
    expect(copy.title).toBe("Pair this phone?");
    expect(copy.message).toBe("This phone will reach this computer's Sessions, terminal, Brain, Workers and files.");
    expect(copy.confirm).toBe("Pair and grant access");
    // A code that names its computer (n=): the sentence and the card's first line name it, the host under it.
    const named = pairingScopeCopy("phone", { name: "manjaro", host: "10.0.2.2:9961" });
    expect(named.message).toBe("This phone will reach the Sessions, terminal, Brain, Workers and files on manjaro.");
    expect([named.name, named.address]).toEqual(["manjaro", "10.0.2.2:9961"]);
    const code = readPairingLink(directLink())!;
    const at = { url: code.url };
    expect(alreadyPairedWith([{ daemonPublicKey: "B".repeat(64), url: "ws://10.0.0.5:9876/ws" }], code, at)).toBe(true);
    expect(alreadyPairedWith([{ daemonPublicKey: "a".repeat(64), url: "ws://10.0.0.5:9876/ws" }], code, at)).toBe(false);
    expect(alreadyPairedWith([{ daemonPublicKey: "b".repeat(64), daemonId: "x", url: "ws://10.0.0.5:9876/ws" }], { ...code, daemonId: "y" }, at)).toBe(false);
    // The same computer at another address is asked about (pairLinkReplay.test.ts).
    expect(alreadyPairedWith([{ daemonPublicKey: "b".repeat(64), url: "ws://10.0.0.6:9876/ws" }], code, at)).toBe(false);
  });

  test("an unreachable computer says where and what to check", async () => {
    installMemoryPlatform({ fetch: () => Promise.reject(new Error("Network request failed")) });
    const error = await pairWith(readPairingLink(directLink())!).catch((e) => e);
    const problem = pairingProblem(error);
    expect(problem.title).toBe("Can't reach your computer");
    expect(problem.detail).toContain("10.0.0.5:9876");
    expect(problem.detail).toContain("mewla is running");
  });

  test("a used or expired code says so, with the daemon's reason", async () => {
    installMemoryPlatform({ fetch: async () => new Response("pairing code expired", { status: 401 }) });
    const problem = pairingProblem(await pairWith(readPairingLink(directLink())!).catch((e) => e));
    expect(problem).toEqual({ title: "Code used or expired", detail: "pairing code expired" });
  });

  test("a loopback code names the real problem", async () => {
    installMemoryPlatform({ fetch: () => Promise.reject(new Error("refused")) });
    const problem = pairingProblem(await pairWith(readPairingLink(directLink("http://127.0.0.1:9876"))!).catch((e) => e));
    expect(problem.detail).toContain("the phone itself");
  });
});
