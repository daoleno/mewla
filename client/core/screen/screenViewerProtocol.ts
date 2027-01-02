// Messages between the Screen page and its viewer (runtime/viewer.js).

/** WebRTC signalling for the pushed-video picture, as the computer and the viewer page exchange it. */
export type ScreenSignal =
  | {
      type: "rtc";
      sdp_type: "offer" | "answer";
      sdp: string;
      ice_servers?: { urls: string[]; username?: string; credential?: string }[];
      /** On the offer: the computer takes scrolls by picture pixels (client message 250), not only wheel notches. */
      fine_scroll?: boolean;
      /** On the offer: the video carries the computer's own cursor, so the viewer draws no arrow of its own (missing: an older computer; a Mac's does). */
      cursor?: boolean;
      /** On the offer: the computer takes the person's clipboard and gives its own (clipboardWire; missing: an older computer, a Windows PC). */
      clipboard?: boolean;
      /** On the offer: the computer's signature over its DTLS fingerprints (screenIdentity). */
      assertion?: { timestamp?: unknown; nonce_hex?: unknown; signature_hex?: unknown };
      /** On the answer: this device's signature over its DTLS fingerprints. */
      authorization?: string;
    }
  | { type: "ice"; candidate: Record<string, unknown> | null };

/** What an agent's mouse did on its page, and where: parts of the page's width and height. */
export interface AgentPoint {
  act: "move" | "press" | "scroll";
  x: number;
  y: number;
}

/** The computer's word on it, or null for anything else. */
export function parseAgentPoint(message: Record<string, unknown>): AgentPoint | null {
  const { act, x, y } = message;
  if (act !== "move" && act !== "press" && act !== "scroll") return null;
  if (typeof x !== "number" || typeof y !== "number" || !(x >= 0 && x <= 1 && y >= 0 && y <= 1)) return null;
  return { act, x, y };
}

export type ScreenHostMessage =
  /** The socket is open: the computer's offer follows. */
  | { type: "open"; attempt: number; standby?: boolean }
  | { type: "reveal" }
  | { type: "park" }
  | { type: "enableClipboard" }
  | { type: "signal"; signal: ScreenSignal }
  /** The view ends; `hold` keeps its last picture still until the next connection's first frame (the app went away and comes back). */
  | { type: "close"; hold?: boolean }
  | { type: "text"; text: string; mods: ScreenModifier[] }
  | { type: "key"; key: ScreenKey; mods: ScreenModifier[] }
  /** Whether the viewer draws its own controls (the pointer's handle, the zoom button): not in the floating window. */
  | { type: "controls"; on: boolean }
  /** The agent's own pointer on the page, for the viewer to draw where it acts (parts of the picture's width and height). */
  | ({ type: "agent" } & AgentPoint)
  /** A press on the agent's page landed in a field that takes text, or left it: the viewer answers with the same when it was the person's own. */
  | { type: "field"; on: boolean }
  /** The computer is a Mac: when its offer does not say (an older one), its video carries the cursor. */
  | { type: "computer"; mac: boolean }
  /** The person has other computers: the app's keys that go to them are not the remote's, and what the view shows is told for coming back to it. */
  | { type: "others"; on: boolean }
  /** The app's own keyboard field has the keys (a phone's keyboard is up): a tap leaves them there. */
  | { type: "typing"; on: boolean }
  /** The person is back at the picture (its menu closed, Reconnect): it takes the keyboard again. */
  | { type: "keys" }
  /** The device's clipboard, as `paste` asked for it (both missing: it is empty, or could not be read). */
  | { type: "clipboard"; why: PasteWhy; text?: string; image?: string }
  /** Web: the view goes full size, and the browser's own shortcuts go to the remote. */
  | { type: "fullsize" }
  /** Where a picture shorter than the page sits. */
  | { type: "align"; align: "top" | "center" | "across" };

export type ScreenModifier = "Command" | "Control" | "Option" | "Shift";
export type ScreenKey =
  | "Escape" | "Tab" | "Return" | "BackSpace" | "Delete"
  | "Left" | "Up" | "Right" | "Down" | "Home" | "End" | "PageUp" | "PageDown"
  | `F${number}`;

/** Why the viewer asks for the device's clipboard: its Paste button, a paste key the browser gave nothing to, or a right click (for the remote's own Paste). */
export type PasteWhy = "button" | "key" | "menu";

export type ScreenViewerMessage =
  | { type: "ready" }
  | { type: "parked"; attempt: number; through: number; presented: number }
  | { type: "signal"; signal: ScreenSignal }
  | { type: "connected"; width: number; height: number; attempt?: number; decodeMs?: number; receiveMs?: number }
  | { type: "timing"; attempt: number; stage: "ready" | "tap" | "change" | "redraw"; ms: number }
  | { type: "disconnected"; clean: boolean }
  | { type: "zoom"; zoom: number }
  | { type: "haptic" }
  /** The person's own tap landed in a field that takes text (the keyboard comes up), or left it. */
  | { type: "field"; on: boolean }
  /** What the view shows now, a small JPEG as a data URL (`others`). */
  | { type: "picture"; image: string }
  /** The picture has the keyboard, or lost it (to something else in the app, or with the whole window). */
  | { type: "keys"; on: boolean }
  | { type: "paste"; why: PasteWhy }
  /** What was to be pasted is not a picture the computer can take (too large, unreadable). */
  | { type: "pasteFailed" }
  /** The person copied something on the computer: text, or a picture as a data URL. */
  | { type: "clipboard"; text?: string; image?: string }
  /** After a close that asked to hold the picture: whether the last picture stays, still (false: none to keep, or the web view could not draw it). */
  | { type: "still"; on: boolean }
  /** The view's size in CSS points and its pixels per point: on open and whenever it changes. */
  | { type: "size"; width: number; height: number; dpr: number }
  | {
      type: "stats";
      fps: number;
      kbps: number;
      inputMs: number | null;
      width: number;
      height: number;
      /** The decoder's freezes, their total time and its dropped frames since the view opened (absent from an older viewer). */
      freezes?: number;
      freezeMs?: number;
      dropped?: number;
      /** The pair the phone sends over, by its candidates' kinds ("srflx/public>relay"; absent from an older viewer). */
      pair?: string;
    };

const VIEWER_TYPES = new Set(["ready", "parked", "signal", "timing", "connected", "disconnected", "zoom", "haptic", "field", "stats", "size", "still", "keys", "paste", "pasteFailed", "clipboard", "picture"]);
/** A copied picture is the one long message. */
const LONGEST = 1_000_000;
const LONGEST_CLIPBOARD = 24_000_000;

/** Parses a viewer message; anything unexpected is dropped. */
export function parseScreenViewerMessage(raw: string): ScreenViewerMessage | null {
  if (typeof raw !== "string" || raw.length > LONGEST_CLIPBOARD) return null;
  try {
    const value = JSON.parse(raw);
    if (!value || typeof value.type !== "string" || !VIEWER_TYPES.has(value.type)) return null;
    if (raw.length > LONGEST && value.type !== "clipboard") return null;
    if (value.type === "clipboard" && typeof (value.text ?? value.image) !== "string") return null;
    if (value.type === "picture" && !(typeof value.image === "string" && value.image.startsWith("data:image/jpeg;base64,"))) return null;
    if (value.type === "signal" && !isSignal(value.signal)) return null;
    if (value.type === "parked" && ![value.attempt, value.through, value.presented].every((n) => Number.isSafeInteger(n) && n >= 0)) return null;
    if (value.type === "size" && ![value.width, value.height, value.dpr].every((n) => typeof n === "number" && Number.isFinite(n) && n >= 0)) return null;
    return value as ScreenViewerMessage;
  } catch {
    return null;
  }
}

/** Whether a value is a signalling message (from the viewer page or the computer). */
export function isSignal(value: unknown): value is ScreenSignal {
  if (!value || typeof value !== "object") return false;
  const v = value as Record<string, unknown>;
  if (v.type === "rtc") return (v.sdp_type === "offer" || v.sdp_type === "answer") && typeof v.sdp === "string" && v.sdp.length < 64_000;
  if (v.type === "ice") return v.candidate === null || (typeof v.candidate === "object" && JSON.stringify(v.candidate).length < 4_000);
  return false;
}
