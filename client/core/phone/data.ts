import { relativeTime } from "../friends/api";

/**
 * The phone's data (Extensions, Phone): what the person connects on their phone for the current computer to ask about,
 * kind by kind. The Android host reads the system and holds the link (client/android/phonedata); this is what it says
 * and how the page words it. A new kind is one entry in KINDS and its reader in the host and the daemon.
 */

/** `/phone/data` on the computer (daemon/server/phone_data.go). */
export const PHONE_DATA_PATH = "/phone/data";

export interface PhoneKind {
  kind: string;
  /**
   * `update`: the system's part has to be updated first. `taken_back`: connected, but the system's permission is gone.
   * `old_computer`: connected, but the computer's Mewla is from before this kind and never asks for it.
   * `locked`: Android keeps this from an app that came from no store until the person unlocks it in the app's settings.
   * `assistant`: Google Play lets an app read it only as the phone's default assistant, which Mewla is not now.
   */
  state: "off" | "connected" | "taken_back" | "old_computer" | "locked" | "assistant" | "update" | "unsupported";
  /** The parts the system lets Mewla read. */
  allowed: string[];
  /** Also with Mewla closed. */
  background: boolean;
  /** This build cannot be allowed that: there is no page of the system's that leads there. */
  onlyOpen?: true;
}

/** The phone's default assistant: Mewla, or the app whose place it would take (none on a phone that has no assistant). */
export interface PhoneAssistant {
  held: boolean;
  holder: string;
}

/** Who shares a kind with the phone, and which apps could. */
export interface PhoneLook {
  sources: { kind: string; app: string; package: string; newest: string }[];
  apps: { app: string; package: string; allowed: boolean }[];
}

export interface KindWords {
  name: string;
  /** Wanted less often: behind the page's More until it is connected. */
  more?: true;
  /** The page's glyph (client/ui/kit/Icon). */
  icon: "heart" | "image" | "person" | "chat-dots" | "call-log" | "calendar-blank" | "navigate" | "folder" | "bell" | "time" | "call" | "music" | "camera" | "mic" | "play" | "alarm" | "moon";
  /** Its parts in the system's order, and what the page calls them. */
  parts: Record<string, string>;
  /** Not every part, but a choice of its own in the system's question, and its word on the row. */
  choices?: Record<string, string>;
  /** How long the computer keeps what came of it (daemon/phonedata), when it cannot be told to delete it; none: it keeps nothing. */
  keptAtMost?: string;
  /** What a Disconnect does not take back: the chats have it. */
  stays: string;
  /** Android gave the access on a page of its own, where only the person can take it back. */
  settings?: true;
  /** What an agent may do beside reading, each time only after the person's yes on the phone. */
  acts?: string;
  /** There is nothing to read, only that to do. */
  onlyActs?: true;
  /** How long the phone itself keeps what came, in the kind's sheet. */
  phoneKeeps?: string;
  /** What the person should know before others' secrets pass here, in the kind's sheet. */
  note?: string;
  /** Other apps put it there: the page names them, and which could. */
  shared?: true;
  /** Whether the system's own page for it can be behind the app. */
  update?: string;
}

const ANSWERS_STAY = "Answers already in your chats stay.";

/** In the page's order. */
export const KINDS: Record<string, KindWords> = {
  notifications: { name: "Notifications", icon: "bell", parts: { notifications: "notifications" }, stays: ANSWERS_STAY, settings: true, acts: "Answering", phoneKeeps: "A day" },
  sms: { name: "SMS", icon: "chat-dots", parts: { messages: "messages" }, stays: ANSWERS_STAY, acts: "Sending", note: "Sign-in codes arrive here too. Your agent's model sees what is asked for." },
  contacts: { name: "Contacts", icon: "person", parts: { contacts: "contacts" }, stays: ANSWERS_STAY, acts: "Changes" },
  calendar: { name: "Calendar", icon: "calendar-blank", parts: { events: "events" }, stays: ANSWERS_STAY, acts: "Changes" },
  location: { name: "Location", icon: "navigate", parts: {}, choices: { exact: "Exact", approximate: "Approximate" }, stays: ANSWERS_STAY },
  health: {
    name: "Health",
    icon: "heart",
    parts: { steps: "steps", distance: "distance", active_calories: "calories", sleep: "sleep", heart_rate: "heart rate", oxygen: "blood oxygen", workouts: "workouts" },
    keptAtMost: "7 days",
    stays: ANSWERS_STAY,
    shared: true,
    update: "Health Connect needs an update",
  },
  photos: {
    name: "Photos",
    icon: "image",
    parts: { photos: "photos", videos: "videos", places: "places" },
    choices: { chosen: "Selected" },
    keptAtMost: "a day",
    stays: "Answers and pictures already opened in your chats stay there.",
  },
  files: { name: "Files", icon: "folder", parts: { files: "files" }, keptAtMost: "a day", stays: "Answers and files already opened in your chats stay there.", settings: true, acts: "Deleting" },
  call_log: { name: "Call log", more: true, icon: "call-log", parts: { calls: "calls" }, stays: ANSWERS_STAY },
  calling: { name: "Calls", more: true, icon: "call", parts: { calls: "calls" }, stays: "", acts: "Calling", onlyActs: true },
  audio: { name: "Audio", more: true, icon: "music", parts: { audio: "audio" }, keptAtMost: "a day", stays: ANSWERS_STAY },
  camera: { name: "Camera", more: true, icon: "camera", parts: { camera: "camera" }, keptAtMost: "a day", stays: "Pictures already opened in your chats stay there.", acts: "Taking a picture", onlyActs: true },
  microphone: { name: "Microphone", more: true, icon: "mic", parts: { microphone: "microphone" }, keptAtMost: "a day", stays: ANSWERS_STAY, acts: "Recording", onlyActs: true },
  alarms: { name: "Alarms", more: true, icon: "alarm", parts: { alarms: "alarms" }, stays: ANSWERS_STAY, acts: "Setting one" },
  quiet: { name: "Do Not Disturb", more: true, icon: "moon", parts: { quiet: "quiet" }, stays: ANSWERS_STAY, settings: true, acts: "Changes" },
  now_playing: { name: "Now playing", more: true, icon: "play", parts: { playing: "playing" }, stays: ANSWERS_STAY, settings: true, acts: "Play and pause", note: "Android gives this with the access to notifications. Mewla reads those only when you connect them too." },
  app_use: { name: "App use", more: true, icon: "time", parts: { use: "use" }, stays: ANSWERS_STAY, settings: true },
};

const record = (value: unknown): Record<string, unknown> | null => (typeof value === "object" && value !== null && !Array.isArray(value) ? (value as Record<string, unknown>) : null);
const list = (value: unknown): Record<string, unknown>[] => (Array.isArray(value) ? value.map(record).filter((item) => item !== null) : []);
const text = (value: unknown): string => (typeof value === "string" ? value : "");
const STATES: readonly string[] = ["off", "connected", "taken_back", "old_computer", "locked", "assistant", "update", "unsupported"];

/** The kind a `mewla://phone-data/<kind>` link opens on the Phone page; null for any other link. Anyone can open such a link: it shows the kind, and connects nothing. */
export function phoneKindOfLink(url: string): string | null {
  const kind = /^mewla:\/\/phone-data\/([a-z_]+)\/?$/.exec(url.trim())?.[1];
  return kind && Object.hasOwn(KINDS, kind) ? kind : null;
}

/** The kinds this app knows, as the host says them; null for an answer that is none. */
export function parsePhoneKinds(value: unknown): PhoneKind[] | null {
  const status = record(value);
  if (!status || !Array.isArray(status.kinds)) return null;
  return list(status.kinds)
    .filter((k) => text(k.kind) in KINDS && STATES.includes(text(k.state)))
    .map((k) => ({
      kind: text(k.kind),
      state: text(k.state) as PhoneKind["state"],
      allowed: Array.isArray(k.allowed) ? k.allowed.filter((part) => typeof part === "string") : [],
      background: k.background === true,
      ...(k.only_open === true ? { onlyOpen: true as const } : {}),
    }));
}

/** Null on a phone, or from a build, that cannot make Mewla the default assistant. */
export function parsePhoneAssistant(value: unknown): PhoneAssistant | null {
  const assistant = record(record(value)?.assistant);
  return assistant && typeof assistant.held === "boolean" ? { held: assistant.held, holder: text(assistant.holder) } : null;
}

export function parsePhoneLook(value: unknown): PhoneLook | null {
  const look = record(value);
  if (!look) return null;
  return {
    sources: list(look.sources).map((s) => ({ kind: text(s.kind), app: text(s.app), package: text(s.package), newest: text(s.newest) })).filter((s) => s.package !== "" && Number.isFinite(Date.parse(s.newest))),
    apps: list(look.apps).map((a) => ({ app: text(a.app) || text(a.package), package: text(a.package), allowed: a.allowed === true })).filter((a) => a.package !== ""),
  };
}

/** The apps behind the data, the freshest first: what each shares and how old its newest record is. */
export function sharedBy(kind: string, look: PhoneLook, now: number): { package: string; app: string; what: string; newest: string }[] {
  const parts = KINDS[kind]?.parts ?? {};
  const apps = new Map<string, { app: string; has: Set<string>; at: number }>();
  for (const s of look.sources) {
    const entry = apps.get(s.package) ?? { app: s.app, has: new Set<string>(), at: 0 };
    entry.has.add(s.kind);
    entry.at = Math.max(entry.at, Date.parse(s.newest));
    apps.set(s.package, entry);
  }
  return [...apps]
    .sort(([, a], [, b]) => b.at - a.at)
    .map(([id, a]) => {
      const what = Object.keys(parts).filter((part) => a.has.has(part)).map((part) => parts[part]).join(", ");
      return { package: id, app: a.app, what: what.charAt(0).toUpperCase() + what.slice(1), newest: relativeTime(a.at, now) };
    });
}

/** Apps on this phone that can share this kind and have shared nothing: not let write yet, or let and still silent. */
export function couldShare(look: PhoneLook): { package: string; app: string; allowed: boolean }[] {
  const sharing = new Set(look.sources.map((s) => s.package));
  return look.apps.filter((app) => !sharing.has(app.package));
}

/** The page's rows in KINDS' order: in front those wanted most and whatever is connected, behind More the others. */
export function pageKinds(kinds: PhoneKind[]): { front: PhoneKind[]; more: PhoneKind[] } {
  const order = Object.keys(KINDS);
  const sorted = [...kinds].sort((a, b) => order.indexOf(a.kind) - order.indexOf(b.kind));
  const front = (k: PhoneKind) => !KINDS[k.kind]!.more || isConnected(k);
  return { front: sorted.filter(front), more: sorted.filter((k) => !front(k)) };
}

/** The person connected it, whether or not it can be read just now. */
export const isConnected = (kind: PhoneKind): boolean => kind.state === "connected" || kind.state === "taken_back" || kind.state === "old_computer";

/** What Mewla may read of a kind, in a word or two at the end of its row. */
export function allowedShare(kind: PhoneKind): string {
  const words = KINDS[kind.kind];
  if (words?.onlyActs) return "On";
  for (const [choice, word] of Object.entries(words?.choices ?? {})) if (kind.allowed.includes(choice)) return word;
  const parts = words?.parts ?? {};
  const all = Object.keys(parts);
  const missing = all.filter((part) => !kind.allowed.includes(part));
  if (!missing.length) return "All";
  if (missing.length === 1) return `All but ${parts[missing[0]!]}`;
  if (missing.length === all.length - 1) return `Only ${parts[all.find((part) => !missing.includes(part))!]}`;
  return `${all.length - missing.length} of ${all.length}`;
}
