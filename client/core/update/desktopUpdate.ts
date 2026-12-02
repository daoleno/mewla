import {
  AUTO_CHECK_INTERVAL_MS,
  type AndroidUpdateArtifact,
  type AppUpdateState,
  isNewerVersion,
  shouldCheckForUpdate,
} from "./appUpdate";

/**
 * Mewla for Mac's own update. Since 0.4.40 This Mac's daemon updates the whole app by itself (daemon/macupdate): it
 * reads the same signed `latest.json`, installs the new `.app` at a quiet moment and puts the old one back if the new
 * one does not come up, whether or not this window is open. The window then only follows: it shows the update as
 * `ready` (the Update button asks the daemon to install now) and, once the daemon runs a newer Mewla than this window,
 * starts again as the new app while the person is not using it.
 *
 * Whoever replaced the app on disk (This Mac's daemon, another instance's updater, a copy dragged in), a window still
 * running the app it replaced is stale: it never installs anything itself (NSH's updater would act on the app moved
 * aside), its Update starts it again as the app now installed, and it starts again by itself while not in use. Never a
 * window whose Update has nothing to install (the owner's MacBook, 12-01: a 0.4.38 window on a moved-aside app for 7 h).
 *
 * With a daemon that does not update the app (stopped, or older), NSH's updater does it the way desktop apps do:
 * downloads the newer `.app` and stages it to replace the app when it quits (`installOnQuit`); the header's Update
 * button, once it is `ready`, installs it now and starts the new app. The states are the app's update states
 * (`AppUpdateState`), so the same row serves every platform; a desktop update has only a version to show, so the
 * artifact's other fields are the ones this installer does not use.
 */

/** How often the Mac app looks for a release: hourly, as its daemon does. */
export const DESKTOP_CHECK_INTERVAL_MS = 60 * 60 * 1000;

/** This Mac's daemon, as its update status says: the Mewla it runs, and whether it updates the whole app. */
export interface ThisMacUpdates {
  version: string;
  updatesApp: boolean;
  /** The version its last update failed on, and whether it failed to start (never tried again) or to install. */
  failedVersion?: string;
  failedToStart?: boolean;
}

/** This Mac's daemon has not answered for this long: it is taken as stopped, and the app updates itself. */
export const THIS_MAC_UNKNOWN_MS = 10 * 60 * 1000;
/** A release the daemon has not installed this long after the window saw it: the app installs it itself. */
export const DAEMON_INSTALL_GRACE_MS = 3 * 60 * 60 * 1000;

/** Who installs an offered release: This Mac's daemon, the app's own updater, nobody (it failed to start), or not yet known. */
type Installer = "daemon" | "app" | "none" | "unknown";

/** A newer version of the app, as NSH's `checkForUpdate` answers. */
export interface DesktopUpdateFound {
  version: string;
  /** Whether this install can be replaced by the updater (an app in /Applications can; one run from a disk image cannot). */
  canInstall: boolean;
  /** Where the person gets it by hand when `canInstall` is false. */
  url: string;
}

/** What the controller needs of the host: NSH's `nsh/updater` in the app, a fake in tests. */
export interface DesktopUpdater {
  /** The version this app was packaged as; null when it has no update source (Mewla Dev, a development run). */
  installedVersion(): string | null;
  check(): Promise<DesktopUpdateFound | null>;
  download(onProgress: (progress: { received: number; total?: number | null }) => void): Promise<void>;
  /** The downloaded update replaces the app when it quits (the next start opens the new one); settles once it waits. */
  installOnQuit(): Promise<void>;
  /** The app quits and the new one starts, so this settles only on failure. */
  installAndRestart(): Promise<void>;
  openUrl(url: string): Promise<boolean>;
  now(): number;
  warn?(message: string, error?: unknown): void;
  /** This Mac's daemon's update status; null when it does not answer. */
  thisMac?(): Promise<ThisMacUpdates | null>;
  /** Asks This Mac's daemon to install its waiting update now. */
  installByDaemon?(): Promise<void>;
  /** The person is using the app now (it is the active app). */
  active?(): boolean;
  /**
   * Starts the app again from the installed bundle as `version`, in the background, and this window quits; false when
   * it chose not to: it just did for that version, unless `force` (the person pressed Update, or the app on disk is
   * not this window's, which a new start cannot repeat).
   */
  relaunch?(version: string, force: boolean): Promise<boolean>;
  /** The app on disk is no longer this window's (an update replaced it), with the version there; null while it is. */
  replaced?(): Promise<{ version: string | null } | null>;
  /** A line for the app's log: what the window waits for. */
  note?(message: string): void;
}

/** The update as a row shows it: the version, and the fields an installer of another platform needs left empty. */
export function desktopArtifact(version: string, url = ""): AndroidUpdateArtifact {
  return { version, versionCode: 0, fileName: "", url, sha256: "", size: 0 };
}

/** The header's Update button: the update waits downloaded (a click restarts into it), or its install failed (a click tries again). */
export function desktopUpdateButton(state: AppUpdateState): boolean {
  return state.kind === "ready" || state.kind === "failed";
}

/**
 * The updater reads `releases/latest/download/latest.json`; a release published without the Mac files answers that with
 * `HTTP 404`, and NSH rejects as "<manifest url>: HTTP 404". That is "no update here", not a failed check (a manifest
 * without its signature, `latest.json.sig: HTTP 404`, is a broken release and stays one).
 */
export function isNoMacFiles(error: unknown): boolean {
  const message = error instanceof Error ? error.message : String(error);
  return /\/latest\.json: HTTP 404\b/.test(message);
}

/**
 * The same owner the app has on Android (`AppUpdateController`): checks at launch and on return to the foreground, at
 * most every six hours, and on a tap of the row. A newer release downloads at once and waits for the app's quit
 * (`ready`); the Update button restarts into it now. A failed download is tried again at the next check's time.
 */
export class DesktopUpdateController {
  private current: AppUpdateState = { kind: "hidden" };
  private installed: string | null = null;
  private lastCheckAt = 0;
  private started: Promise<void> | null = null;
  private found: DesktopUpdateFound | null = null;
  /** The update is downloaded and waits for the app's quit. */
  private staged = false;
  private restarting = false;
  private failedAt = 0;
  /** This Mac's daemon updates the app: nothing is downloaded or staged here. */
  private daemonOwns = false;
  /** The newer release the window offers and has not settled who installs (`decide`). */
  private offered: AndroidUpdateArtifact | null = null;
  /** When this window first saw each release, for the daemon's grace. */
  private readonly seenAt = new Map<string, number>();
  /** Since when This Mac's daemon has not answered; 0 while it does. */
  private unknownSince = 0;
  /** The person pressed Update: the window starts again as soon as the new app runs, in use or not. */
  private relaunchWanted = false;
  private relaunchedFor: string | null = null;
  private waitingFor: string | null = null;
  /** The version of the app that replaced this window's on disk; null while it is this window's own. */
  private replacement: string | null = null;
  private readonly listeners = new Set<(state: AppUpdateState) => void>();

  constructor(private readonly deps: DesktopUpdater) {}

  get state(): AppUpdateState {
    return this.current;
  }

  subscribe(listener: (state: AppUpdateState) => void): () => void {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  }

  /** Learns whether this build has an update source, then checks once; later calls wait for the same start. */
  start(): Promise<void> {
    this.started ??= (async () => {
      this.installed = this.deps.installedVersion();
      if (!this.installed) return;
      this.set({ kind: "idle" });
      await this.check();
    })();
    return this.started;
  }

  async foreground(): Promise<void> {
    await this.started;
    if (!this.installed || this.replacement !== null) return;
    const state = this.current;
    // A download that failed is tried again when a check would be due, as the next check is.
    if (state.kind === "failed") {
      if (!this.staged && this.deps.now() - this.failedAt >= AUTO_CHECK_INTERVAL_MS) await this.stage(state.update);
      return;
    }
    await this.check();
  }

  /** The row's tap or button: Update (restart into the downloaded app), Retry, or check again. */
  async press(): Promise<void> {
    // A stale window's Update: it starts again as the app now installed, at once (never NSH's install).
    if (this.replacement !== null) {
      this.relaunchWanted = true;
      return this.relaunchAs(this.replacement, true, true);
    }
    const state = this.current;
    switch (state.kind) {
      case "current":
      case "checkFailed":
        return this.check(true);
      case "available":
        // An install the updater cannot make (the app runs from a disk image): the release page, by hand.
        return this.openRelease();
      case "failed":
        if (this.daemonOwns) return this.installByDaemon(state.update);
        if (!this.staged) await this.stage(state.update);
        if (this.staged) await this.restart(state.update);
        return;
      case "ready":
        return this.daemonOwns ? this.installByDaemon(state.update) : this.restart(state.update);
    }
  }

  /**
   * Called every minute: once This Mac's daemon runs a newer Mewla than this window, the app on disk has been
   * replaced, and the window starts again as the new app: at once when the person asked for the update, otherwise
   * while they are not using it. Once per version.
   */
  async follow(): Promise<void> {
    await this.started;
    if (!this.installed) return;
    // The app on disk replaced this window's: by the file, whether or not This Mac's daemon answers.
    const replaced = this.deps.replaced ? await this.deps.replaced().catch(() => null) : null;
    if (replaced) return this.handOver(replaced.version ?? this.installed);
    if (this.replacement !== null) {
      // The app this window runs is back (the daemon's guard put it back): it is current again.
      this.replacement = null;
      this.set({ kind: "idle" });
      await this.check(true);
    }
    await this.decide();
    const mac = await this.readThisMac();
    if (!mac || !isNewerVersion(mac.version, this.installed)) return;
    await this.relaunchAs(mac.version, false, false);
  }

  /**
   * This window's app was replaced on disk by `version`: the row offers it (the Update button starts the window again
   * as it), whatever was found or staged before is dropped, and the window starts again as it while not in use.
   */
  private async handOver(version: string): Promise<void> {
    if (this.replacement !== version) {
      this.replacement = version;
      this.offered = null;
      this.staged = false;
      this.daemonOwns = false;
      this.set({ kind: "ready", update: desktopArtifact(version), fileName: "" });
    }
    await this.relaunchAs(version, false, true);
  }

  /**
   * Starts the window again as the installed app `version`: when asked, or while the person is not using it; once per
   * version. `replaced`: the app on disk is not this window's (no new start can be).
   */
  private async relaunchAs(version: string, asked: boolean, replaced: boolean): Promise<void> {
    if (!this.deps.relaunch) return;
    if (!asked && this.relaunchedFor === version) return;
    if (!asked && !this.relaunchWanted && this.deps.active?.()) {
      if (this.waitingFor !== version) this.deps.note?.(`Mewla ${version} is installed; this window is in use, so it starts again as it once it is not`);
      this.waitingFor = version;
      return;
    }
    this.relaunchedFor = version;
    try {
      if (!(await this.deps.relaunch(version, asked || replaced))) this.warn("relaunch skipped", `already started again for ${version}`);
    } catch (error) {
      this.relaunchedFor = null;
      this.warn("relaunch failed", error);
    }
  }

  private async readThisMac(): Promise<ThisMacUpdates | null> {
    if (!this.deps.thisMac) return null;
    const mac = await this.deps.thisMac().catch(() => null);
    if (mac) this.unknownSince = 0;
    else if (!this.unknownSince) this.unknownSince = this.deps.now();
    return mac;
  }

  /**
   * Who installs `version`. This Mac's daemon, when it updates the app, has not failed to install this version and
   * has not let it wait past the grace; the app's own updater when the daemon does not update it, could not install
   * it, or has not answered for a while (stopped). Nobody when the version failed to start: it is not offered.
   * Unknown while the daemon has not answered yet (the app and the daemon start together at login): staging then
   * could put this download over a newer app the daemon installs meanwhile.
   */
  private async installer(version: string): Promise<Installer> {
    if (!this.deps.thisMac || !this.deps.installByDaemon) return "app";
    const now = this.deps.now();
    if (!this.seenAt.has(version)) this.seenAt.set(version, now);
    const mac = await this.readThisMac();
    if (!mac) return now - this.unknownSince >= THIS_MAC_UNKNOWN_MS ? "app" : "unknown";
    if (!mac.updatesApp) return "app";
    if (mac.failedVersion === version) return mac.failedToStart ? "none" : "app";
    if (now - (this.seenAt.get(version) ?? now) >= DAEMON_INSTALL_GRACE_MS && isNewerVersion(version, mac.version)) return "app";
    return "daemon";
  }

  /** Settles who installs the offered release, once known: `ready` for the daemon, staged for the app's quit. */
  private async decide(): Promise<void> {
    const update = this.offered;
    if (!update || this.staged || this.restarting || this.replacement !== null) return;
    const installer = await this.installer(update.version);
    switch (installer) {
      case "unknown":
        return;
      case "none":
        this.offered = null;
        this.daemonOwns = false;
        this.set({ kind: "current" });
        return;
      case "daemon":
        this.daemonOwns = true;
        if (this.current.kind !== "ready" && this.current.kind !== "failed") this.set({ kind: "ready", update, fileName: "" });
        return;
      case "app":
        this.daemonOwns = false;
        if (this.current.kind === "downloading") return;
        await this.stage(update);
        // The person pressed Update for the daemon, which could not: the app's own updater finishes it now.
        if (this.relaunchWanted && this.staged) await this.restart(update);
    }
  }

  /** The Update button while the daemon owns the update: it installs now, and the window follows it. */
  private async installByDaemon(update: AndroidUpdateArtifact): Promise<void> {
    if (this.restarting) return;
    this.restarting = true;
    this.relaunchWanted = true;
    try {
      await this.deps.installByDaemon?.();
      if (this.current.kind === "failed") this.set({ kind: "ready", update, fileName: "" });
    } catch (error) {
      this.relaunchWanted = false;
      this.fail(update, "update failed", error);
    } finally {
      this.restarting = false;
    }
  }

  async check(manual = false): Promise<void> {
    if (!this.installed || this.replacement !== null) return;
    if (!shouldCheckForUpdate(this.current, this.lastCheckAt, this.deps.now(), manual, DESKTOP_CHECK_INTERVAL_MS)) return;
    this.lastCheckAt = this.deps.now();
    this.set({ kind: "checking" });
    try {
      const found = await this.deps.check();
      // Replaced meanwhile: the row is the hand-over's.
      if (this.replacement !== null) return;
      this.found = found;
      this.offered = null;
      if (!found || !isNewerVersion(found.version, this.installed)) {
        this.set({ kind: "current" });
        return;
      }
      const update = desktopArtifact(found.version, found.url);
      // An app the updater cannot replace (run from a disk image) only offers the release page.
      if (!found.canInstall) {
        this.set({ kind: "available", update });
        return;
      }
      // The daemon installs it at a quiet moment and the button asks it to now; the app's own updater stages it for
      // the quit only when the daemon does not (decide). Until that is known the row stays checking.
      this.offered = update;
      await this.decide();
    } catch (error) {
      // The latest release has no Mac files (no manifest to read): that is no update, not a fault.
      if (isNoMacFiles(error)) {
        this.found = null;
        this.set({ kind: "current" });
        return;
      }
      // No network, or a manifest that is not acceptable: said in the log, and the row offers to try again.
      this.warn("check failed", error);
      this.set({ kind: "checkFailed" });
    }
  }

  /** Downloads the update and stages it for the app's quit; `ready` once it waits. */
  private async stage(update: AndroidUpdateArtifact): Promise<void> {
    if (this.replacement !== null) return;
    this.staged = false;
    this.set({ kind: "downloading", update, progress: 0 });
    try {
      await this.deps.download(({ received, total }) => {
        if (this.current.kind === "downloading" && total && total > 0) this.set({ kind: "downloading", update, progress: Math.min(received / total, 1) });
      });
      await this.deps.installOnQuit();
      // Replaced meanwhile: what was staged is dropped as the window hands over (client/macos `app.relaunch`).
      if (this.replacement !== null) return;
      this.staged = true;
      this.set({ kind: "ready", update, fileName: "" });
    } catch (error) {
      this.fail(update, "update failed", error);
    }
  }

  /** The app quits and starts again as the new one: this settles only when it could not. */
  private async restart(update: AndroidUpdateArtifact): Promise<void> {
    if (this.restarting) return;
    this.restarting = true;
    try {
      await this.deps.installAndRestart();
    } catch (error) {
      this.fail(update, "restart failed", error);
    } finally {
      this.restarting = false;
    }
  }

  private async openRelease(): Promise<void> {
    const found = this.found;
    if (found) await this.deps.openUrl(found.url).catch((error) => this.warn("couldn't open the release", error));
  }

  private fail(update: AndroidUpdateArtifact, what: string, error: unknown): void {
    this.warn(what, error);
    this.failedAt = this.deps.now();
    this.set({ kind: "failed", update, message: error instanceof Error ? error.message : String(error) });
  }

  private set(next: AppUpdateState): void {
    this.current = next;
    for (const listener of this.listeners) listener(next);
  }

  private warn(message: string, error: unknown): void {
    this.deps.warn?.(`[app-update] ${message}`, error);
  }
}
