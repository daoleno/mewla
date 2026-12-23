import type { KeyValueStore } from "../platform";

/**
 * OTA updates of the phone app's code (docs/ci-release.md#ota-updates): a newer client/ui as a signed NSH package,
 * found in the feed for this build's native key, downloaded now and run from the app's next cold start. NSH checks
 * everything that decides whether it runs (the manifest's signature, the package's, the app id, a newer build, the
 * runtime); this decides when to look (at start, and on returning to the foreground at most every six hours) and
 * remembers the build that did not run here, which NSH does not: the feed offers it until the next release.
 * A failed check or download is logged and tried again at the next one.
 */
export interface PackageUpdater {
  /** The build this run's code is: the package's, else the app's own. */
  running: number;
  /** The host started this code because the package on trial failed to load (OtaLaunch). */
  trialFailed: boolean;
  storage: Pick<KeyValueStore, "getItem" | "setItem">;
  /** The newer package the feed offers this build, or null. */
  check(): Promise<{ version: string; build: number } | null>;
  /** Downloads and verifies what the last check found; it runs from the next start. */
  download(): Promise<void>;
  now(): number;
  log(message: string): void;
}

export const PACKAGE_CHECK_EVERY_MS = 6 * 60 * 60 * 1000;

export const PACKAGE_MEMORY_KEY = "mewla:v1:package_update";
/**
 * Trials of one build that may end without a verdict. The app closed within the trial's 10 s looks the same as one that
 * crashed (NSH deletes the package either way), so the first gets the build another try and the second does not.
 */
const UNFINISHED_TRIALS = 2;

/** What this phone keeps about packages from one start to the next. */
interface PackageMemory {
  /** Downloaded, and due to run at the next start. */
  downloaded?: number;
  /** The build whose trials ended without a verdict, and how many. */
  unfinished?: { build: number; count: number };
  /** The build that does not run here: not fetched again. */
  failed?: number;
}

export class PackageUpdates {
  private last = -Infinity;
  private running: Promise<void> | null = null;
  private memory: PackageMemory | null = null;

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
        const memory = (this.memory ??= await this.settle());
        const found = await this.updater.check();
        // Downloaded in this run: it waits for the next start.
        if (!found || found.build === memory.downloaded || found.build === memory.failed) return;
        await this.updater.download();
        memory.downloaded = found.build;
        await this.save(memory);
        this.updater.log(`[ota] ${found.version} (build ${found.build}) downloaded; it runs from the next start`);
      } catch (error) {
        this.updater.log(`[ota] check failed: ${error instanceof Error ? error.message : String(error)}`);
      } finally {
        this.running = null;
      }
    })();
    return this.running;
  }

  /** What came of the build downloaded in an earlier run: this code is older, so it was started and is gone. */
  private async settle(): Promise<PackageMemory> {
    const memory = await this.load();
    const build = memory.downloaded;
    if (build === undefined || this.updater.running >= build) return memory;
    const count = (memory.unfinished?.build === build ? memory.unfinished.count : 0) + 1;
    delete memory.downloaded;
    if (this.updater.trialFailed || count >= UNFINISHED_TRIALS) {
      delete memory.unfinished;
      memory.failed = build;
      this.updater.log(`[ota] build ${build} did not run here; it is not fetched again`);
    } else {
      memory.unfinished = { build, count };
    }
    await this.save(memory);
    return memory;
  }

  private async load(): Promise<PackageMemory> {
    try {
      const kept: unknown = JSON.parse((await this.updater.storage.getItem(PACKAGE_MEMORY_KEY)) ?? "{}");
      return kept && typeof kept === "object" ? (kept as PackageMemory) : {};
    } catch {
      return {};
    }
  }

  /** A phone whose storage refuses the write still updates; it only forgets. */
  private async save(memory: PackageMemory): Promise<void> {
    try {
      await this.updater.storage.setItem(PACKAGE_MEMORY_KEY, JSON.stringify(memory));
    } catch (error) {
      this.updater.log(`[ota] cannot remember the package: ${error instanceof Error ? error.message : String(error)}`);
    }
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
