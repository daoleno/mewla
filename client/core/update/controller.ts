import {
  AUTO_CHECK_INTERVAL_MS,
  type AndroidUpdateArtifact,
  type AppUpdateState,
  initialUpdateState,
  type PlayStatus,
  playStateOf,
  installedBuild,
  isNewerTestFlightBuild,
  isNewerVersion,
  publicKeyFromPKIX,
  releaseChannel,
  resolveDistributionChannel,
  shouldCheckForUpdate,
  updateOnOffer,
  type TestFlightBuild,
  testFlightManifestUrl,
  testFlightUrls,
  UPDATE_PUBLIC_KEY_PKIX,
  type UpdateHostInfo,
  verifyAndroidUpdateManifest,
  verifyTestFlightManifest,
  versionOfCode,
} from "./appUpdate";

export interface DownloadRequest {
  url: string;
  fileName: string;
  sha256: string;
  size: number;
}

export interface DownloadProgress {
  received: number;
  total: number;
}

/** The Android host's installer (`update.*` of the GitHub APK). */
export interface AppInstaller {
  /** Downloads into the app's cache and keeps the file only when its size and SHA-256 match. */
  download(request: DownloadRequest): Promise<{ fileName: string }>;
  /** Listens to the download's progress until the returned function is called. */
  onProgress(listener: (progress: DownloadProgress) => void): () => void;
  canInstall(): Promise<boolean>;
  openInstallSettings(): Promise<void>;
  install(fileName: string): Promise<void>;
}

/** The Play host's In-App Updates (`update.play.*` of the Play build): Play downloads and installs, the app asks. */
export interface PlayUpdater {
  /** Where Play's update stands now. Rejects when Play cannot be asked (offline, Play Store busy). */
  check(): Promise<PlayStatus>;
  /** Starts the flexible download (Play asks the person once); answers once the person has, then `onStatus` follows it. */
  start(): Promise<PlayStatus>;
  /** Installs the downloaded update and starts the app again; the person pressed "Restart to update". */
  complete(): Promise<void>;
  /** Listens to Play's install status (download progress, downloaded, failed) until the returned function is called. */
  onStatus(listener: (status: PlayStatus) => void): () => void;
}

export interface AppUpdateDeps {
  platform: string;
  /** What the host says about this binary; null (or a rejection) where it has no `update.*`. */
  info(): Promise<UpdateHostInfo | null>;
  /** Android only; null elsewhere. */
  installer: AppInstaller | null;
  /** The Play build's In-App Updates; null on every other build. */
  play?: PlayUpdater | null;
  fetchBytes(url: string): Promise<Uint8Array>;
  /** Opens a URL outside the app: whether something opened it. */
  openUrl(url: string): Promise<boolean>;
  now(): number;
  /** The newest code of the app here, running or waiting (OTA, packageUpdate.ts): an app update that is no newer brings nothing. */
  code?(): Promise<{ version: string; build: number } | null>;
  /** The release key; the real one unless a test signs its own manifests. */
  publicKey?: Uint8Array;
  warn?(message: string, error?: unknown): void;
}

/**
 * The app's one update owner, so a download keeps going while Settings is closed.
 * Checks run on their own (launch, return to the foreground, at most once an
 * hour) and on a tap of the About row; only a newer release makes it pending.
 */
export class AppUpdateController {
  private current: AppUpdateState = { kind: "hidden" };
  private info: UpdateHostInfo | null = null;
  private code: { version: string; build: number } | null = null;
  private lastCheckAt = 0;
  /** Play's own dialog is open (`update.play.start` has not answered): what Play says now is not the person's answer yet. */
  private starting = false;
  private started: Promise<void> | null = null;
  private readonly listeners = new Set<(state: AppUpdateState) => void>();
  private readonly publicKey: Uint8Array;

  constructor(private readonly deps: AppUpdateDeps) {
    this.publicKey = deps.publicKey ?? publicKeyFromPKIX(UPDATE_PUBLIC_KEY_PKIX);
  }

  get state(): AppUpdateState {
    return this.current;
  }

  subscribe(listener: (state: AppUpdateState) => void): () => void {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  }

  /** Learns what this build is, then checks once; later calls wait for the same start. */
  start(): Promise<void> {
    this.started ??= (async () => {
      this.info = await this.deps.info().catch(() => null);
      this.set(initialUpdateState(this.deps.platform, this.info));
      if (this.channel() === "play-store" && this.current.kind !== "hidden") this.deps.play?.onStatus((status) => this.playStatus(status));
      await this.check();
    })();
    return this.started;
  }

  /** The app came back to the foreground: finish an install the person just allowed, else check when due. */
  async foreground(): Promise<void> {
    await this.started;
    const state = this.current;
    // Play's download goes on while the app is away: what it says now, whatever the hour says.
    if (this.playing(state)) return this.starting ? undefined : this.refreshPlay();
    if (state.kind === "needsPermission") {
      if (await this.canInstall()) await this.install(state.update, state.fileName);
      return;
    }
    await this.check();
  }

  /** The About row's tap or button. */
  async press(): Promise<void> {
    const state = this.current;
    switch (state.kind) {
      case "current":
      case "checkFailed":
        return this.check(true);
      case "testflightAvailable":
        return this.openTestFlight(state.update);
      case "available":
      case "failed":
        return this.download(state.update);
      case "needsPermission":
      case "ready":
        return this.install(state.update, state.fileName);
      case "playAvailable":
      case "playFailed":
        return this.startPlay(state.update.versionCode);
      case "playDownloaded":
        return this.completePlay(state.update.versionCode);
    }
  }

  async check(manual = false): Promise<void> {
    // A failed automatic check waits for the next scheduled one, like a successful one.
    // What is on offer stays in sight while a newer one is looked for, and when that look fails.
    const offered = updateOnOffer(this.current) ? this.current : null;
    const due = offered ? !manual && this.deps.now() - this.lastCheckAt >= AUTO_CHECK_INTERVAL_MS : shouldCheckForUpdate(this.current, this.lastCheckAt, this.deps.now(), manual);
    if (!due) return;
    this.lastCheckAt = this.deps.now();
    if (!offered) this.set({ kind: "checking" });
    try {
      this.code = (await this.deps.code?.()) ?? null;
      // The person started the update on offer meanwhile: that goes on.
      const taken = () => offered !== null && this.current !== offered;
      if (this.channel() === "play-store") {
        this.playStatus(await this.play().check());
        return;
      }
      if (this.channel() === "testflight") {
        const build = await this.newerTestFlightBuild();
        if (taken()) return;
        this.set(build ? { kind: "testflightAvailable", update: build } : { kind: "current" });
        return;
      }
      const update = await this.latestAndroidUpdate();
      if (taken()) return;
      const installed = this.info?.version ?? "";
      const newer = update && isNewerVersion(update.version, installed) && !(this.code && !isNewerVersion(update.version, this.code.version));
      this.set(newer ? { kind: "available", update } : { kind: "current" });
    } catch (error) {
      this.warn("check failed", error);
      if (!offered) this.set({ kind: "checkFailed" });
    }
  }

  private play(): PlayUpdater {
    const play = this.deps.play;
    if (!play) throw new Error("Google Play can't be asked.");
    return play;
  }

  /** A state of Play's own: its download or install is the host's, so the app only follows it. */
  private playing(state: AppUpdateState): boolean {
    return state.kind === "playAvailable" || state.kind === "playDownloading" || state.kind === "playDownloaded" || state.kind === "playFailed";
  }

  private playStatus(status: PlayStatus): void {
    // A release whose code already runs here, or waits, over the air: Play has nothing new.
    if (status.status === "available" && this.code && typeof status.versionCode === "number" && status.versionCode <= this.code.build) return this.set({ kind: "current" });
    this.set(playStateOf(status, this.current));
  }

  /** The resume: Play's status as it is now (a download that finished in the background shows as downloaded). */
  private async refreshPlay(): Promise<void> {
    try {
      this.playStatus(await this.play().check());
    } catch (error) {
      // What the app knew stays: Play was busy, not saying anything new.
      this.warn("refresh failed", error);
    }
  }

  private async startPlay(versionCode: number): Promise<void> {
    const update = { versionCode, version: versionOfCode(versionCode) ?? String(versionCode) };
    this.set({ kind: "playDownloading", update, progress: 0 });
    this.starting = true;
    try {
      this.playStatus(await this.play().start());
    } catch (error) {
      this.warn("update failed", error);
      this.set({ kind: "playFailed", update, message: messageOf(error) });
    } finally {
      this.starting = false;
    }
  }

  private async completePlay(versionCode: number): Promise<void> {
    try {
      // The app starts again as the new version: this call may never answer.
      await this.play().complete();
    } catch (error) {
      this.warn("restart failed", error);
      this.set({ kind: "playFailed", update: { versionCode, version: versionOfCode(versionCode) ?? String(versionCode) }, message: messageOf(error) });
    }
  }

  private channel() {
    return resolveDistributionChannel(this.deps.platform, this.info?.distribution);
  }

  private async latestAndroidUpdate(): Promise<AndroidUpdateArtifact | null> {
    const channel = releaseChannel(this.info);
    const [manifest, signature] = await Promise.all([
      this.deps.fetchBytes(channel.manifest),
      this.deps.fetchBytes(channel.signature),
    ]);
    // A test channel's key comes with its build; every other build trusts only the release key.
    const key = this.info?.releases && this.info.publicKey && !this.deps.publicKey ? publicKeyFromPKIX(this.info.publicKey) : this.publicKey;
    return verifyAndroidUpdateManifest(manifest, signature, key, channel.releases);
  }

  /** The newest TestFlight build testers can install, or null when it isn't newer than this one. */
  private async newerTestFlightBuild(): Promise<TestFlightBuild | null> {
    const installed = installedBuild(this.info?.version ?? "", this.info?.build);
    if (!installed) return null;
    const manifestUrl = testFlightManifestUrl(this.info?.appId ?? "");
    const [manifest, signature] = await Promise.all([this.deps.fetchBytes(manifestUrl), this.deps.fetchBytes(`${manifestUrl}.sig`)]);
    const build = await verifyTestFlightManifest(manifest, signature, this.info?.appId ?? "", this.publicKey);
    return isNewerTestFlightBuild(build, installed) && build.buildNumber > (this.code?.build ?? 0) ? build : null;
  }

  private async openTestFlight(build: TestFlightBuild): Promise<void> {
    for (const url of testFlightUrls(build)) {
      try {
        if (await this.deps.openUrl(url)) return;
      } catch (error) {
        this.warn(`couldn't open ${url}`, error);
      }
    }
  }

  private async download(update: AndroidUpdateArtifact): Promise<void> {
    const installer = this.deps.installer;
    if (!installer) return;
    this.set({ kind: "downloading", update, progress: 0 });
    const stop = installer.onProgress(({ received, total }) => {
      if (this.current.kind === "downloading" && total > 0) {
        this.set({ kind: "downloading", update, progress: Math.min(received / total, 1) });
      }
    });
    try {
      const { fileName } = await installer.download({
        url: update.url,
        fileName: update.fileName,
        sha256: update.sha256,
        size: update.size,
      });
      stop();
      await this.install(update, fileName);
    } catch (error) {
      this.warn("download failed", error);
      this.set({ kind: "failed", update, message: messageOf(error) });
    } finally {
      stop();
    }
  }

  private async install(update: AndroidUpdateArtifact, fileName: string): Promise<void> {
    const installer = this.deps.installer;
    if (!installer) return;
    try {
      if (!(await installer.canInstall())) {
        // Android asks once per app; we pick up again when the person comes back.
        this.set({ kind: "needsPermission", update, fileName });
        await installer.openInstallSettings();
        return;
      }
      // The installer may be dismissed; the row then offers to open it again.
      this.set({ kind: "ready", update, fileName });
      await installer.install(fileName);
    } catch (error) {
      this.warn("install failed", error);
      this.set({ kind: "failed", update, message: messageOf(error) });
    }
  }

  private canInstall(): Promise<boolean> {
    return this.deps.installer?.canInstall().catch(() => false) ?? Promise.resolve(false);
  }

  private set(next: AppUpdateState): void {
    this.current = next;
    for (const listener of this.listeners) listener(next);
  }

  private warn(message: string, error: unknown): void {
    this.deps.warn?.(`[app-update] ${message}`, error);
  }
}

function messageOf(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
