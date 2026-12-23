import { effect, host, lifecycle, platform, Storage } from "nsh";
import { checkForPackage, downloadPackage, runningPackage, shellInfo } from "nsh/updater";
import { PackageUpdates, runningBuildLine } from "../../core/update/packageUpdate";

/**
 * OTA updates of this app's code (core/update/packageUpdate), on both phones. The Mac updates as a whole app
 * (update.ts). A build without an OTA feed (debug, the web, `nsh dev`) gets null from checkForPackage and does nothing.
 */
const otaPlatform = platform.os === "android" || platform.os === "ios";

let started = false;

/** Once, at start (startAppUpdate): looks now and when the app comes back, at most every six hours. */
export function startPackageUpdates(): void {
  if (started || !otaPlatform) return;
  started = true;
  let shell: ReturnType<typeof shellInfo>;
  try {
    shell = shellInfo();
  } catch {
    return;
  }
  if (!shell.packages || shell.build == null) return;
  const updates = new PackageUpdates({
    running: runningPackage()?.build ?? shell.build,
    // Set by the hosts' OtaLaunch when it starts this code in place of a package that failed to load.
    trialFailed: (host.params as { packageFailed?: boolean } | undefined)?.packageFailed === true,
    storage: Storage,
    check: () => checkForPackage(),
    download: () => downloadPackage(),
    now: () => Date.now(),
    log: (message) => console.log(message),
  });
  void updates.start();
  effect(() => {
    if (lifecycle() === "active") void updates.foreground();
  });
}

/** Settings → About's line under the version: this run's build, and whether it came over the air. */
export function runningBuild(): string | undefined {
  try {
    return runningBuildLine(shellInfo(), runningPackage());
  } catch {
    return undefined;
  }
}
