/**
 * First run on a phone: the homepage's three steps (the app, the computer with its three ways, the code), the scanner, and
 * the moment the phone is connected. Plain TS: the screen (ui/screens/Onboarding.tsx) only draws it.
 */
export type OnboardingStep = "welcome" | "scan" | "connected";

// Copy follows the homepage (site/index.html); onboarding.test.ts keeps them in step.
export const WELCOME_TITLE = "Naps all day. Ships all night.";
/** The homepage's steps; the first is done by the time this shows. */
export const STEPS = { app: "Get the app", computer: "On your computer", code: "Scan the code" };
/** The homepage's three ways on the computer: the app to download, or a command and where it is typed. */
export type ComputerWay = "mac" | "sh" | "ps";
export const COMPUTER_WAYS: ReadonlyArray<{ key: ComputerWay; label: string; command?: { where: string; text: string } }> = [
  { key: "mac", label: "Mac app" },
  { key: "sh", label: "macOS / Linux / WSL2", command: { where: "Terminal · macOS (Apple Silicon), Linux or WSL2", text: "curl -fsSL https://mewla.ai/install.sh | sh" } },
  { key: "ps", label: "Windows", command: { where: "PowerShell · Windows x64 (beta)", text: "irm https://mewla.ai/install.ps1 | iex" } },
];
/** The homepage has the download's button here; the app says where it is. */
export const MAC_INSTALL = "On an Apple Silicon Mac, download Mewla from mewla.ai and open it.";
/** Around the menu's own words, which the screen draws bold. */
export const MAC_CODE = ["Choose ", "Pair a phone…", " from the cat in the menu bar to get your QR code."] as const;
export const START_COMMAND = "mewla";
export const START_CODE = " to get your QR code.";
/** What Send gives: the homepage's steps for the computer that opens it (site/main.js). */
export const COMPUTER_LINK = "https://mewla.ai/#get";
export const SEND_LINK = "Send to your computer";
/** The same where there is no share sheet. */
export const COPY_LINK = "Copy link for your computer";
/** As wide as a computer (the homepage's own width for it), the link has nowhere to go. */
export const COMPUTER_WIDTH = 951;
export const OTHER_WAYS_URL = "https://mewla.ai/docs/connect-and-pair/#choose-an-address";

/** The step Back returns to, or null when Back should leave the screen. */
export function previousOnboardingStep(step: OnboardingStep): OnboardingStep | null {
  return step === "scan" ? "welcome" : null;
}

/** Brain's cat on each step (DESIGN.md, the cat's state map). */
export type CatClip = "attention" | "delegating" | "offline";

export function catClipFor(step: OnboardingStep, pairing: boolean, connection: string | undefined): CatClip {
  if (step === "welcome") return "attention";
  if (step === "scan") return pairing ? "attention" : "delegating";
  if (connection === "connected") return "attention";
  return connection === "connecting" || connection === "idle" ? "delegating" : "offline";
}

/** Whether the connected step's seal stamps in behind the cat: on Welcome, and once Brain is home. */
export function sealShown(step: OnboardingStep, connection: string | undefined): boolean {
  return step === "welcome" || (step === "connected" && connection === "connected");
}

// A computer added by address is named by it ("10.0.0.5"); sentences need a name a person would use.
const ADDRESS = /^(localhost|\d{1,3}(\.\d{1,3}){3}|\[?[0-9a-f]*:[0-9a-f:.]*\]?)(:\d+)?$/i;

export function computerName(name: string | null | undefined, fallback = "your computer"): string {
  const trimmed = name?.trim();
  return trimmed && !ADDRESS.test(trimmed) ? trimmed : fallback;
}

/** The connected step's words for the new computer's connection. */
export function connectedCopy(connection: string, name: string, problem: string): { title: string; lede: string } {
  if (connection === "connected") return { title: "Brain is home.", lede: `Connected to ${name}.` };
  if (connection === "connecting" || connection === "idle") return { title: "Connecting…", lede: name };
  return { title: "Can't reach your computer", lede: personProblem(problem) || `Check that mewla is running on ${name}.` };
}

/**
 * The transport's own words for an end ("error", "silent", "closed (1006)", "network changed")
 * are for logs; only a reason the computer gave when it closed is shown to the person.
 */
function personProblem(problem: string): string {
  const text = problem.trim();
  return /^(error|silent|network changed|closed \(\d+\))$/.test(text) ? "" : text;
}

// ---- Layout -------------------------------------------------------------------------------

export interface Frame {
  width: number;
  height: number;
  top: number;
  bottom: number;
  /** The side safe areas (an island on its side, the iPhone Duo's status rail); none when left out. */
  left?: number;
  right?: number;
}

/** The width between the side safe areas. */
function innerWidth(frame: Frame): number {
  return frame.width - (frame.left ?? 0) - (frame.right ?? 0);
}

export interface CatBox {
  cx: number;
  cy: number;
  size: number;
}

const HERO_SIZE = 164;
const CORNER_SIZE = 88;
/** What stands under the hero cat: its title, the three steps and the button. The cat gets smaller to leave it whole. */
const HERO_CONTENT = 552;
const HERO_GAP = 28;
const HERO_TOP = 12;
const SMALL_HERO_SIZE = 88;
/** Below this usable height (a phone on its side, a foldable's cover screen) the steps sit in two columns. */
const COMPACT_HEIGHT = 520;
const COMPACT_ZONE_MAX = 260;

/** True when the window is too short for the cat above the text. */
export function isCompactFrame({ height, top, bottom }: Frame): boolean {
  return height - top - bottom < COMPACT_HEIGHT;
}

/** Width of the cat's column in a compact welcome or connected step; 0 otherwise. */
export function heroZoneWidth(frame: Frame): number {
  return isCompactFrame(frame) ? Math.round(Math.min(innerWidth(frame) * 0.4, COMPACT_ZONE_MAX)) : 0;
}

/** Where the cat stands on the welcome and connected steps; short windows give it a column of its own. */
export function heroCatBox(frame: Frame): CatBox {
  const { height, top, bottom } = frame;
  const left = frame.left ?? 0;
  const usable = height - top - bottom;
  if (isCompactFrame(frame)) {
    return { cx: left + heroZoneWidth(frame) / 2, cy: top + usable / 2, size: Math.min(HERO_SIZE, usable - 32) };
  }
  const room = usable - HERO_CONTENT - HERO_GAP;
  const size = Math.min(HERO_SIZE, Math.max(SMALL_HERO_SIZE, room - HERO_TOP));
  const cy = Math.max(HERO_TOP + size / 2, Math.min(Math.round(usable * 0.27), room - size / 2));
  return { cx: left + innerWidth(frame) / 2, cy: top + cy, size };
}

/** The cat keeping watch beside the title on the scan step. */
export function cornerCatBox({ width, top, right }: Frame): CatBox {
  return { cx: width - (right ?? 0) - 20 - CORNER_SIZE / 2, cy: top + 14 + CORNER_SIZE / 2, size: CORNER_SIZE };
}

export function catBoxForStep(step: OnboardingStep, frame: Frame): CatBox {
  return step === "scan" ? cornerCatBox(frame) : heroCatBox(frame);
}

/** Where the hero steps' text starts: below the cat, or at the top beside it when compact. */
export function belowHero(frame: Frame): number {
  if (isCompactFrame(frame)) return 0;
  const hero = heroCatBox(frame);
  return hero.cy + hero.size / 2 + HERO_GAP - frame.top;
}

/** How tall the scan step's header is, so the title clears the corner cat. */
export function headerHeight(frame: Frame): number {
  if (isCompactFrame(frame)) return 0;
  const corner = cornerCatBox(frame);
  return corner.cy + corner.size / 2 - frame.top;
}

// ---- The camera ---------------------------------------------------------------------------

/** `scan.permission` / `scan.request`: what the system says about the camera. */
export type CameraPermission = "granted" | "undetermined" | "denied";

export function readCameraPermission(value: unknown): CameraPermission | null {
  return value === "granted" || value === "undetermined" || value === "denied" ? value : null;
}

/**
 * What the viewfinder shows. One that has no answer yet says so, one that can still ask asks,
 * one the person turned off points to Settings, a device without a camera says so, one that
 * failed offers to try again: none is a dark window that promises a camera.
 */
export type FinderState = "loading" | "request" | "denied" | "missing" | "failed" | "camera";

/** Why the camera stopped, as the scanner said (`unavailable {reason}`): none, no camera at all, or it would not start. */
export type CameraFailure = "missing" | "failed" | null;

/** The scanner's `unavailable` reason as a failure; `permission` is not one (the permission is asked again). */
export function cameraFailure(reason: string): CameraFailure {
  return reason === "missing" ? "missing" : "failed";
}

export function finderState(permission: CameraPermission | null, failure: CameraFailure, asking: boolean): FinderState {
  if (permission === null || asking) return "loading";
  if (permission === "denied") return "denied";
  if (permission === "undetermined") return "request";
  return failure ?? "camera";
}

/**
 * Whether the camera runs: allowed and working, the app in front and its page on screen. Every
 * tab's stack stays mounted, so a Pair page left for another tab is still there, hidden: its
 * camera must stop (it kept the camera open and its preview drew a black band over the other tabs).
 */
export function cameraRuns(state: FinderState, foreground: boolean, onScreen: boolean): boolean {
  return state === "camera" && foreground && onScreen;
}

/** "Looking for a Mewla code…" only while the camera really looks: allowed, running, the app in front. */
export function cameraSearching(state: FinderState, foreground: boolean, pairing: boolean): boolean {
  return state === "camera" && foreground && !pairing;
}

// ---- One pairing at a time ----------------------------------------------------------------

/**
 * Camera frames, Paste and opened links share one latch: one import at a time. A code that was
 * refused stays remembered, so the same code still in view is reported once, not every frame.
 */
export class PairLatch {
  private held = false;
  private refused = "";

  /** True when this value may start a pairing now. */
  claim(value: string, fromCamera: boolean): boolean {
    if (this.held) return false;
    if (fromCamera && value === this.refused) return false;
    this.held = true;
    return true;
  }

  release(refused?: string): void {
    this.held = false;
    if (refused !== undefined) this.refused = refused;
  }

  get busy(): boolean {
    return this.held;
  }
}
