import { type Accessor, computed, effect, host, openUrl, platform, signal, lifecycle, Storage, untracked } from "nsh";
import { Application, Window } from "nsh/desktop";
import { checkForUpdate, downloadUpdate, installAndRestart, installOnQuit, shellInfo } from "nsh/updater";
import { appUpdatePending, updateStateWith, type AppUpdateState, type PlayStatus, type UpdateHostInfo } from "../../core/update/appUpdate";
import { DesktopUpdateController, desktopUpdateButton, type DesktopUpdater } from "../../core/update/desktopUpdate";
import { getDaemonUpdate, installDaemonUpdate } from "../../core/settings/computer";
import { isMacApp } from "../mac/app";
import { isThisMac } from "../mac/local";
import { servers } from "../session";
import { checkMoved } from "./moved";
import { checkPackages, newestCode, packageState, restartIntoPackage, startPackageUpdates } from "./packageUpdate";
import { AppUpdateController, type AppInstaller, type AppUpdateDeps, type DownloadProgress, type DownloadRequest, type PlayUpdater } from "../../core/update/controller";

/**
 * The app's own update, one owner for the whole app (a download keeps going while
 * Settings is closed): the GitHub APK downloads and installs the signed release,
 * the Play build asks Google Play (In-App Updates: Play downloads, the person restarts into it),
 * a TestFlight build opens TestFlight, every other build shows nothing.
 *
 * Host calls (`update.*`, only where the build can update): `update.info` →
 * {distribution, appId, version, build, arm64?}; Android's GitHub APK also has
 * `update.download` {url, fileName, sha256, size} → {fileName} with the event
 * `update.progress` {received, total}, `update.canInstall`, `update.openInstallSettings`,
 * `update.install` {fileName}; the Play build has `update.play.check` / `update.play.start` → PlayStatus (`start`
 * answers once the person has answered Play's own dialog), `update.play.complete` (installs and starts the app again;
 * only the person's "Restart to update" calls it) and the event `update.play` PlayStatus (download progress,
 * downloaded, failed). A failing `update.info` (the web) hides it.
 *
 * Mewla for Mac updates by NSH's own updater (`nsh/updater`), the way desktop apps do: a newer release downloads on
 * its own and is staged to replace the whole app (its daemon and CLI inside) when the app quits; the header's Update
 * button (`UpdateButton`) installs it now and starts the new app. The release names that source in its
 * nsh-updater.json (client/macos/package.sh), Mewla Dev has none and shows nothing.
 */
export interface AppUpdate {
  state: Accessor<AppUpdateState>;
  /** A newer release waits: the dot on the way into Settings. */
  pending: Accessor<boolean>;
  /** Learns what this build is and checks; returning to the foreground checks again when due. Once. */
  start(): void;
  /** The About row's tap or button, and the header's Update button. */
  press(): void;
}

// Progress comes as one host event; it goes to the download that listens now.
let progressListener: ((progress: DownloadProgress) => void) | null = null;
let progressBound = false;
function onProgress(listener: (progress: DownloadProgress) => void): () => void {
  if (!progressBound) {
    progressBound = true;
    host.on<DownloadProgress | null>("update.progress", (data) => {
      if (data && typeof data.received === "number" && typeof data.total === "number") progressListener?.(data);
    });
  }
  progressListener = listener;
  return () => {
    if (progressListener === listener) progressListener = null;
  };
}

const androidInstaller: AppInstaller = {
  // The person waits for it as long as it takes; the host checks size and SHA-256.
  download: (request: DownloadRequest) => host.call<{ fileName: string }>("update.download", request, { timeout: 0 }),
  onProgress,
  canInstall: async () => (await host.call<boolean>("update.canInstall")) === true,
  openInstallSettings: async () => void (await host.call("update.openInstallSettings")),
  install: async (fileName: string) => void (await host.call("update.install", { fileName })),
};

// Play's install status comes as one host event too.
let playListener: ((status: PlayStatus) => void) | null = null;
let playBound = false;

const playUpdater: PlayUpdater = {
  check: () => host.call<PlayStatus>("update.play.check", undefined, { timeout: 30_000 }),
  // The person answers Play's dialog as slowly as they like.
  start: () => host.call<PlayStatus>("update.play.start", undefined, { timeout: 0 }),
  // The app starts again as the new version, so the call may never answer.
  complete: async () => void (await host.call("update.play.complete", undefined, { timeout: 0 })),
  onStatus: (listener) => {
    if (!playBound) {
      playBound = true;
      host.on<PlayStatus | null>("update.play", (data) => {
        if (data && typeof data.status === "string") playListener?.(data);
      });
    }
    playListener = listener;
    return () => {
      if (playListener === listener) playListener = null;
    };
  },
};

async function fetchBytes(url: string): Promise<Uint8Array> {
  const response = await fetch(url, { headers: { Accept: "application/octet-stream" } });
  if (!response.ok) throw new Error(`HTTP ${response.status}`);
  return new Uint8Array(await response.arrayBuffer());
}

function hostDeps(): AppUpdateDeps {
  const hosted = host.available() && (platform.os === "android" || platform.os === "ios");
  return {
    platform: platform.os,
    info: async () => (hosted ? await host.call<UpdateHostInfo>("update.info") : null),
    installer: hosted && platform.os === "android" ? androidInstaller : null,
    // Only the Play build answers `update.play.*`; the controller uses it only where `update.info` says "play-store".
    play: hosted && platform.os === "android" ? playUpdater : null,
    fetchBytes,
    openUrl: async (url) => (await openUrl(url)).opened,
    code: newestCode,
    now: () => Date.now(),
    warn: (message, error) => console.warn(message, error instanceof Error ? error.message : error),
  };
}

/** This Mac's own computer entry: the daemon in this app. */
const thisMacServer = () => servers().find((server) => isThisMac(server)) ?? null;

/** When the window last started again for an update, so one that comes back as the old app cannot loop. */
const RELAUNCHED_KEY = "mewla:v1:mac_relaunched_for";
const RELAUNCH_GAP_MS = 30 * 60 * 1000;

/** The main window is closed (only the menu bar cat): the app started again keeps it closed. */
function mainWindowHidden(): boolean {
  const state = Window.get("main")?.state();
  return Boolean(state && !state.visible && !state.minimized);
}

/**
 * Starts the app again from the installed bundle, in the background, its window as this one's (client/macos main.rs
 * `app.relaunch`), and quits. Unless `force` (the person's Update, or an app on disk that is not this window's), once
 * per version in half an hour, so a daemon's version that the app on disk does not match cannot loop.
 */
async function relaunchInstalled(version: string, force: boolean): Promise<boolean> {
  try {
    const last = JSON.parse((await Storage.getItem(RELAUNCHED_KEY)) ?? "null") as { version: string; at: number } | null;
    if (!force && last && last.version === version && Date.now() - last.at < RELAUNCH_GAP_MS) return false;
    await Storage.setItem(RELAUNCHED_KEY, JSON.stringify({ version, at: Date.now() }));
  } catch {
    // No storage: start again anyway; the version check still holds a loop to once a minute at most.
  }
  const hidden = mainWindowHidden();
  // Not in use (another app in front, or the window covered or hidden): the new window does not take the focus either.
  const inactive = lifecycle() !== "active";
  console.log(`[app-update] the installed Mewla is ${version}: starting the window again as it${hidden ? ", hidden" : ""}${inactive ? ", not in use" : ""}`);
  await host.call("app.relaunch", { hidden, inactive }, { timeout: 10_000 });
  Application.quit();
  return true;
}

/** NSH's updater, as Mewla for Mac's update controller uses it, and This Mac's daemon, which updates the app itself. */
const nshUpdater: DesktopUpdater = {
  installedVersion: () => shellInfo().version ?? null,
  check: async () => {
    const found = await checkForUpdate();
    return found ? { version: found.version, canInstall: found.canInstall, url: found.url } : null;
  },
  download: (onProgress) => downloadUpdate(onProgress),
  installOnQuit: () => installOnQuit(),
  installAndRestart: () => installAndRestart(),
  openUrl: async (url) => (await openUrl(url)).opened,
  now: () => Date.now(),
  warn: (message, error) => console.warn(message, error instanceof Error ? error.message : error),
  thisMac: async () => {
    const server = thisMacServer();
    const status = server ? await getDaemonUpdate(server) : null;
    return status
      ? {
          version: status.version, updatesApp: status.supported, failedVersion: status.failed_version, failedToStart: status.failed_to_start,
          error: status.error, latest: status.latest, staged: status.staged, updating: status.updating, progress: status.progress, installError: status.install_error,
        }
      : null;
  },
  installByDaemon: async () => {
    const server = thisMacServer();
    if (!server) throw new Error("This Mac's Mewla is not running");
    await installDaemonUpdate(server);
  },
  sleep: (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
  active: () => lifecycle() === "active",
  note: (message) => console.log(`[app-update] ${message}`),
  relaunch: (version, force) => relaunchInstalled(version, force),
  // The app on disk is no longer this window's (client/macos instance.rs): it hands over.
  replaced: async () => {
    const answer = await host.call<{ replaced: boolean; version?: string | null }>("app.replaced");
    return answer?.replaced ? { version: answer.version ?? null } : null;
  },
};

/** What the owner needs of either controller. */
interface AppUpdateOwner {
  readonly state: AppUpdateState;
  subscribe(listener: (state: AppUpdateState) => void): () => void;
  start(): Promise<void>;
  foreground(): Promise<void>;
  press(): Promise<void>;
  /** The Mac's minute: the hourly look, then This Mac's daemon, which updates the app (DesktopUpdateController.tick). */
  tick?(): Promise<void>;
}

/** The minute's timer fired this much later than a minute: the Mac slept, and the window looks again as it does on focus. */
const WOKE_AFTER_MS = 3 * 60_000;

/** An update owner; the app has one (`appUpdate`), tests make their own with a key and fetch of theirs. */
export function createAppUpdate(overrides: Partial<AppUpdateDeps> = {}, desktop: DesktopUpdater | null = platform.os === "macos" ? nshUpdater : null): AppUpdate {
  const controller: AppUpdateOwner = desktop ? new DesktopUpdateController(desktop) : new AppUpdateController({ ...hostDeps(), ...overrides });
  const own = signal<AppUpdateState>(controller.state);
  controller.subscribe((next) => own.set(next));
  // A phone's code updates on its own too, over the air (packageUpdate.ts): one row says both.
  const state = desktop ? own : computed(() => updateStateWith(own(), packageState()));
  const pending = computed(() => appUpdatePending(state()));
  let started = false;
  return {
    state,
    pending,
    start() {
      if (started) return;
      started = true;
      void controller.start();
      // Reads only the lifecycle: a state change never starts a check.
      effect(() => {
        if (lifecycle() === "active") void controller.foreground();
      });
      // The Mac's app runs for weeks with its window closed: it looks again by itself (the controller keeps an hour
      // between checks), and each minute follows This Mac's daemon, which updates the app and whose new version the
      // window then starts again as. A minute that came much later is a wake: the window looks as it does on focus.
      if (desktop) {
        let last = Date.now();
        setInterval(() => {
          const now = Date.now();
          const woke = now - last > WOKE_AFTER_MS;
          last = now;
          void (async () => {
            if (woke) await controller.foreground();
            await controller.tick?.();
          })();
        }, 60_000);
      }
    },
    press() {
      const shown = untracked(state);
      if (shown.kind === "packageReady") return restartIntoPackage();
      // A look: the code's package first, so an app update that is no newer than it is not offered.
      if (!desktop && (shown.kind === "current" || shown.kind === "checkFailed")) void checkPackages();
      void controller.press();
    },
  };
}

export const appUpdate = createAppUpdate();

/** This app's update owner for what shows it (Settings, the Update button): the app's own; a test binds one of its own. */
export const appUpdateOwner = signal<AppUpdate>(appUpdate);

export function bindAppUpdate(update: AppUpdate): void {
  appUpdateOwner.set(update);
}

/** A newer release of this app waits, until it is installed: Settings' row carries the dot and the update row sits first. */
export const appUpdateWaiting = computed(() => appUpdateOwner().pending());

/** The header's Update button shows (Mewla for Mac): the update waits downloaded, and a press restarts into it. */
export const appUpdateButton = computed(() => isMacApp() && desktopUpdateButton(appUpdateOwner().state()));

/** Once, at start (App.tsx): checks at launch and when the app comes back (the phone: at most once an hour; the Mac: DesktopUpdateController). */
export function startAppUpdate(): void {
  // First, so the app's own check knows the code that waits.
  startPackageUpdates();
  appUpdate.start();
  void checkMoved();
}
