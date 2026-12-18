/**
 * OTA updates of the phone app's code (docs/ci-release.md#ota-updates): a newer client/ui as a signed NSH package,
 * found in the feed for this build's native key, downloaded now and run from the app's next cold start. NSH checks
 * everything that decides whether it runs (the manifest's signature, the package's, the app id, a newer build, the
 * runtime); this only decides when to look: at start, and on returning to the foreground at most every six hours.
 * A failed check or download is logged and tried again at the next one.
 */
export interface PackageUpdater {
  /** The newer package the feed offers this build, or null. */
  check(): Promise<{ version: string; build: number } | null>;
  /** Downloads and verifies what the last check found; it runs from the next start. */
  download(): Promise<void>;
  now(): number;
  log(message: string): void;
}

export const PACKAGE_CHECK_EVERY_MS = 6 * 60 * 60 * 1000;

export class PackageUpdates {
  private last = -Infinity;
  private running: Promise<void> | null = null;
  /** The build downloaded in this run: it waits for the next start, and is not fetched again. */
  private downloaded: number | null = null;

  constructor(private readonly updater: PackageUpdater) {}

  /** At start: looks now. */
  start(): Promise<void> {
    return this.look();
  }

  /** Back in the foreground: looks when the last look is six hours old. */
  foreground(): Promise<void> {
    if (this.updater.now() - this.last < PACKAGE_CHECK_EVERY_MS) return this.running ?? Promise.resolve();
    return this.look();
  }

  private look(): Promise<void> {
    if (this.running) return this.running;
    this.last = this.updater.now();
    this.running = (async () => {
      try {
        const found = await this.updater.check();
        if (!found || found.build === this.downloaded) return;
        await this.updater.download();
        this.downloaded = found.build;
        this.updater.log(`[ota] ${found.version} (build ${found.build}) downloaded; it runs from the next start`);
      } catch (error) {
        this.updater.log(`[ota] check failed: ${error instanceof Error ? error.message : String(error)}`);
      } finally {
        this.running = null;
      }
    })();
    return this.running;
  }
}

/** What runs, for Settings → About: the build, and when it came over the air, on which installed app. */
export function runningBuildLine(
  shell: { version?: string | null; build?: number | null },
  running: { version: string; build: number } | null,
): string | undefined {
  if (running) return `Build ${running.build}, over the air on app ${shell.version ?? "?"}`;
  return shell.build != null ? `Build ${shell.build}` : undefined;
}
