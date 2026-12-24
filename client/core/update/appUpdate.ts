import { ED25519_SIGNATURE_BYTES, ed25519Verify } from "../ed25519";
import { isEarlyVersion, type PackageState } from "./packageUpdate";
import { parseVersion, versionOfCode } from "./version";

/**
 * Build-time distribution channel. GitHub APK builds update themselves from
 * the signed release manifest; TestFlight builds are told when a newer build is
 * installable there and open TestFlight; store builds and "none" (local builds)
 * leave updates to the store and show nothing.
 *
 * The host decides it (`update.info`): Android's GitHub build answers
 * "github-apk" (`-Pmewla.channel=github`), the Play build "play-store" (`-Pmewla.channel=play`: Google Play's
 * In-App Updates, `update.play.*`). iOS answers its `MEWLA_IOS_DISTRIBUTION` build setting.
 */
export type DistributionChannel = "github-apk" | "play-store" | "app-store" | "testflight" | "none";

const CHANNELS: readonly DistributionChannel[] = ["github-apk", "play-store", "app-store", "testflight", "none"];

export const ANDROID_PACKAGE = "ai.mewla";
export const ANDROID_UPDATE_ABI = "arm64-v8a";
export const RELEASES_URL = "https://github.com/daoleno/mewla/releases";
export const LATEST_MANIFEST_URL = `${RELEASES_URL}/latest/download/release-manifest.json`;
export const LATEST_SIGNATURE_URL = `${LATEST_MANIFEST_URL}.sig`;
// The same Ed25519 key the daemon's selfupdate trusts (PKIX, base64).
export const UPDATE_PUBLIC_KEY_PKIX = "MCowBQYDK2VwAyEAD+GvALNRsWlmuB8FL5nwWchsLuXI7tasTGYSqkdabzw=";
const ED25519_PKIX_PREFIX = [0x30, 0x2a, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x70, 0x03, 0x21, 0x00];
const MAX_APK_BYTES = 512 << 20;

// CI publishes this signed file to a rolling release once TestFlight really offers a build
// to testers (not merely once the build uploaded); see .github/workflows/ios-testflight-available.yml.
export const TESTFLIGHT_RELEASE_URL = `${RELEASES_URL}/download/ios-testflight`;
/** The friend team's Preview app reads this one file (every shipped Preview build has it compiled in). */
export const TESTFLIGHT_MANIFEST_URL = `${TESTFLIGHT_RELEASE_URL}/testflight-manifest.json`;
export const TESTFLIGHT_SIGNATURE_URL = `${TESTFLIGHT_MANIFEST_URL}.sig`;
const PREVIEW_BUNDLE_ID = "com.daoleno.mewla.preview";

/** The availability manifest a TestFlight app reads: the Preview's file, every other app its own by bundle id. */
export function testFlightManifestUrl(bundleIdentifier: string): string {
  if (bundleIdentifier === PREVIEW_BUNDLE_ID) return TESTFLIGHT_MANIFEST_URL;
  return `${TESTFLIGHT_RELEASE_URL}/testflight-manifest-${bundleIdentifier}.json`;
}
const TESTFLIGHT_PUBLIC_LINK = /^https:\/\/testflight\.apple\.com\/join\/[A-Za-z0-9]+$/;

/** What the host says about the running binary (`update.info`). */
export interface UpdateHostInfo {
  /** The channel the build was made for (see DistributionChannel). */
  distribution: string;
  /** The Android package / iOS bundle identifier. */
  appId: string;
  /** versionName / CFBundleShortVersionString. */
  version: string;
  /** versionCode / CFBundleVersion. */
  build: string;
  /** Android: whether the device runs arm64-v8a APKs (a test channel's build: always, its APK fits the device). */
  arm64?: boolean;
  /** A proof build's own release channel (`-Pmewla.updateChannel`): its releases URL, in place of GitHub's. */
  releases?: string;
  /** That channel's Ed25519 key (PKIX, base64), in place of the release key. */
  publicKey?: string;
}

/** Where a build's releases are: GitHub's, or a proof build's test channel. */
export function releaseChannel(info: UpdateHostInfo | null): { releases: string; manifest: string; signature: string } {
  const releases = info?.releases && /^(https:\/\/|http:\/\/127\.0\.0\.1:)/.test(info.releases) ? info.releases.replace(/\/$/, "") : RELEASES_URL;
  const manifest = `${releases}/latest/download/release-manifest.json`;
  return { releases, manifest, signature: `${manifest}.sig` };
}

/**
 * The channel a build was made for, applied only on the platform that can honour it.
 * No host answer (the web, a build without the call) is "none".
 */
export function resolveDistributionChannel(platform: string, configured: unknown): DistributionChannel {
  if (typeof configured !== "string" || !(CHANNELS as readonly string[]).includes(configured)) return "none";
  const channel = configured as DistributionChannel;
  if (platform === "android" && (channel === "github-apk" || channel === "play-store")) return channel;
  if (platform === "ios" && (channel === "app-store" || channel === "testflight")) return channel;
  return "none";
}

export { compareVersions, isNewerVersion, parseVersion, versionOfCode } from "./version";

export interface AndroidUpdateArtifact {
  version: string;
  versionCode: number;
  fileName: string;
  url: string;
  sha256: string;
  size: number;
}

export function publicKeyFromPKIX(pkix: string): Uint8Array {
  const der = base64Bytes(pkix);
  if (der.length !== ED25519_PKIX_PREFIX.length + 32 || ED25519_PKIX_PREFIX.some((byte, index) => der[index] !== byte)) {
    throw new Error("Update key is not an Ed25519 public key.");
  }
  return der.slice(ED25519_PKIX_PREFIX.length);
}

function base64Bytes(text: string): Uint8Array {
  const binary = atob(text);
  const bytes = new Uint8Array(binary.length);
  for (let index = 0; index < binary.length; index += 1) bytes[index] = binary.charCodeAt(index);
  return bytes;
}

/**
 * Verify the release manifest signature over its exact bytes, then read the
 * Android sideload APK it vouches for. Throws on anything not trustworthy;
 * null means the release carries no APK (yet), which is not an update.
 */
export async function verifyAndroidUpdateManifest(
  manifestBytes: Uint8Array,
  signature: Uint8Array,
  publicKey: Uint8Array = publicKeyFromPKIX(UPDATE_PUBLIC_KEY_PKIX),
  releases: string = RELEASES_URL,
): Promise<AndroidUpdateArtifact | null> {
  if (signature.length !== ED25519_SIGNATURE_BYTES || !(await ed25519Verify(manifestBytes, signature, publicKey))) {
    throw new Error("Release signature didn't verify.");
  }
  return parseAndroidUpdateManifest(new TextDecoder("utf-8", { fatal: true }).decode(manifestBytes), releases);
}

export function parseAndroidUpdateManifest(text: string, releases: string = RELEASES_URL): AndroidUpdateArtifact | null {
  let manifest: unknown;
  try {
    manifest = JSON.parse(text);
  } catch {
    throw new Error("Release manifest isn't valid JSON.");
  }
  if (!isRecord(manifest) || manifest.schema_version !== 2 || manifest.product !== "mewla") {
    throw new Error("Release manifest isn't supported.");
  }
  const version = manifest.version;
  if (typeof version !== "string" || !parseVersion(version) || version.startsWith("v")) {
    throw new Error("Release manifest has no valid version.");
  }
  const android = manifest.android;
  if (!isRecord(android) || android.package !== ANDROID_PACKAGE || android.version_name !== version) {
    throw new Error("Release manifest doesn't describe this app.");
  }
  const versionCode = android.version_code;
  if (typeof versionCode !== "number" || !Number.isSafeInteger(versionCode) || versionCode < 1) {
    throw new Error("Release manifest has no valid version code.");
  }
  const fileName = `mewla-android-arm64-v${version}.apk`;
  const artifacts: unknown[] = Array.isArray(manifest.artifacts) ? manifest.artifacts : [];
  const artifact = artifacts.find(
    (item): item is Record<string, unknown> =>
      isRecord(item) &&
      item.path === fileName &&
      item.role === "android_sideload_apk" &&
      item.abi === ANDROID_UPDATE_ABI,
  );
  if (!artifact) {
    // Android can attach a few minutes after the desktop archives publish.
    return null;
  }
  const sha256 = artifact.sha256;
  const size = artifact.size;
  if (typeof sha256 !== "string" || !/^[0-9a-f]{64}$/i.test(sha256)) {
    throw new Error("Release APK checksum is invalid.");
  }
  if (typeof size !== "number" || !Number.isSafeInteger(size) || size <= 0 || size > MAX_APK_BYTES) {
    throw new Error("Release APK size is invalid.");
  }
  return {
    version,
    versionCode,
    fileName,
    url: `${releases}/download/v${version}/${fileName}`,
    sha256: sha256.toLowerCase(),
    size,
  };
}

/** The newest build TestFlight offers testers, as the signed manifest vouches for it. */
export interface TestFlightBuild {
  /**
   * The release the build is, X.Y.Z (the manifest's marketing_version, named from the build number by
   * scripts/lib/release_identity.py). Not CFBundleShortVersionString: a Preview build's is its train, 0.4.9 for every 0.4.x.
   */
  version: string;
  buildNumber: number;
  appId: string;
  publicLink?: string;
}

/** What the running iOS binary is: its release (Info.plist MewlaVersion, without -beta.N) and CFBundleVersion. */
export interface InstalledBuild {
  version: string;
  buildNumber: number;
}

/**
 * The running binary's own identity, from `update.info`: the release it is (0.2.88-beta.1 reads as
 * 0.2.88) and its build number. Null when either isn't real (dev builds).
 */
export function installedBuild(appVersion: string, buildNumber: unknown): InstalledBuild | null {
  const version = appVersion.trim().replace(/^v/, "").split(/[-+]/, 1)[0];
  const number = typeof buildNumber === "string" && /^[1-9]\d*$/.test(buildNumber) ? Number(buildNumber) : NaN;
  if (!parseVersion(version) || !Number.isSafeInteger(number)) return null;
  return { version, buildNumber: number };
}

/**
 * Whether TestFlight offers something newer than the running build. The build number decides: every
 * release has a higher one (scripts/lib/release_identity.py, 41099 is 0.4.10), while a Preview build's
 * marketing version stays the train's (0.4.9) for all of them.
 */
export function isNewerTestFlightBuild(candidate: TestFlightBuild, installed: InstalledBuild): boolean {
  return candidate.buildNumber > installed.buildNumber;
}

/**
 * Verify the TestFlight availability manifest signature over its exact bytes, then
 * read the build it names. Throws on anything not trustworthy, including a manifest
 * for another app identity.
 */
export async function verifyTestFlightManifest(
  manifestBytes: Uint8Array,
  signature: Uint8Array,
  bundleIdentifier: string,
  publicKey: Uint8Array = publicKeyFromPKIX(UPDATE_PUBLIC_KEY_PKIX),
): Promise<TestFlightBuild> {
  if (signature.length !== ED25519_SIGNATURE_BYTES || !(await ed25519Verify(manifestBytes, signature, publicKey))) {
    throw new Error("TestFlight signature didn't verify.");
  }
  return parseTestFlightManifest(new TextDecoder("utf-8", { fatal: true }).decode(manifestBytes), bundleIdentifier);
}

export function parseTestFlightManifest(text: string, bundleIdentifier: string): TestFlightBuild {
  let manifest: unknown;
  try {
    manifest = JSON.parse(text);
  } catch {
    throw new Error("TestFlight manifest isn't valid JSON.");
  }
  if (
    !isRecord(manifest) ||
    manifest.schema_version !== 1 ||
    manifest.product !== "mewla" ||
    manifest.platform !== "ios" ||
    manifest.distribution !== "testflight"
  ) {
    throw new Error("TestFlight manifest isn't supported.");
  }
  if (!bundleIdentifier || manifest.bundle_identifier !== bundleIdentifier) {
    throw new Error("TestFlight manifest doesn't describe this app.");
  }
  const version = manifest.marketing_version;
  if (typeof version !== "string" || !/^\d+\.\d+\.\d+$/.test(version) || !parseVersion(version)) {
    throw new Error("TestFlight manifest has no valid version.");
  }
  const buildNumber = manifest.build_number;
  if (typeof buildNumber !== "number" || !Number.isSafeInteger(buildNumber) || buildNumber < 1) {
    throw new Error("TestFlight manifest has no valid build number.");
  }
  const appId = manifest.app_id;
  if (typeof appId !== "string" || !/^[1-9]\d*$/.test(appId)) {
    throw new Error("TestFlight manifest has no valid app id.");
  }
  const publicLink = manifest.public_link;
  if (publicLink !== undefined && (typeof publicLink !== "string" || !TESTFLIGHT_PUBLIC_LINK.test(publicLink))) {
    throw new Error("TestFlight manifest has an invalid link.");
  }
  return { version, buildNumber, appId, ...(publicLink ? { publicLink } : {}) };
}

/** Where the update button goes, best first: the app's own TestFlight page, then the invite link. */
export function testFlightUrls(build: TestFlightBuild): string[] {
  return [
    `itms-beta://beta.itunes.apple.com/v1/app/${build.appId}`,
    build.publicLink ?? "https://testflight.apple.com",
  ];
}

function isRecord(value: unknown): value is Record<string, any> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export type AppUpdateState =
  | { kind: "hidden" }
  | { kind: "idle" }
  | { kind: "checking" }
  | { kind: "current" }
  | { kind: "checkFailed" }
  | { kind: "available"; update: AndroidUpdateArtifact }
  | { kind: "testflightAvailable"; update: TestFlightBuild }
  | { kind: "downloading"; update: AndroidUpdateArtifact; progress: number }
  | { kind: "needsPermission"; update: AndroidUpdateArtifact; fileName: string }
  | { kind: "ready"; update: AndroidUpdateArtifact; fileName: string }
  /** Mewla for Mac: the person pressed Update and This Mac's Mewla installs it now (its download's share, when it has one). */
  | { kind: "installing"; update: AndroidUpdateArtifact; progress?: number }
  | { kind: "failed"; update: AndroidUpdateArtifact; message: string }
  | { kind: "playAvailable"; update: PlayUpdate }
  | { kind: "playDownloading"; update: PlayUpdate; progress: number }
  | { kind: "playDownloaded"; update: PlayUpdate }
  | { kind: "playFailed"; update: PlayUpdate; message: string }
  /** The app's code alone, over the air (packageUpdate.ts): coming in, then waiting for a restart of the app. */
  | { kind: "packageDownloading"; version: string; progress: number }
  | { kind: "packageReady"; update: { version: string } }
  | { kind: "packageRestarting"; version: string };

/**
 * What the update row says, the app's own update (`app`) and its code's package together: a package that waits for a
 * restart is never "Up to date". A whole-app update already under way stays in front; one only on offer gives way to
 * the package, which needs no install (the controller offers none that is not newer than it).
 */
export function updateStateWith(app: AppUpdateState, code: PackageState): AppUpdateState {
  if (app.kind === "downloading" || app.kind === "needsPermission" || app.kind === "ready" || app.kind === "installing" || app.kind === "playDownloading" || app.kind === "playDownloaded") return app;
  switch (code.kind) {
    case "waiting":
      return { kind: "packageReady", update: { version: code.version } };
    case "restarting":
      return { kind: "packageRestarting", version: code.version };
    case "downloading":
      return { kind: "packageDownloading", version: code.version, progress: code.progress };
    case "checking":
      return app.kind === "current" || app.kind === "checkFailed" ? { kind: "checking" } : app;
    case "failed":
      return app.kind === "current" ? { kind: "checkFailed" } : app;
    default:
      return app;
  }
}

/**
 * A newer build Google Play offers (In-App Updates): Play names only its versionCode, the release is what the code
 * stands for (versionOfCode), else the code itself.
 */
export interface PlayUpdate {
  version: string;
  versionCode: number;
}

/**
 * Where Play's flexible update stands, as the Play host says it (`update.play.check`, `update.play.start`, the event
 * `update.play`). "unsupported" is a build Play does not own (sideloaded, a preview or debug identity, no Play Store).
 */
export interface PlayStatus {
  status: "none" | "available" | "downloading" | "downloaded" | "failed" | "unsupported";
  versionCode?: number;
  /** Bytes downloaded so far, of `total`. */
  received?: number;
  total?: number;
  message?: string;
}

/** The state a Play status is. A status that names no build while one is waiting keeps `previous`'s. */
export function playStateOf(status: PlayStatus, previous?: AppUpdateState): AppUpdateState {
  if (status.status === "none") return { kind: "current" };
  if (status.status === "unsupported") return { kind: "hidden" };
  const known = previous && (previous.kind === "playAvailable" || previous.kind === "playDownloading" || previous.kind === "playDownloaded" || previous.kind === "playFailed") ? previous.update.versionCode : undefined;
  const code = typeof status.versionCode === "number" ? status.versionCode : known;
  if (code === undefined) return { kind: "current" };
  const update: PlayUpdate = { versionCode: code, version: versionOfCode(code) ?? String(code) };
  switch (status.status) {
    case "downloading": {
      const total = status.total ?? 0;
      const progress = total > 0 ? Math.min(Math.max((status.received ?? 0) / total, 0), 1) : 0;
      return { kind: "playDownloading", update, progress };
    }
    case "downloaded":
      return { kind: "playDownloaded", update };
    case "failed":
      return { kind: "playFailed", update, message: status.message ?? "The update failed." };
    default:
      return { kind: "playAvailable", update };
  }
}

/**
 * Where a build starts: "idle" (it checks) only where it can take an update.
 * TestFlight builds only learn of a newer build and open TestFlight; the Play build learns it from Google Play; the GitHub APK
 * updates itself, but only as the one app the release manifest describes (a preview
 * or debug identity would install the store app beside itself) and only on arm64,
 * the one ABI the release APK carries.
 */
export function initialUpdateState(platform: string, info: UpdateHostInfo | null): AppUpdateState {
  if (!info) return { kind: "hidden" };
  const channel = resolveDistributionChannel(platform, info.distribution);
  if (channel === "testflight") return { kind: "idle" };
  // The Play build asks Play, which knows whether it owns this install (a sideloaded or preview build is "unsupported").
  if (channel === "play-store") return { kind: "idle" };
  if (channel !== "github-apk") return { kind: "hidden" };
  if (info.appId !== ANDROID_PACKAGE || info.arm64 !== true) return { kind: "hidden" };
  return { kind: "idle" };
}

/** A newer signed release is waiting for the user: Settings carries the dot. Early updates come many times a day: none. */
export function appUpdatePending(state: AppUpdateState): boolean {
  return "update" in state && !(state.kind === "packageReady" && isEarlyVersion(state.update.version));
}

// Automatic checks (launch, return to foreground) run at most this often.
export const AUTO_CHECK_INTERVAL_MS = 60 * 60 * 1000;
// A tap checks right away, but not again within this window.
export const MANUAL_CHECK_COOLDOWN_MS = 3 * 1000;

/**
 * Whether a check may start now. Only a settled, update-free state checks;
 * automatic checks keep the hourly rhythm, a tap only waits out the cooldown.
 */
export function shouldCheckForUpdate(
  state: AppUpdateState,
  lastCheckAt: number,
  now: number,
  manual: boolean,
  interval: number = AUTO_CHECK_INTERVAL_MS,
): boolean {
  if (state.kind === "idle") return true;
  if (state.kind !== "current" && state.kind !== "checkFailed") return false;
  return now - lastCheckAt >= (manual ? MANUAL_CHECK_COOLDOWN_MS : interval);
}

/** An update the person has not started. A newer release takes its place (controller.ts), so nobody installs the one before the last. */
export function updateOnOffer(state: AppUpdateState): boolean {
  return state.kind === "available" || state.kind === "testflightAvailable";
}

/** What the About section's update row shows: a short state, and the one action when there is one. */
export interface AppUpdateRowModel {
  title: string;
  /** The version a waiting update carries. */
  subtitle?: string;
  /** A short state beside the title. */
  value?: string;
  /** The compact button, when the state has an action. */
  action?: string;
  /** Whether tapping does something: the action, or checking again. */
  actionable: boolean;
  busy?: boolean;
  /** Download progress, 0 to 1. */
  progress?: number;
}

/**
 * The update row under the app's version. Null where this build cannot update
 * itself; otherwise it always says where it stands in a few words.
 */
export function appUpdateRow(state: AppUpdateState): AppUpdateRowModel | null {
  switch (state.kind) {
    case "hidden":
      return null;
    case "idle":
    case "checking":
      return { title: "Check for updates", busy: true, actionable: false };
    case "current":
      return { title: "Check for updates", value: "Up to date", actionable: true };
    case "checkFailed":
      return { title: "Check for updates", action: "Retry", actionable: true };
    case "available":
      return { title: "Update available", subtitle: `v${state.update.version}`, action: "Update", actionable: true };
    case "testflightAvailable":
      return { title: "Update available", subtitle: `v${state.update.version}`, action: "Update", actionable: true };
    case "downloading":
      return {
        title: "Downloading",
        value: `${Math.floor(state.progress * 100)}%`,
        progress: state.progress,
        actionable: false,
      };
    case "needsPermission":
      return { title: "Allow app installs", action: "Continue", actionable: true };
    case "ready":
      return { title: "Ready to install", subtitle: `v${state.update.version}`, action: "Install", actionable: true };
    case "installing":
      return state.progress !== undefined
        ? { title: "Installing", value: `${Math.floor(state.progress * 100)}%`, progress: state.progress, actionable: false }
        : { title: "Installing", subtitle: `v${state.update.version}`, busy: true, actionable: false };
    case "failed":
    case "playFailed":
      return { title: "Update failed", action: "Retry", actionable: true };
    case "playAvailable":
      return { title: "Update available", subtitle: `v${state.update.version}`, action: "Update", actionable: true };
    case "playDownloading":
      return { title: "Downloading", value: `${Math.floor(state.progress * 100)}%`, progress: state.progress, actionable: false };
    case "playDownloaded":
      return { title: "Ready to update", subtitle: `v${state.update.version}`, action: "Restart to update", actionable: true };
    case "packageDownloading":
      return { title: "Downloading", value: `${Math.floor(state.progress * 100)}%`, progress: state.progress, actionable: false };
    case "packageReady":
      return { title: "Update ready", value: `v${state.update.version}`, action: "Restart", actionable: true };
    case "packageRestarting":
      return { title: "Restarting", value: `v${state.version}`, busy: true, actionable: false };
  }
}
