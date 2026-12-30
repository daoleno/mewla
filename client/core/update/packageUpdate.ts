import type { KeyValueStore } from "../platform";
import { isNewerVersion } from "./version";

/**
 * OTA updates of the phone app's code (docs/ci-release.md#ota-updates): a newer client/ui as a signed NSH package,
 * found in the feed for this build's native key and downloaded now. It runs from the app's next start, which is the
 * person's own (a cold start, Restart in Settings) or the app's, when it comes back from the background and holds
 * nothing a restart would lose (`mayRestartOnReturn`): a phone in daily use may not start an app anew for a day.
 * NSH checks everything that decides whether a package runs (the manifest's signature, the package's, the app id, a
 * newer build, the runtime); this decides when to look and remembers the build that did not run here, which NSH does
 * not: the feed offers it until the next release. A failed check or download is logged and tried again at the next one.
 */
export interface PackageUpdater {
  /** The version and build this run's code is: the package's, else the app's own. */
  running: PackageBuild;
  /** The host started this code because the package on trial failed to load (OtaLaunch). */
  trialFailed: boolean;
  storage: Pick<KeyValueStore, "getItem" | "setItem">;
  /** The newer package the feed offers this build, or null. */
  check(): Promise<PackageBuild | null>;
  /** Downloads and verifies what the last check found, in place of an older one that waits; it runs from the next start. */
  download(onProgress: (share: number) => void): Promise<void>;
  /** Starts the app's code again in place, as the waiting package. Settles only when it could not (rejects). */
  restart(): Promise<void>;
  /** Drops every package and starts the app's own code again in place, for the released line. Settles as `restart`. */
  release?(): Promise<void>;
  /** How far apart looks by themselves are (PACKAGE_CHECK_EVERY_MS, or EARLY_CHECK_EVERY_MS). */
  every?(): number;
  sleep(ms: number): Promise<void>;
  now(): number;
  log(message: string): void;
}

export interface PackageBuild {
  version: string;
  build: number;
}

/** Where the package stands, for the update row (`updateStateWith`). */
export type PackageState =
  | { kind: "none" }
  /** A look the person asked for. */
  | { kind: "checking" }
  /** A look the person asked for failed (offline). */
  | { kind: "failed" }
  | ({ kind: "downloading"; progress: number } & PackageBuild)
  /** Downloaded and verified: it runs from the next start. */
  | ({ kind: "waiting" } & PackageBuild)
  /** The person pressed Restart. */
  | ({ kind: "restarting" } & PackageBuild);

/** Looks by themselves (back in the foreground, and while the app stays in front) are at least this far apart. */
export const PACKAGE_CHECK_EVERY_MS = 10 * 60 * 1000;
/** With early updates on, a merged change is there within minutes: looked for as often. */
export const EARLY_CHECK_EVERY_MS = 3 * 60 * 1000;
/** A computer that turns out newer than this code is a sign of a release: looked for sooner, but not over and over. */
export const NEWER_COMPUTER_CHECK_MS = 2 * 60 * 1000;
/** Away at least this long, the app may come back as the waiting package; a shorter look elsewhere comes back to the same screen. */
export const AWAY_BEFORE_RESTART_MS = 60 * 1000;
/** The host refuses a restart while the running package is on its own trial (10 s): the person's Restart waits it out. */
const RESTART_TRIES = 8;
const RESTART_AGAIN_MS = 2_000;

/**
 * A build of the early feed (Settings → Labs → Early updates; .github/workflows/ota-early.yml): `0.5.12-early.3` is the
 * third change on main after 0.5.11. Its build number lies between the two releases', so 0.5.12 itself replaces it.
 */
export function isEarlyVersion(version: string): boolean {
  return /-early\.\d+$/.test(version);
}

/**
 * The newest package the released feed and, when `early` names it, the early one offer. `downloadPackage` takes what the
 * last check found, so the feed that wins is the last one asked. The early feed is an extra: without it (none was
 * published for this app yet, or it cannot be reached) the released one decides.
 */
export async function newestOffer(check: (url?: string) => Promise<PackageBuild | null>, early: string | null, log: (message: string) => void): Promise<PackageBuild | null> {
  const released = await check().then((found) => ({ found }), (error: unknown) => ({ error }));
  const settled = () => {
    if ("error" in released) throw released.error;
    return released.found;
  };
  if (!early) return settled();
  const offered = await check(early).catch((error: unknown) => void log(`[ota] no early update: ${messageOf(error)}`));
  const stable = "found" in released ? released.found : null;
  if (offered && (!stable || offered.build > stable.build)) return offered;
  return stable ? check() : settled();
}

/** Whether the app, back in front, starts again as the waiting package now. */
export function mayRestartOnReturn(input: {
  awayMs: number;
  /** Something a restart would lose or cut: typed text, an attachment, a terminal, a screen, an open sheet, pairing. */
  held: boolean;
  /** The person came for something (a notification, a link, a shared file). */
  openedFor: boolean;
}): boolean {
  return input.awayMs >= AWAY_BEFORE_RESTART_MS && !input.held && !input.openedFor;
}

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
  /** Settles once the feed has answered the look under way, before its download. */
  private answered: Promise<void> = Promise.resolve();
  private memory: PackageMemory | null = null;
  /** The person asked for the look under way: its failure is said. */
  private asked = false;
  private current: PackageState = { kind: "none" };
  private readonly listeners = new Set<(state: PackageState) => void>();

  constructor(private readonly updater: PackageUpdater) {}

  get state(): PackageState {
    return this.current;
  }

  subscribe(listener: (state: PackageState) => void): () => void {
    this.listeners.add(listener);
    return () => void this.listeners.delete(listener);
  }

  /** At start: looks now. */
  start(): Promise<void> {
    return this.look();
  }

  /** In front (it came back, or a while passed there): looks when the last look is old enough. */
  foreground(every: number = this.updater.every?.() ?? PACKAGE_CHECK_EVERY_MS): Promise<void> {
    if (this.updater.now() - this.last < every) return this.running ?? Promise.resolve();
    return this.look();
  }

  /** The computer runs a newer Mewla than this code: its release has a package too, or will in minutes. */
  computerIs(version: string): Promise<void> {
    return isNewerVersion(version, this.newest().version) ? this.foreground(NEWER_COMPUTER_CHECK_MS) : Promise.resolve();
  }

  /** The person's "Check for updates". */
  async checkNow(): Promise<void> {
    // Unanswered from now on, not from when the look begins: `newestCode` right after this waits for its answer.
    let answer = () => {};
    this.answered = new Promise((resolve) => (answer = resolve));
    // One under way may have started before what the person just changed (Early updates).
    await this.running;
    if (this.current.kind === "none" || this.current.kind === "failed") this.set({ kind: "checking" });
    this.asked = true;
    const looked = this.look();
    void this.answered.then(answer);
    await looked;
  }

  /** The newest code this phone has or is getting: what a whole-app update must be newer than. Waits for a look under way. */
  async newestCode(): Promise<PackageBuild> {
    await this.answered;
    return this.newest();
  }

  /** The app came back to the front: it starts again as the waiting package when that costs nothing, else looks. */
  async returned(back: Parameters<typeof mayRestartOnReturn>[0]): Promise<void> {
    if (this.current.kind === "waiting" && mayRestartOnReturn(back)) {
      try {
        return await this.updater.restart();
      } catch (error) {
        this.updater.log(`[ota] not started now: ${messageOf(error)}`);
      }
    }
    await this.foreground();
  }

  /** The person's Restart: now. `agree` asks them first when something would be lost, and answers for the whole press. */
  async restart(agree: () => Promise<boolean> = async () => true): Promise<void> {
    if (this.current.kind !== "waiting" || !(await agree())) return;
    // A newer one may have come in its place while they were asked.
    const waiting = this.current;
    if (waiting.kind !== "waiting") return;
    this.set({ ...waiting, kind: "restarting" });
    if ((await this.patiently(() => this.updater.restart(), agree)) !== "started") this.set(waiting);
  }

  /**
   * Early updates turned off: back to the released line now. A phone keeps an early build's data; only its code goes.
   * NSH never runs a build older than one it accepted, so the host drops the packages and the app's own code starts,
   * which then looks at the released feed. Nothing to do where no early build runs or waits. `agree` as in `restart`;
   * declined or refused, everything stays as it was.
   */
  async leaveEarly(agree: () => Promise<boolean> = async () => true): Promise<"left" | "declined" | "refused"> {
    // A look under way may still bring an early build in.
    await this.running;
    const leaves = () => isEarlyVersion(this.updater.running.version) || isEarlyVersion(this.newest().version);
    if (!leaves()) return "left";
    if (!(await agree())) return "declined";
    const before = this.current;
    this.set({ ...this.newest(), kind: "restarting" });
    // A release that waits is the way back.
    if (before.kind === "waiting" && !isEarlyVersion(before.version)) {
      const went = await this.patiently(() => this.updater.restart(), agree);
      if (went === "started") return "left";
      this.set(before);
      return went;
    }
    const memory = this.memory;
    // What was downloaded is dropped, not a trial that failed (`settle`).
    this.memory = {};
    await this.save(this.memory);
    const went = await this.patiently(async () => this.updater.release?.(), agree);
    if (went === "started") return "left";
    this.memory = memory;
    if (memory) await this.save(memory);
    this.set(before);
    return went;
  }

  /**
   * The host refuses while the running package is on its own trial: tried until that is over. Asked before each try:
   * the person may have attached something meanwhile.
   */
  private async patiently(start: () => Promise<void>, agree: () => Promise<boolean>): Promise<"started" | "declined" | "refused"> {
    for (let left = RESTART_TRIES; left > 0; left -= 1) {
      if (!(await agree())) return "declined";
      try {
        await start();
        return "started";
      } catch (error) {
        this.updater.log(`[ota] cannot restart yet: ${messageOf(error)}`);
      }
      await this.updater.sleep(RESTART_AGAIN_MS);
    }
    return "refused";
  }

  private newest(): PackageBuild {
    return "build" in this.current ? { version: this.current.version, build: this.current.build } : this.updater.running;
  }

  private look(): Promise<void> {
    if (this.running) return this.running;
    this.last = this.updater.now();
    let answer = () => {};
    this.answered = new Promise((resolve) => (answer = resolve));
    this.running = (async () => {
      // What waits stays usable whatever comes of this look.
      const before: PackageState = this.current.kind === "waiting" ? this.current : { kind: "none" };
      try {
        const memory = (this.memory ??= await this.settle());
        const found = await this.updater.check();
        // Already waiting for the next start, or known not to run here.
        if (!found || found.build === memory.downloaded || found.build === memory.failed) return this.after(before);
        // Restart was pressed meanwhile: what waits runs now, and looks for this one itself.
        if (this.current.kind === "restarting") return;
        this.set({ kind: "downloading", ...found, progress: 0 });
        answer();
        await this.updater.download((progress) => {
          if (this.current.kind === "downloading") this.set({ kind: "downloading", ...found, progress: Math.min(Math.max(progress, 0), 1) });
        });
        memory.downloaded = found.build;
        await this.save(memory);
        this.set({ kind: "waiting", ...found });
        this.updater.log(`[ota] ${found.version} (build ${found.build}) downloaded; it runs from the next start`);
      } catch (error) {
        this.updater.log(`[ota] check failed: ${messageOf(error)}`);
        this.after(before.kind === "none" && this.asked ? { kind: "failed" } : before);
      } finally {
        this.running = null;
        this.asked = false;
        answer();
      }
    })();
    return this.running;
  }

  /** The look ended without a new package; a Restart pressed meanwhile stands. */
  private after(state: PackageState): void {
    if (this.current.kind !== "restarting") this.set(state);
  }

  private set(state: PackageState): void {
    this.current = state;
    for (const listener of this.listeners) listener(state);
  }

  /** What came of the build downloaded in an earlier run: this code is older, so it was started and is gone. */
  private async settle(): Promise<PackageMemory> {
    const memory = await this.load();
    const build = memory.downloaded;
    if (build === undefined || this.updater.running.build >= build) return memory;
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
      this.updater.log(`[ota] cannot remember the package: ${messageOf(error)}`);
    }
  }
}

function messageOf(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

/** What runs, to copy for support: "Mewla 0.5.46 (54699), app 0.5.42, android 16"; the app is named when the code came over the air onto an older one. */
export function buildDetails(
  version: string,
  shell: { version?: string | null; build?: number | null },
  running: { version: string; build: number } | null,
  system: string,
): string {
  const build = running?.build ?? shell.build;
  return [`Mewla ${version}${build ? ` (${build})` : ""}`, running && shell.version && shell.version !== version ? `app ${shell.version}` : "", system].filter(Boolean).join(", ");
}
