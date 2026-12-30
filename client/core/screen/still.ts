import { signedFetch } from "../more/daemon";
import type { StoredServer } from "../storedServerContract";
import { ScreenRequestError, type AgentDisplay } from "./screen";

/**
 * The small picture of an agent's screen that stands in a chat (the daemon's `/display/picture`): the live one while the
 * agent works, the last one kept once it is done, and what the agent does on it now in a few words.
 */

/** What an agent does on its screen: the daemon's agentstep.Step. */
export interface ScreenStep {
  do: "open" | "back" | "click" | "type" | "choose" | "scroll" | "read" | "wait" | "key" | "work" | (string & {});
  /** A site for open, a control's name for click, type and choose. */
  what?: string;
}

/** From when to when a Worker's kept pictures are (Unix ms), and the Work it did. */
export interface KeptPictures {
  id: string;
  work?: string;
  first: number;
  last: number;
  /** When it began to use its screen, each after a rest. */
  starts?: number[];
}

export interface Still {
  /** The live picture's number; 0 for a kept one. */
  seq: number;
  at: number;
  width: number;
  height: number;
  /** The picture, as an image source. */
  src: string;
  /** The page's colour at the picture's foot. */
  edge?: string;
}

/** The computer answers a request for the next picture within 10 s; the rest is the way there and back. */
const PICTURE_TIMEOUT_MS = 20_000;

/**
 * One picture of a Worker's screen: the live one after the one numbered `after` (it waits for a change: "same" when
 * none came), else the last kept one; or the last kept one from before a time. Null when there is none. `fit`: the shape
 * the page is laid out in for this phone while it asks.
 */
export async function requestStill(server: StoredServer, worker: string, which: { after?: number; before?: number; fit?: string } = {}): Promise<Still | "same" | null> {
  const query: Record<string, string> = { worker };
  if (which.after) query.after = String(which.after);
  if (which.before) query.before = String(which.before);
  if (which.fit) query.fit = which.fit;
  const response = await signedFetch(server, "GET", "/display/picture", "mewla-display", { query, timeoutMs: PICTURE_TIMEOUT_MS });
  if (response.status === 204) return "same";
  if (response.status === 404) return null;
  if (!response.ok) throw new ScreenRequestError("No picture", response.status);
  return parseStill(await response.text());
}

export function parseStill(body: string): Still | null {
  let raw: Record<string, unknown>;
  try {
    raw = JSON.parse(body) as Record<string, unknown>;
  } catch {
    return null;
  }
  const { seq, at, width, height, webp, edge } = raw ?? {};
  if (typeof webp !== "string" || !webp || typeof width !== "number" || typeof height !== "number" || width <= 0 || height <= 0) return null;
  return {
    seq: typeof seq === "number" ? seq : 0,
    at: typeof at === "number" ? at : 0,
    width,
    height,
    src: `data:image/webp;base64,${webp}`,
    edge: typeof edge === "string" && /^#[0-9a-f]{6}$/i.test(edge) ? edge : undefined,
  };
}

/** The kept pictures of the display list, without what is not one. */
export function parseKept(raw: unknown): KeptPictures[] {
  if (!Array.isArray(raw)) return [];
  return raw.filter((k): k is KeptPictures => typeof k?.id === "string" && typeof k.first === "number" && typeof k.last === "number");
}

/** An agent acts on its screen: during a call, and between two calls a moment apart. */
const ACTING_S = 45;

export function screenActs(display: Pick<AgentDisplay, "idle_s" | "stopped" | "handoff"> | undefined, running: boolean): boolean {
  return Boolean(display) && running && !display!.stopped && !display!.handoff && (display!.idle_s ?? 0) <= ACTING_S;
}

/** Words written in Chinese: its characters, and no kana or hangul beside them. */
export function saysChinese(text: string): boolean {
  return /\p{Script=Han}/u.test(text) && !/[\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}]/u.test(text);
}

/** What the agent does now, in a few words of the language its task is written in (`like`: the task's title). */
export function stepWords(step: ScreenStep | undefined, like: string, page?: string): string {
  if (!step) return "";
  const what = step.what?.trim() ?? "";
  if (saysChinese(like)) {
    switch (step.do) {
      case "open": return what ? `正在打开 ${what}` : "正在打开网页";
      case "back": return "返回上一页";
      case "click": return what ? `点「${what}」` : "在页面上点击";
      case "type": return what ? `在「${what}」里输入` : "正在输入";
      case "choose": return what ? `在「${what}」里选择` : "正在选择";
      case "scroll": return page ? `往下看 ${page}` : "往下看";
      case "read": return page ? `正在读 ${page}` : "正在读页面";
      case "wait": return "等页面加载";
      case "key": return "按键盘";
      default: return page ? `正在操作 ${page}` : "正在操作页面";
    }
  }
  switch (step.do) {
    case "open": return what ? `Opening ${what}` : "Opening a page";
    case "back": return "Going back";
    case "click": return what ? `Pressing “${what}”` : "Pressing on the page";
    case "type": return what ? `Typing in “${what}”` : "Typing";
    case "choose": return what ? `Choosing in “${what}”` : "Choosing";
    case "scroll": return page ? `Scrolling ${page}` : "Scrolling";
    case "read": return page ? `Reading ${page}` : "Reading the page";
    case "wait": return "Waiting for the page";
    case "key": return "Pressing a key";
    default: return page ? `Working on ${page}` : "Working on the page";
  }
}

/** The host as a person says it. */
export function siteName(page: string | undefined): string {
  return (page ?? "").replace(/^www\./, "");
}

/** Which picture a card shows. */
export interface CardScreen {
  worker: string;
  /** The Worker's screen now; else what is kept of it, before `before` when that is set. */
  live: boolean;
  before?: number;
}

/** From when a card's turn is, to when the next one of the same screen begins (Unix ms; none: it is the newest). */
export interface CardSpan {
  since: number;
  until?: number;
}

/** A display has something of its agent's on it. */
const drawn = (display: AgentDisplay) => (display.browser ?? 0) > 0 || display.apps > 0;

/** The phone's clock and the computer's are this close. */
const CLOCKS_MS = 5_000;

/**
 * The screen one card shows, or null when its turn had none: a Work's (`work`), or a Session's own (`worker`). The
 * newest card has the live screen; an earlier one the last picture from before the next began, and only one taken in its
 * own turn.
 */
export function cardScreen(of: { work?: string; worker?: string }, span: CardSpan, displays: readonly AgentDisplay[], kept: readonly KeptPictures[]): CardScreen | null {
  const mine = (id: string, work: string | undefined) => (of.worker ? id === of.worker : Boolean(of.work) && work === of.work);
  if (span.until === undefined) {
    const live = displays.filter((d) => mine(d.id, d.work) && drawn(d)).sort((a, b) => (a.idle_s ?? 0) - (b.idle_s ?? 0))[0];
    if (live && (live.idle_s ?? 0) * 1000 <= Math.max(0, Date.now() - span.since) + CLOCKS_MS) return { worker: live.id, live: true };
  }
  const past = kept.filter((k) => mine(k.id, k.work) && k.last >= span.since && (span.until === undefined || k.first < span.until)).sort((a, b) => b.last - a.last)[0];
  if (!past) return null;
  return { worker: past.id, live: false, before: span.until };
}

/** The first reply that names a Work may come a moment after its Worker's first picture. */
const LEAD_MS = 120_000;

/**
 * Each reply's place in its Work's story: for a Work named in several replies, when each was said, so a picture goes to
 * the one in whose time it was taken. `says` gives the Works a reply heads a part with.
 */
export function workSpans(replies: readonly { id: string; at: number; works: readonly string[] }[]): Map<string, CardSpan> {
  const out = new Map<string, CardSpan>();
  const last = new Map<string, string>();
  for (const reply of replies) {
    for (const work of reply.works) {
      const key = `${reply.id}\n${work}`;
      if (out.has(key)) continue;
      const before = last.get(work);
      if (before) out.get(before)!.until = reply.at;
      out.set(key, { since: before ? reply.at : reply.at - LEAD_MS });
      last.set(work, key);
    }
  }
  return out;
}
