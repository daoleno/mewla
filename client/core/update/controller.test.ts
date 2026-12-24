import { describe, expect, test } from "bun:test";
import nacl from "../vendor/nacl";
import {
  ANDROID_PACKAGE,
  AUTO_CHECK_INTERVAL_MS,
  LATEST_MANIFEST_URL,
  LATEST_SIGNATURE_URL,
  MANUAL_CHECK_COOLDOWN_MS,
  TESTFLIGHT_MANIFEST_URL,
  TESTFLIGHT_SIGNATURE_URL,
  type UpdateHostInfo,
} from "./appUpdate";
import { AppUpdateController, type AppInstaller, type DownloadProgress, type DownloadRequest, type PlayUpdater } from "./controller";
import type { PlayStatus } from "./appUpdate";

const keys = nacl.sign.keyPair.fromSeed(new Uint8Array(32).fill(3));
const encode = (text: string) => new TextEncoder().encode(text);

function release(version: string) {
  return JSON.stringify({
    schema_version: 2,
    product: "mewla",
    version,
    android: { package: ANDROID_PACKAGE, version_name: version, version_code: 30100 },
    artifacts: [
      { path: `mewla-android-arm64-v${version}.apk`, role: "android_sideload_apk", sha256: "c".repeat(64), size: 1000, abi: "arm64-v8a" },
    ],
  });
}

function testflight(version: string, build: number) {
  return JSON.stringify({
    schema_version: 1,
    product: "mewla",
    platform: "ios",
    distribution: "testflight",
    bundle_identifier: "com.daoleno.mewla.preview",
    marketing_version: version,
    build_number: build,
    app_id: "6790486999",
    public_link: "https://testflight.apple.com/join/nMQheDCE",
  });
}

class FakeInstaller implements AppInstaller {
  allowed = false;
  downloads: DownloadRequest[] = [];
  installs: string[] = [];
  settingsOpened = 0;
  downloadError: Error | null = null;
  private listener: ((progress: DownloadProgress) => void) | null = null;
  private finish: (() => void) | null = null;

  download(request: DownloadRequest) {
    this.downloads.push(request);
    if (this.downloadError) return Promise.reject(this.downloadError);
    return new Promise<{ fileName: string }>((resolve) => {
      this.finish = () => resolve({ fileName: request.fileName });
    });
  }
  progress(received: number, total: number) {
    this.listener?.({ received, total });
  }
  complete() {
    this.finish?.();
  }
  onProgress(listener: (progress: DownloadProgress) => void) {
    this.listener = listener;
    return () => {
      if (this.listener === listener) this.listener = null;
    };
  }
  async canInstall() {
    return this.allowed;
  }
  async openInstallSettings() {
    this.settingsOpened += 1;
  }
  async install(fileName: string) {
    this.installs.push(fileName);
  }
}

function setup(options: { platform?: string; info?: UpdateHostInfo | null; latest?: string; installer?: FakeInstaller | null; testflight?: string; code?: { version: string; build: number } } = {}) {
  let now = 1_000_000;
  const files: Record<string, Uint8Array | Error> = {};
  const publish = (manifestUrl: string, signatureUrl: string, text: string) => {
    files[manifestUrl] = encode(text);
    files[signatureUrl] = nacl.sign.detached(encode(text), keys.secretKey);
  };
  if (options.latest) publish(LATEST_MANIFEST_URL, LATEST_SIGNATURE_URL, release(options.latest));
  if (options.testflight) publish(TESTFLIGHT_MANIFEST_URL, TESTFLIGHT_SIGNATURE_URL, options.testflight);
  const fetched: string[] = [];
  const opened: string[] = [];
  const openable = new Set<string>();
  const installer = options.installer === undefined ? new FakeInstaller() : options.installer;
  const info: UpdateHostInfo | null =
    options.info === undefined ? { distribution: "github-apk", appId: ANDROID_PACKAGE, version: "0.3.0", build: "30000", arm64: true } : options.info;
  const controller = new AppUpdateController({
    platform: options.platform ?? "android",
    info: async () => info,
    installer,
    fetchBytes: async (url) => {
      fetched.push(url);
      const file = files[url];
      if (!file) throw new Error("HTTP 404");
      if (file instanceof Error) throw file;
      return file;
    },
    openUrl: async (url) => {
      opened.push(url);
      return openable.has(url);
    },
    code: async () => options.code ?? null,
    now: () => now,
    publicKey: keys.publicKey,
  });
  return {
    controller,
    installer: installer!,
    files,
    fetched,
    opened,
    openable,
    publish,
    advance: (ms: number) => {
      now += ms;
    },
  };
}

describe("checks", () => {
  test("the same version is up to date; a failed fetch or bad signature is a failed check", async () => {
    expect((await started(setup({ latest: "0.3.0" }))).state).toEqual({ kind: "current" });
    expect((await started(setup({}))).state).toEqual({ kind: "checkFailed" });
    const forged = setup({ latest: "0.3.1" });
    forged.files[LATEST_SIGNATURE_URL] = nacl.sign.detached(encode(release("0.3.1")), nacl.sign.keyPair().secretKey);
    expect((await started(forged)).state).toEqual({ kind: "checkFailed" });
  });

  test("builds that cannot update stay hidden and never fetch", async () => {
    for (const info of [
      null,
      { distribution: "github-apk", appId: "com.daoleno.mewla.preview", version: "0.3.0", build: "30000", arm64: true },
      { distribution: "github-apk", appId: ANDROID_PACKAGE, version: "0.3.0", build: "30000", arm64: false },
    ]) {
      const s = setup({ info, latest: "0.3.1" });
      await s.controller.start();
      expect(s.controller.state).toEqual({ kind: "hidden" });
      await s.controller.press();
      await s.controller.foreground();
      expect(s.fetched).toEqual([]);
    }
  });

  test("the foreground checks at most once an hour; a tap after a three second cooldown", async () => {
    const s = setup({ latest: "0.3.0" });
    await s.controller.start();
    expect(s.fetched).toHaveLength(2);
    s.advance(AUTO_CHECK_INTERVAL_MS - 1);
    await s.controller.foreground();
    expect(s.fetched).toHaveLength(2);
    s.advance(1);
    await s.controller.foreground();
    expect(s.fetched).toHaveLength(4);
    s.advance(MANUAL_CHECK_COOLDOWN_MS - 1);
    await s.controller.press();
    expect(s.fetched).toHaveLength(4);
    s.advance(1);
    await s.controller.press();
    expect(s.fetched).toHaveLength(6);
  });

  test("a release whose code already runs or waits here over the air is no update; a newer one is", async () => {
    expect((await started(setup({ latest: "0.3.2", code: { version: "0.3.2", build: 30299 } }))).state).toEqual({ kind: "current" });
    expect((await started(setup({ latest: "0.3.3", code: { version: "0.3.2", build: 30299 } }))).state).toMatchObject({ kind: "available", update: { version: "0.3.3" } });
  });

  test("a newer release takes the place of one on offer, which stays while it is looked for and when that fails", async () => {
    const s = setup({ latest: "0.3.1" });
    await s.controller.start();
    const seen: string[] = [];
    s.controller.subscribe((state) => seen.push(state.kind));
    s.files[LATEST_MANIFEST_URL] = new Error("offline");
    s.advance(AUTO_CHECK_INTERVAL_MS);
    await s.controller.foreground();
    expect(s.controller.state).toMatchObject({ kind: "available", update: { version: "0.3.1" } });
    s.publish(LATEST_MANIFEST_URL, LATEST_SIGNATURE_URL, release("0.3.2"));
    s.advance(AUTO_CHECK_INTERVAL_MS);
    await s.controller.foreground();
    expect(s.controller.state).toMatchObject({ kind: "available", update: { version: "0.3.2" } });
    expect(new Set(seen)).toEqual(new Set(["available"]));
  });

  test("a failed check is retried by a tap", async () => {
    const s = setup({});
    await s.controller.start();
    expect(s.controller.state.kind).toBe("checkFailed");
    s.publish(LATEST_MANIFEST_URL, LATEST_SIGNATURE_URL, release("0.3.2"));
    s.advance(MANUAL_CHECK_COOLDOWN_MS);
    await s.controller.press();
    expect(s.controller.state).toMatchObject({ kind: "available", update: { version: "0.3.2" } });
  });
});

describe("download and install", () => {
  test("downloads with progress, then hands the verified file to the installer", async () => {
    const s = setup({ latest: "0.3.1" });
    s.installer.allowed = true;
    await s.controller.start();
    const pressed = s.controller.press();
    expect(s.controller.state).toMatchObject({ kind: "downloading", progress: 0 });
    expect(s.installer.downloads).toEqual([
      {
        url: "https://github.com/daoleno/mewla/releases/download/v0.3.1/mewla-android-arm64-v0.3.1.apk",
        fileName: "mewla-android-arm64-v0.3.1.apk",
        sha256: "c".repeat(64),
        size: 1000,
      },
    ]);
    s.installer.progress(426, 1000);
    expect(s.controller.state).toMatchObject({ kind: "downloading", progress: 0.426 });
    s.installer.progress(5000, 1000);
    expect(s.controller.state).toMatchObject({ kind: "downloading", progress: 1 });
    // A second tap while it downloads starts nothing.
    await s.controller.press();
    expect(s.installer.downloads).toHaveLength(1);
    s.installer.complete();
    await pressed;
    expect(s.controller.state).toMatchObject({ kind: "ready", fileName: "mewla-android-arm64-v0.3.1.apk" });
    expect(s.installer.installs).toEqual(["mewla-android-arm64-v0.3.1.apk"]);
    // The installer was dismissed: Install opens it again.
    await s.controller.press();
    expect(s.installer.installs).toHaveLength(2);
  });

  test("asks for app installs, then installs once the person allowed it and came back", async () => {
    const s = setup({ latest: "0.3.1" });
    await s.controller.start();
    const pressed = s.controller.press();
    s.installer.complete();
    await pressed;
    expect(s.controller.state).toMatchObject({ kind: "needsPermission", fileName: "mewla-android-arm64-v0.3.1.apk" });
    expect(s.installer.settingsOpened).toBe(1);
    // Back without allowing: it waits, and does not check.
    await s.controller.foreground();
    expect(s.controller.state.kind).toBe("needsPermission");
    expect(s.installer.installs).toEqual([]);
    // Continue opens the settings again.
    await s.controller.press();
    expect(s.installer.settingsOpened).toBe(2);
    s.installer.allowed = true;
    await s.controller.foreground();
    expect(s.controller.state.kind).toBe("ready");
    expect(s.installer.installs).toEqual(["mewla-android-arm64-v0.3.1.apk"]);
  });

  test("a failed download says so and Retry downloads again", async () => {
    const s = setup({ latest: "0.3.1" });
    await s.controller.start();
    s.installer.downloadError = new Error("Download doesn't match the signed release.");
    await s.controller.press();
    expect(s.controller.state).toMatchObject({ kind: "failed", message: "Download doesn't match the signed release." });
    s.installer.downloadError = null;
    s.installer.allowed = true;
    const retried = s.controller.press();
    expect(s.controller.state.kind).toBe("downloading");
    s.installer.complete();
    await retried;
    expect(s.controller.state.kind).toBe("ready");
    expect(s.installer.downloads).toHaveLength(2);
  });

});

describe("TestFlight", () => {
  const info = { distribution: "testflight", appId: "com.daoleno.mewla.preview", version: "0.3.0", build: "140" };

  test("a newer TestFlight build is announced; Update opens TestFlight's app page, else the invite link", async () => {
    const s = setup({ platform: "ios", info, installer: null, testflight: testflight("0.3.0", 141) });
    await s.controller.start();
    expect(s.controller.state).toMatchObject({ kind: "testflightAvailable", update: { version: "0.3.0", buildNumber: 141 } });
    s.openable.add("https://testflight.apple.com/join/nMQheDCE");
    await s.controller.press();
    expect(s.opened).toEqual(["itms-beta://beta.itunes.apple.com/v1/app/6790486999", "https://testflight.apple.com/join/nMQheDCE"]);
    s.openable.add("itms-beta://beta.itunes.apple.com/v1/app/6790486999");
    await s.controller.press();
    expect(s.opened).toHaveLength(3);
  });

  test("a newer build of the same TestFlight train is announced and an older one is not", async () => {
    // 0.4.9 (40999) runs; TestFlight shows every 0.4.x build as "0.4.9", the build number tells them apart.
    const train = { ...info, version: "0.4.9", build: "40999" };
    const newer = await started(setup({ platform: "ios", info: train, installer: null, testflight: testflight("0.4.10", 41099) }));
    expect(newer.state).toMatchObject({ kind: "testflightAvailable", update: { version: "0.4.10", buildNumber: 41099 } });
    for (const [version, build] of [["0.4.9", 40999], ["0.4.8", 40899]] as const) {
      const older = await started(setup({ platform: "ios", info: train, installer: null, testflight: testflight(version, build) }));
      expect(older.state).toEqual({ kind: "current" });
    }
  });

  test("App Store and local builds show nothing", async () => {
    for (const distribution of ["app-store", "none"]) {
      const s = setup({ platform: "ios", info: { ...info, distribution }, installer: null, testflight: testflight("0.4.0", 1) });
      await s.controller.start();
      expect(s.controller.state).toEqual({ kind: "hidden" });
      expect(s.fetched).toEqual([]);
    }
  });
});

async function started(s: ReturnType<typeof setup>) {
  await s.controller.start();
  return s.controller;
}

describe("a proof build's test channel", () => {
  const channelKeys = nacl.sign.keyPair.fromSeed(new Uint8Array(32).fill(9));
  const pkix = btoa(String.fromCharCode(0x30, 0x2a, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x70, 0x03, 0x21, 0x00, ...channelKeys.publicKey));
  const releases = "http://127.0.0.1:8766/releases";
  const manifestUrl = `${releases}/latest/download/release-manifest.json`;

  function channelController(info: UpdateHostInfo, installer: FakeInstaller) {
    const fetched: string[] = [];
    const controller = new AppUpdateController({
      platform: "android",
      info: async () => info,
      installer,
      fetchBytes: async (url) => {
        fetched.push(url);
        const text = release("0.3.1");
        if (url === manifestUrl) return encode(text);
        if (url === `${manifestUrl}.sig`) return nacl.sign.detached(encode(text), channelKeys.secretKey);
        throw new Error("HTTP 404");
      },
      openUrl: async () => false,
      now: () => 0,
    });
    return { controller, fetched };
  }

  test("is read with its own key, and Update downloads its APK through the one-tap flow", async () => {
    const installer = new FakeInstaller();
    installer.allowed = true;
    const { controller } = channelController({ distribution: "github-apk", appId: ANDROID_PACKAGE, version: "0.3.0", build: "30000", arm64: true, releases, publicKey: pkix }, installer);
    await controller.start();
    expect(controller.state.kind).toBe("available");
    expect(installer.downloads).toEqual([]);
    const pressed = controller.press();
    installer.complete();
    await pressed;
    expect(installer.downloads[0].url).toBe(`${releases}/download/v0.3.1/mewla-android-arm64-v0.3.1.apk`);
    expect(installer.installs).toEqual(["mewla-android-arm64-v0.3.1.apk"]);
  });

  test("a build without one reads only GitHub's release, with the release key", async () => {
    const { controller, fetched } = channelController({ distribution: "github-apk", appId: ANDROID_PACKAGE, version: "0.3.0", build: "30000", arm64: true }, new FakeInstaller());
    await controller.start();
    expect(fetched.sort()).toEqual([LATEST_MANIFEST_URL, LATEST_SIGNATURE_URL].sort());
    expect(controller.state.kind).toBe("checkFailed");
  });
});

describe("Play build", () => {
  class FakePlay implements PlayUpdater {
    status: PlayStatus = { status: "available", versionCode: 46199 };
    afterStart: PlayStatus = { status: "downloading", versionCode: 46199, received: 0, total: 100 };
    checkError: Error | null = null;
    startError: Error | null = null;
    completeError: Error | null = null;
    checks = 0;
    starts = 0;
    completes = 0;
    private listener: ((status: PlayStatus) => void) | null = null;
    async check() {
      this.checks += 1;
      if (this.checkError) throw this.checkError;
      return this.status;
    }
    async start() {
      this.starts += 1;
      if (this.startError) throw this.startError;
      this.status = this.afterStart;
      return this.afterStart;
    }
    async complete() {
      this.completes += 1;
      if (this.completeError) throw this.completeError;
    }
    onStatus(listener: (status: PlayStatus) => void) {
      this.listener = listener;
      return () => void (this.listener = null);
    }
    emit(status: PlayStatus) {
      this.status = status;
      this.listener?.(status);
    }
  }

  function playSetup(options: { play?: FakePlay; distribution?: string } = {}) {
    let now = 1_000_000;
    const play = options.play ?? new FakePlay();
    const controller = new AppUpdateController({
      platform: "android",
      info: async () => ({ distribution: options.distribution ?? "play-store", appId: ANDROID_PACKAGE, version: "0.4.60", build: "46099" }),
      installer: null,
      play,
      fetchBytes: async () => {
        throw new Error("the Play build never fetches a release");
      },
      openUrl: async () => false,
      now: () => now,
    });
    return { controller, play, advance: (ms: number) => void (now += ms) };
  }

  async function playStarted(s: { controller: AppUpdateController }) {
    await s.controller.start();
    return s.controller;
  }

  test("Play's update is offered with its release, and the update flow is Play's: Update, download, Restart to update", async () => {
    const { controller, play } = playSetup();
    await controller.start();
    expect(controller.state).toEqual({ kind: "playAvailable", update: { version: "0.4.61", versionCode: 46199 } });
    await controller.press();
    expect(play.starts).toBe(1);
    expect(controller.state).toMatchObject({ kind: "playDownloading", progress: 0 });
    play.emit({ status: "downloading", versionCode: 46199, received: 60, total: 100 });
    expect(controller.state).toMatchObject({ kind: "playDownloading", progress: 0.6 });
    // Nothing restarts the app until the person presses again.
    play.emit({ status: "downloaded", versionCode: 46199 });
    expect(controller.state.kind).toBe("playDownloaded");
    expect(play.completes).toBe(0);
    await controller.press();
    expect(play.completes).toBe(1);
  });

  test("the person declining Play's dialog is the update again, not a failure; a failed one retries from Play's status", async () => {
    const play = new FakePlay();
    play.afterStart = { status: "available", versionCode: 46199 };
    const { controller } = playSetup({ play });
    await controller.start();
    await controller.press();
    expect(controller.state.kind).toBe("playAvailable");
    play.emit({ status: "failed", versionCode: 46199, message: "Download failed" });
    expect(controller.state).toMatchObject({ kind: "playFailed", message: "Download failed" });
    play.afterStart = { status: "downloaded", versionCode: 46199 };
    await controller.press();
    expect(play.starts).toBe(2);
    expect(controller.state.kind).toBe("playDownloaded");
    play.completeError = new Error("Restart failed");
    await controller.press();
    expect(controller.state).toMatchObject({ kind: "playFailed", message: "Restart failed" });
  });

  test("a start that throws is a failed update with its message", async () => {
    const play = new FakePlay();
    play.startError = new Error("Play is busy");
    const { controller } = playSetup({ play });
    await controller.start();
    await controller.press();
    expect(controller.state).toMatchObject({ kind: "playFailed", message: "Play is busy", update: { version: "0.4.61" } });
  });

  test("no update, an unowned install and a Play that cannot be asked", async () => {
    const none = new FakePlay();
    none.status = { status: "none" };
    expect((await playStarted(playSetup({ play: none }))).state).toEqual({ kind: "current" });
    const sideloaded = new FakePlay();
    sideloaded.status = { status: "unsupported" };
    expect((await playStarted(playSetup({ play: sideloaded }))).state).toEqual({ kind: "hidden" });
    const down = new FakePlay();
    down.checkError = new Error("Play Store is not available");
    expect((await playStarted(playSetup({ play: down }))).state).toEqual({ kind: "checkFailed" });
  });

  test("a download that finished while the app was away shows on return, and a waiting build is read again every time", async () => {
    const { controller, play } = playSetup();
    await controller.start();
    play.status = { status: "downloaded", versionCode: 46199 };
    await controller.foreground();
    expect(controller.state.kind).toBe("playDownloaded");
    expect(play.checks).toBe(2);
    // Play's own failure to answer leaves what the app knew.
    play.checkError = new Error("offline");
    await controller.foreground();
    expect(controller.state.kind).toBe("playDownloaded");
  });

  test("with nothing waiting a return checks at most once an hour", async () => {
    const play = new FakePlay();
    play.status = { status: "none" };
    const { controller, advance } = playSetup({ play });
    await controller.start();
    await controller.foreground();
    expect(play.checks).toBe(1);
    advance(AUTO_CHECK_INTERVAL_MS);
    await controller.foreground();
    expect(play.checks).toBe(2);
    play.status = { status: "available", versionCode: 46199 };
    advance(AUTO_CHECK_INTERVAL_MS);
    await controller.foreground();
    expect(controller.state.kind).toBe("playAvailable");
  });

  test("while Play's dialog is open, coming back from it does not read Play's status over the person's answer", async () => {
    const play = new FakePlay();
    let answer: (status: PlayStatus) => void = () => {};
    play.start = () => new Promise<PlayStatus>((resolve) => (answer = resolve));
    const { controller } = playSetup({ play });
    await controller.start();
    const pressed = controller.press();
    // Play's dialog closes and the app resumes before the host has answered: Play still says "available".
    await controller.foreground();
    expect(play.checks).toBe(1);
    expect(controller.state.kind).toBe("playDownloading");
    answer({ status: "downloading", versionCode: 46199, received: 0, total: 100 });
    await pressed;
    expect(controller.state.kind).toBe("playDownloading");
    await controller.foreground();
    expect(play.checks).toBe(2);
  });
});
