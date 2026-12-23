import { describe, expect, open, test } from "nsh/test";
import { confirmPairing } from "../testing/fixtures";
import nacl from "../../core/vendor/nacl";
import { buildLinkPairingTestLink } from "../../core/testing/linkPairingTestLink";
import { readPairingLink } from "../../core/pairFlow";
import { testComputer } from "../testing/pairing";

const computer = testComputer();

function phone(camera: { permission?: string; request?: string } = {}, extra: Record<string, (data: any) => unknown> = {}) {
  const secure = new Map<string, string>();
  return {
    params: { daemon: {} },
    handlers: {
      "secure.get": ({ key }: { key: string }) => secure.get(key) ?? null,
      "secure.set": ({ key, value }: { key: string; value: string }) => void secure.set(key, value),
      "secure.remove": ({ key }: { key: string }) => void secure.delete(key),
      "app.crashReports": () => [],
      "app.openSettings": () => null,
      "app.share": () => null,
      "scan.permission": () => camera.permission ?? "denied",
      "scan.request": () => camera.request ?? "denied",
      ...extra,
    },
  };
}

describe("first run", () => {
  test("the first screen is the homepage's three steps: the app done, mewla.ai to open on the computer, the code to scan", async () => {
    const app = await open("../App.tsx", { host: phone(), platform: "android" });
    await app.waitFor("id:steps");
    expect(app.texts().join(" ")).toContain("Naps all day.");
    expect(app.layout("id:step-app")!.y).toBeLessThan(app.layout("id:step-computer")!.y);
    expect(app.layout("id:step-computer")!.y).toBeLessThan(app.layout("id:step-code")!.y);
    for (const text of ["Get the app", "On your computer, open", "mewla.ai", "Scan the code"]) expect(app.texts()).toContain(text);
    await app.press("id:share-address");
    expect(app.host.calls().filter((call) => call.name === "app.share").map((call) => call.data)).toEqual([{ text: "https://mewla.ai/#get" }]);
    await app.press("id:scan-now");
    await app.waitFor("id:finder");
    expect(app.texts()).toContain("Scan the code");
    expect(app.texts().join(" ")).not.toContain("terminal");
  });

  // The steps and both buttons on the phones people have, the release gate's 320x640 one too: nothing under the buttons.
  for (const [width, height] of [[390, 844], [411, 914], [360, 780], [375, 667], [320, 640]]) {
    test(`the three steps end above the buttons at ${width}x${height}`, async () => {
      const app = await open("../App.tsx", { host: phone(), platform: "android" });
      await app.setViewport(width, height);
      await app.waitFor("id:steps");
      const steps = app.layout("id:steps")!, button = app.layout("id:scan-now")!, last = app.layout("id:use-terminal")!;
      expect(steps.y + steps.height).toBeLessThanOrEqual(button.y);
      expect(last.y + last.height).toBeLessThanOrEqual(height);
      // The address stays on one line, whole.
      expect(app.layout("id:computer-address")!.height).toBeLessThan(48);
      expect(app.layout("id:computer-address")!.width).toBeGreaterThan(140);
    });
  }

  test("the terminal's command is the second way, with Copy, and leads to the scan step", async () => {
    const app = await open("../App.tsx", { host: phone(), platform: "android" });
    await app.press("id:use-terminal");
    await app.waitFor("id:install-command");
    expect(app.texts()).toContain("curl -fsSL https://mewla.ai/install.sh | sh");
    await app.press("id:copy-command");
    expect(app.clipboard()).toBe("curl -fsSL https://mewla.ai/install.sh | sh");
    await app.waitFor("text:Copied");
    await app.press("id:next-scan");
    await app.waitFor("id:finder");
    expect(app.texts()).toContain("Scan the code");
  });

  test("the scan step asks for the camera by itself; refused, it points to Settings and Paste still pairs", async () => {
    const app = await open("../App.tsx", { host: phone({ permission: "undetermined", request: "denied" }), platform: "android" });
    await app.press("id:scan-now");
    await app.waitFor("id:open-settings");
    expect(app.host.calls().map((call) => call.name)).toContain("scan.request");
    expect(app.texts().join(" ")).toContain("The camera is off for Mewla.");
    await app.press("id:open-settings");
    expect(app.host.calls().map((call) => call.name)).toContain("app.openSettings");
    expect(app.shows("id:paste")).toBe(true);
  });

  test("a camera turned on from outside the app clears the off text by itself, with no return from Settings (11-14)", async () => {
    // The Mac's re-run: after Allow the finder kept "The camera is off" until the page was entered again.
    const camera = { permission: "denied" };
    const app = await open("../App.tsx", { host: phone(camera), platform: "android" });
    await app.press("id:scan-now");
    await app.waitFor("id:open-settings");
    camera.permission = "granted";
    await app.waitFor("id:qr-camera", { timeout: 5_000 });
    expect(app.shows("id:open-settings")).toBe(false);
  });

  test("a rotation lays the step out again: beside the cat on its side, above it upright", async () => {
    const app = await open("../App.tsx", { host: phone(), platform: "android" });
    await app.waitFor("id:scan-now");
    await app.waitFor("id:step-tall");
    await app.setViewport(844, 390);
    await app.waitFor("id:step-compact");
    await app.setViewport(390, 844);
    await app.waitFor("id:step-tall");
    await app.press("id:scan-now");
    await app.waitFor("id:split-tall");
    await app.setViewport(844, 390);
    await app.waitFor("id:split-compact");
    await app.setViewport(390, 844);
    await app.waitFor("id:split-tall");
  });

  test("Other ways to connect opens the docs", async () => {
    const app = await open("../App.tsx", { host: phone(), platform: "android" });
    await app.press("id:scan-now");
    await app.press("id:other-ways");
    expect(app.openedUrls()).toContain("https://mewla.ai/docs/connect-and-pair/#choose-an-address");
  });
});

describe("pairing by paste", () => {
  test("an empty clipboard and a text that is not a code each say what to do", async () => {
    const app = await open("../App.tsx", { host: phone(), platform: "android" });
    await app.press("id:scan-now");
    await app.press("id:paste");
    await app.waitFor("text:Nothing to paste");
    const again = await open("../App.tsx", { host: phone(), platform: "android", clipboard: "hello" });
    await again.press("id:scan-now");
    await again.press("id:paste");
    await again.waitFor("text:Not a pairing code");
  });

  test("asks before granting access; Cancel changes nothing", async () => {
    const app = await open("../App.tsx", { host: phone(), platform: "android", clipboard: computer.link() });
    await app.press("id:scan-now");
    await app.press("id:paste");
    await app.waitFor("id:pair-confirm");
    expect(app.texts()).toContain("Pair this phone?");
    // The computer as its code names it, over the host this phone would really talk to; the sentence names it too.
    expect(app.texts()).toContain("10.0.0.5:9876");
    expect(app.layout("id:pair-computer >> text:Desk")!.y).toBeLessThan(app.layout("id:pair-address")!.y);
    expect(app.texts()).toContain("This phone will reach the Sessions, terminal, Brain, Workers and files on Desk.");
    await confirmPairing(app, false);
    await app.waitUntil(() => !app.shows("id:pair-confirm"));
    expect(app.shows("id:pair-issue")).toBe(false);
    expect(app.storage()["mewla:v3:servers"]).toBeUndefined();
  });

  test("a used or expired code says so and keeps the scan step", async () => {
    const app = await open("../App.tsx", {
      host: phone(), platform: "android", clipboard: computer.link(),
      network: { [computer.pairURL]: { status: 401, body: "pairing code expired" } },
    });
    await app.press("id:scan-now");
    await app.press("id:paste");
    await confirmPairing(app);
    await app.waitFor("text:Code used or expired");
    expect(app.texts()).toContain("pairing code expired");
    expect(app.shows("id:finder")).toBe(true);
  });

  test("an unreachable computer says where and what to check", async () => {
    const app = await open("../App.tsx", {
      host: phone(), platform: "android", clipboard: computer.link(),
      network: { [computer.pairURL]: { error: "Network request failed" } },
    });
    await app.press("id:scan-now");
    await app.press("id:paste");
    await confirmPairing(app);
    await app.waitFor("text:Can't reach your computer");
    expect(app.texts().join(" ")).toContain("10.0.0.5:9876");
  });
});

describe("after pairing", () => {
  test("the connected step: Brain is home, then Open Brain", async () => {
    const app = await open("../FakeDaemonApp.tsx", {
      host: phone(), platform: "android", clipboard: computer.link(),
      network: { [computer.pairURL]: () => computer.answer() },
    });
    await app.press("id:scan-now");
    await app.press("id:paste");
    await app.waitFor("id:pair-confirm-yes");
    const pairButton = app.layout("id:pair-confirm-yes")!;
    await confirmPairing(app);
    await app.waitFor("text:Brain is home.", { timeout: 10_000 });
    expect(app.texts()).toContain("Connected to Desk.");
    // Open Brain is where Pair and grant access was: the primary keeps its place from step to step.
    await app.waitFor("id:open-brain");
    expect(Math.abs(app.layout("id:open-brain")!.y - pairButton.y)).toBeLessThan(2);
    // The pairing's success shows as the ok dot (SPEC §10.4).
    expect(app.shows("id:connected-ok-dot")).toBe(true);
    expect(app.storage()["mewla:onboarded"]).toBe("true");
    // Nothing of the app is under the step (settings.md [20]: Android drew its native views over it).
    expect(app.count("id:composer")).toBe(0);
    await app.press("id:open-brain");
    await app.waitFor("id:onboarding", { state: "gone" });
    await app.waitFor("id:composer");
  }, 15_000);

  test("a computer that can't be reached offers Retry and Server settings", async () => {
    const app = await open("../App.tsx", {
      host: phone(), platform: "android", clipboard: computer.link(),
      network: { [computer.pairURL]: () => computer.answer() },
    });
    await app.press("id:scan-now");
    await app.press("id:paste");
    await confirmPairing(app);
    await app.waitFor("id:connected-title");
    await app.waitFor("text:Can't reach your computer", { timeout: 15_000 });
    expect(app.shows("id:retry")).toBe(true);
    expect(app.count("id:connected-ok-dot")).toBe(0);
    await app.press("id:server-settings");
    await app.waitFor("id:pair-another");
  }, 20_000);

  test("an opened pairing link pairs the same way and shows the connected step", async () => {
    const app = await open("../FakeDaemonApp.tsx", { host: phone(), platform: "android", network: { [computer.pairURL]: () => computer.answer() } });
    await app.waitFor("id:scan-now");
    await app.host.send("links.open", { url: computer.link() });
    await confirmPairing(app);
    await app.waitFor("text:Brain is home.", { timeout: 10_000 });
  }, 15_000);
});

describe("Mewla Relay", () => {
  test("a Link code pairs through the host's pinned tunnel, says where it is going, and keeps the route", async () => {
    // A computer of its own (seed 9): nothing another test paired may stand in for it.
    const relayComputer = testComputer("http://127.0.0.1:4100", 9);
    const keys = nacl.sign.keyPair.fromSeed(new Uint8Array(32).fill(9));
    const link = buildLinkPairingTestLink({
      secretKey: keys.secretKey, publicKey: keys.publicKey, enrollmentToken: "2".repeat(64),
      routeId: "3".repeat(32), transportPin: "4".repeat(64), label: "quiet-otter-3f9a", domain: "a.link.test", name: "region-a",
      admissionAlias: "5".repeat(32), expiresAtMs: Date.now() + 3_600_000,
    });
    const app = await open("../App.tsx", {
      host: phone({}, { "link.start": () => ({ port: 4100, rttMs: 20 }), "link.stop": () => null, "link.events": () => [] }),
      platform: "android", clipboard: link,
      network: { [relayComputer.pairURL]: () => relayComputer.answer() },
    });
    await app.press("id:scan-now");
    await app.waitFor("id:paste");
    await app.press("id:paste");
    await confirmPairing(app);
    // Each stage on its own, so a slow runner says where it stopped.
    await app.waitUntil(() => app.dialogs().length > 0 || app.host.calls().some((call) => call.name === "link.start"), { timeout: 10_000 }).catch((error) => {
      const parsed = readPairingLink(link);
      throw new Error(`${error}; now=${Date.now()} expires=${parsed ? "ok" : "unparsed"} clipboard=${(app.clipboard() ?? "").length} calls=${app.host.calls().map((call) => call.name).join(",")}`);
    });
    await app.waitUntil(() => app.host.calls().some((call) => call.name === "link.start") || app.shows("id:pair-issue"), { timeout: 10_000 });
    expect(app.shows("id:pair-issue") ? app.texts().join(" | ") : "").toBe("");
    await app.waitFor("id:connected-title", { timeout: 15_000 });
    const calls = app.host.calls();
    expect(calls.find((call) => call.name === "link.start")?.data).toEqual({
      key: `pair:${"3".repeat(32)}`, host: `${"5".repeat(32)}.a.link.test`, port: 443, pin: "4".repeat(64), mode: "on-demand",
    });
    expect(calls.some((call) => call.name === "link.stop")).toBe(true);
    const saved = JSON.parse(app.storage()["mewla:v3:servers"]!)[0];
    expect(saved).toMatchObject({ url: "wss://quiet-otter-3f9a.a.link.test/ws", transportKind: "link", transportPin: "4".repeat(64), linkRouteId: "3".repeat(32) });
  }, 45_000);
});

describe("Settings' Pair a computer", () => {
  const desk = { id: "s1", name: "Desk", url: "ws://10.0.0.9:9876/ws", daemonId: "b2".repeat(32), daemonPublicKey: "c".repeat(64) };
  const paired = { "mewla:v3:servers": JSON.stringify([desk]), "mewla:v1:current_server_id": "s1", "mewla:onboarded": "true" };

  async function pairPage(extra: Record<string, (data: any) => unknown> = {}, options: Record<string, unknown> = {}) {
    const app = await open("../App.tsx", { host: phone({}, extra), platform: "android", storage: paired, ...options });
    await app.host.send("links.open", { url: "mewla://settings?addServer=1" });
    await app.waitFor("id:pair-link");
    return app;
  }

  test("a link typed into the field pairs, and the connected step follows", async () => {
    const app = await pairPage({}, { network: { [computer.pairURL]: () => computer.answer() } });
    await app.type("id:pair-link", computer.link());
    await app.press("id:pair-link-submit");
    await confirmPairing(app);
    await app.waitFor("id:connected-title", { timeout: 10_000 });
    expect(JSON.parse(app.storage()["mewla:v3:servers"]!).map((s: { url: string }) => s.url).sort()).toEqual(["ws://10.0.0.5:9876/ws", desk.url]);
  }, 15_000);

  test("the camera runs only while the Pair page is on screen: a page over it stops it, coming back starts it", async () => {
    // A Pair page under another page kept its camera open (FAILURES Round 3: a black band over the
    // other pages; the camera reopened at every resume).
    const app = await open("../App.tsx", { host: phone({ permission: "granted" }), platform: "android", storage: paired });
    await app.host.send("links.open", { url: "mewla://settings?addServer=1" });
    await app.waitFor("id:qr-camera");
    await app.host.send("links.open", { url: "mewla://sessions" });
    await app.waitUntil(() => !app.shows("id:qr-camera"));
    await app.host.send("links.open", { url: "mewla://settings?addServer=1" });
    await app.waitFor("id:qr-camera");
  });

  test("a computer paired without a name is named on the connected step by the name it reports", async () => {
    const app = await pairPage({}, { network: { [computer.pairURL]: () => computer.answer(), [computer.probeURL]: () => computer.probe("manjaro") } });
    await app.type("id:pair-link", computer.link(""));
    await app.press("id:pair-link-submit");
    await confirmPairing(app);
    await app.waitFor("id:connected-title", { timeout: 10_000 });
    // Connecting shows the name; unreachable (no daemon here) says "Check that mewla is running on manjaro."
    await app.waitUntil(() => app.texts().some((text) => text === "manjaro" || text.includes("running on manjaro.")), { timeout: 10_000 });
    expect(app.texts().join(" ")).not.toContain("running on your computer");
  }, 25_000);

  test("pairing again with the computer already paired asks nothing and still shows the connected step", async () => {
    const same = { id: "s2", name: "Desk", url: "ws://10.0.0.5:9876/ws", daemonId: "a1".repeat(32), daemonPublicKey: computer.publicKey };
    const app = await open("../App.tsx", {
      host: phone(), platform: "android",
      storage: { "mewla:v3:servers": JSON.stringify([same]), "mewla:v1:current_server_id": "s2", "mewla:onboarded": "true" },
      network: { [computer.pairURL]: () => computer.answer() },
    });

    await app.host.send("links.open", { url: "mewla://settings?addServer=1" });
    await app.waitFor("id:pair-link");
    await app.type("id:pair-link", computer.link());
    await app.press("id:pair-link-submit");
    await app.waitFor("id:connected-title", { timeout: 10_000 });
    expect(app.shows("id:pair-confirm")).toBe(false);
  }, 15_000);

  test("after a pairing from the computer page, Open Brain and then the cat shows the computer page, not the Pair page", async () => {
    const same = { id: "s2", name: "Desk", url: "ws://10.0.0.5:9876/ws", daemonId: "a1".repeat(32), daemonPublicKey: computer.publicKey };
    const app = await open("../FakeDaemonApp.tsx", {
      host: phone(), platform: "android",
      storage: { "mewla:v3:servers": JSON.stringify([same]), "mewla:v1:current_server_id": "s2", "mewla:onboarded": "true" },
      network: { [computer.pairURL]: () => computer.answer() },
    });
    await app.host.send("links.open", { url: "mewla://settings?addServer=1" });
    await app.waitFor("id:pair-link");
    await app.type("id:pair-link", computer.link());
    await app.press("id:pair-link-submit");
    await app.waitFor("id:open-brain", { timeout: 10_000 });
    await app.press("id:open-brain");
    await app.waitFor("id:composer");
    await app.press("id:home-cat");
    await app.waitFor("text:Computers");
    expect(app.shows("id:pair-link")).toBe(false);
  }, 20_000);

  test("Pair with an empty field reads the clipboard; with nothing there it asks for the link", async () => {
    const app = await pairPage();
    await app.press("id:pair-link-submit");
    await app.waitFor("text:Pairing link required");
  });

  test("Pick QR image pairs the code in the picture, and says when a picture holds none", async () => {
    let answer: unknown = { value: null };
    const app = await pairPage({ "scan.image": () => answer });
    await app.press("id:pick-qr-image");
    await app.waitFor("text:No QR code found");
    answer = { value: computer.link() };
    await app.press("id:pick-qr-image");
    await app.waitFor("id:pair-confirm");
    expect(app.texts()).toContain("Pair this phone?");
  });
});


// Owner issue 11-23 ("mewla: 协议的 computer 无法连接"): `mewla pair` on a computer with remote access gives a Mewla
// Relay code. Mewla for Mac had no pinned tunnel (Pair stopped at "needs a current Android or iOS build"); it carries
// them now, as the phones do. A browser can't, so it pairs at the code's stable address, on that computer's own page.
describe("a Mewla Relay code on Pair a computer, on a Mac and in a browser", () => {
  const thisMac = { expires_at: "2099-01-01T00:00:00Z", daemon_id: "b2".repeat(32), daemon_public_key: "c".repeat(64) };
  const desk = { id: "s1", name: "This Mac", url: "ws://127.0.0.1:9876/ws", daemonId: "b2".repeat(32), daemonPublicKey: "c".repeat(64) };
  const paired = { "mewla:v3:servers": JSON.stringify([desk]), "mewla:v1:current_server_id": "s1", "mewla:onboarded": "true" };
  const keys = nacl.sign.keyPair.fromSeed(new Uint8Array(32).fill(9));
  const relayCode = () => buildLinkPairingTestLink({
    secretKey: keys.secretKey, publicKey: keys.publicKey, enrollmentToken: "2".repeat(64),
    routeId: "3".repeat(32), transportPin: "4".repeat(64), label: "quiet-otter-3f9a", domain: "a.link.test", name: "region-a",
    admissionAlias: "5".repeat(32), expiresAtMs: Date.now() + 3_600_000,
  });
  const tunnels = { "link.start": () => ({ port: 4100, rttMs: 20 }), "link.stop": () => null, "link.events": () => [] };

  async function pairPageOn(platform: "macos" | "web", extra: Record<string, (data: any) => unknown>, network: Record<string, () => { status: number; body: unknown }>) {
    const app = await open("../App.tsx", { host: phone({}, { "app.pairing": () => thisMac, ...extra }), platform, width: 1280, height: 800, storage: paired, network });
    await app.host.send("links.open", { url: "mewla://settings?addServer=1" });
    await app.waitFor("id:pair-link");
    await app.type("id:pair-link", relayCode());
    await app.press("id:pair-link-submit");
    await confirmPairing(app);
    return app;
  }
  const saved = (app: Awaited<ReturnType<typeof open>>) => (JSON.parse(app.storage()["mewla:v3:servers"]!) as { id: string }[]).find((server) => server.id !== "s1");

  test("a Mac pairs through its own pinned tunnel to the code's admission and keeps the route", async () => {
    const relayComputer = testComputer("http://127.0.0.1:4100", 9);
    const app = await pairPageOn("macos", tunnels, { [relayComputer.pairURL]: () => relayComputer.answer() });
    await app.waitUntil(() => Boolean(saved(app)), { timeout: 10_000 });
    expect(app.host.calls().find((call) => call.name === "link.start")?.data).toEqual({
      key: `pair:${"3".repeat(32)}`, host: `${"5".repeat(32)}.a.link.test`, port: 443, pin: "4".repeat(64), mode: "on-demand",
    });
    expect(saved(app)).toMatchObject({ url: "wss://quiet-otter-3f9a.a.link.test/ws", transportKind: "link", transportPin: "4".repeat(64), linkRouteId: "3".repeat(32) });
  }, 20_000);

  test("a browser has no tunnel: it pairs at the code's stable address", async () => {
    const stable = testComputer("https://quiet-otter-3f9a.a.link.test", 9);
    const app = await pairPageOn("web", {}, { [stable.pairURL]: () => stable.answer() });
    await app.waitUntil(() => Boolean(saved(app)) || app.shows("id:pair-issue"), { timeout: 10_000 });
    expect(app.shows("id:pair-issue") ? app.texts().join(" | ") : "").toBe("");
    expect(saved(app)).toMatchObject({ url: "wss://quiet-otter-3f9a.a.link.test/ws", transportKind: "manual" });
    expect(app.host.calls().some((call) => call.name === "link.start")).toBe(false);
  }, 20_000);

  // The real page host (web/host.js) tells the page's origin by `app.origin`; a browser on 11-23 got "couldn't reach"
  // for another computer's code because the app read the page's address where the browser does not keep it.
  test("a browser on another computer's page says so, and sends nothing", async () => {
    const stable = testComputer("https://quiet-otter-3f9a.a.link.test", 9);
    const app = await pairPageOn("web", { "app.origin": () => "https://other-cat-1a2b.a.link.test" }, { [stable.pairURL]: () => stable.answer() });
    await app.waitFor("id:pair-issue", { timeout: 10_000 });
    expect(app.texts().join(" ")).toContain("This page reaches only other-cat-1a2b.a.link.test, the computer it came from. Open https://quiet-otter-3f9a.a.link.test in the browser to use that computer.");
    expect(saved(app)).toBeUndefined();
  }, 20_000);

  test("a browser on the computer's own page pairs at that page's address", async () => {
    const stable = testComputer("https://quiet-otter-3f9a.a.link.test", 9);
    const app = await pairPageOn("web", { "app.origin": () => "https://quiet-otter-3f9a.a.link.test" }, { [stable.pairURL]: () => stable.answer() });
    await app.waitUntil(() => Boolean(saved(app)) || app.shows("id:pair-issue"), { timeout: 10_000 });
    expect(app.shows("id:pair-issue") ? app.texts().join(" | ") : "").toBe("");
    expect(saved(app)).toMatchObject({ url: "wss://quiet-otter-3f9a.a.link.test/ws", transportKind: "manual" });
  }, 20_000);
});
