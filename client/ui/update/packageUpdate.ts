import { effect, host, keyboardFrame, lifecycle, platform, signal, Storage, untracked } from "nsh";
import { checkForPackage, downloadPackage, runningPackage, shellInfo } from "nsh/updater";
import manifest from "../nsh.json";
import { reopensWhole } from "../../core/shell/keptPlace";
import { keepReadingPlaces } from "../../core/timeline/readingPlace";
import { EARLY_CHECK_EVERY_MS, newestOffer, PACKAGE_CHECK_EVERY_MS, type PackageState, PackageUpdates, runningBuildLine } from "../../core/update/packageUpdate";
import { earlyUpdates, loadEarlyUpdates, chosenEarlyFeed } from "./early";
import { computerUpdate } from "../computer/state";
import { pairingBusy } from "../pairing";
import { sheetsOpen } from "../shell/AppSheet";
import { showAlert } from "../shell/alert";
import { appHeld, cameForSomethingWithin, restartLoses } from "../shell/held";
import { besidePages, nav } from "../shell/nav";
import { keepPlace } from "../shell/place";
import { withNothingShown } from "../shell/cleared";

/**
 * OTA updates of this app's code (core/update/packageUpdate), on both phones. The Mac updates as a whole app
 * (update.ts). A build without an OTA feed (debug, the web, `nsh dev`) gets null from checkForPackage and does nothing.
 */
const otaPlatform = platform.os === "android" || platform.os === "ios";

/** Where this app's package stands: the update row says it (update.ts). */
export const packageState = signal<PackageState>({ kind: "none" });

/** The link, notification or shared file someone came back for reaches the app right around its return. */
const CAME_FOR_MS = 3_000;
const SETTLE_MS = 400;

let updates: PackageUpdates | null = null;

/** Something the person would miss if the app's code started again under them now. */
function held(): boolean {
  return untracked(() => appHeld() || sheetsOpen() > 0 || keyboardFrame().height > 0 || pairingBusy() || !reopensWhole([...nav.routes(), ...besidePages()]));
}

/** NSH's trial of a package: 10 s past its first frame. The host refuses a restart meanwhile (OtaLaunch.cannotRelease). */
const TRIAL_MS = 11_000;
const startedAt = Date.now();
/** The host refused one: the next clears the screen only once no trial can be running. */
let refused = false;

/** Starts the app's code again in place, as the package that waits (the hosts' OtaLaunch), where the person is now. */
export async function restart(call: "update.restart" | "update.release"): Promise<void> {
  if (refused && Date.now() - startedAt < TRIAL_MS) throw new Error("the running package may still be on trial");
  keepReadingPlaces();
  await keepPlace().catch((error) => console.warn("[ota] the place is not kept:", error));
  await withNothingShown(() => host.call(call)).catch((error) => {
    refused = true;
    throw error;
  });
  // The host has said yes: this code ends in a moment.
  await new Promise(() => {});
}

/** Once, at start (startAppUpdate): looks now, when the app comes back, while it stays in front, and when its computer is newer. */
export function startPackageUpdates(): void {
  if (updates || !otaPlatform) return;
  let shell: ReturnType<typeof shellInfo>;
  try {
    shell = shellInfo();
  } catch {
    return;
  }
  if (!shell.packages || shell.build == null) return;
  const made = (updates = new PackageUpdates({
    running: { version: manifest.version, build: runningPackage()?.build ?? shell.build },
    // Set by the hosts' OtaLaunch when it starts this code in place of a package that failed to load.
    trialFailed: (host.params as { packageFailed?: boolean } | undefined)?.packageFailed === true,
    storage: Storage,
    check: async () => {
      await loadEarlyUpdates();
      return newestOffer((url) => checkForPackage(url ? { url } : undefined), chosenEarlyFeed(), (message) => console.log(message));
    },
    download: (onProgress) => downloadPackage(({ received, total }) => total && onProgress(received / total)),
    restart: () => restart("update.restart"),
    release: () => restart("update.release"),
    every: () => (untracked(earlyUpdates) ? EARLY_CHECK_EVERY_MS : PACKAGE_CHECK_EVERY_MS),
    sleep: (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
    now: () => Date.now(),
    log: (message) => console.log(message),
  }));
  made.subscribe((state) => packageState.set(state));
  void made.start();
  let leftAt: number | null = null;
  effect(() => {
    if (lifecycle() !== "active") return void (leftAt ??= Date.now());
    if (leftAt === null) return;
    const awayMs = Date.now() - leftAt;
    leftAt = null;
    setTimeout(() => {
      if (untracked(lifecycle) === "active") void made.returned({ awayMs, held: held(), openedFor: cameForSomethingWithin(CAME_FOR_MS) });
    }, SETTLE_MS);
  });
  setInterval(() => untracked(lifecycle) === "active" && void made.foreground(), EARLY_CHECK_EVERY_MS);
  effect(() => {
    const version = computerUpdate()?.version;
    if (version) void made.computerIs(version);
  });
}

/** The newest code of this app here, running or waiting; null where it takes no packages. */
export async function newestCode(): Promise<{ version: string; build: number } | null> {
  return updates ? updates.newestCode() : null;
}

/** The person's "Check for updates"; settles once the look is over. */
export async function checkPackages(): Promise<void> {
  await updates?.checkNow();
}

/** Early updates turned on: looks now. Off: back to the released line; false when the person kept it, or it could not. */
export async function earlyUpdatesChanged(on: boolean): Promise<boolean> {
  if (on) {
    void updates?.checkNow();
    return true;
  }
  const went = (await updates?.leaveEarly(askWhenItLoses())) ?? "left";
  if (went === "refused") {
    void showAlert({ title: "Early updates are still on", description: "Mewla could not go back to the released version now. Try again.", actions: [{ id: "ok", label: "OK", role: "cancel" }] });
  }
  return went === "left";
}

/** The person's Restart. */
export function restartIntoPackage(): void {
  void updates?.restart(askWhenItLoses());
}

/** Before a restart the person set off: what it would lose is theirs to give up, asked once for the press. */
export function askWhenItLoses(): () => Promise<boolean> {
  let agreed = false;
  return async () => {
    if (agreed || !restartLoses()) return true;
    const answer = await showAlert({
      title: "Restart Mewla now?",
      description: "Attached files you have not sent and changes you have not saved are lost.",
      actions: [
        { id: "cancel", label: "Cancel", role: "cancel" },
        { id: "restart", label: "Restart", role: "destructive" },
      ],
    });
    return (agreed = answer.action === "restart");
  };
}

/** Settings → About's line under the version: this run's build, and whether it came over the air. */
export function runningBuild(): string | undefined {
  try {
    return runningBuildLine(shellInfo(), runningPackage());
  } catch {
    return undefined;
  }
}
