// Test only: two Macs (this Mac, Desk, and another, Lab) under Settings › Permissions' Allow and Restart Mewla, as the app meets
// them: this Mac's host guide (`app.permissionGuide`, client/macos main.rs and permissions.rs: `{permission}` answers
// `{step, listed, guide}`, `{guide}` how that guide stands (`state`, `dialog`, `settings`, and from hosts that say them
// the list as the panel sees it, `listed`, and whether the panel's Can't find Mewla? is open, `help`), `{given, guide}`
// and `{close}` end it) and each Mac's daemon over `/agent-use` (GET its reading, a grant waiting for a restart with
// `restart_for`; POST `{follow}`, `{fix: "open_settings"}` or `{restart: true}`, which answers and then restarts that
// daemon: away for a few reads, then back with what the new process reads). Synthetic only.
//
// What the person does in macOS (a switch in System Settings, closing the panel) is played here, never through the
// app: the tests only press the app. A held answer is the one its request got (a reading as it was when asked),
// delivered when released, the way a slow link delivers it.
import { open } from "nsh/test";
import { paired, phoneHost } from "../../testing/fixtures";

export type Perm = "screen_recording" | "accessibility";
export const SR: Perm = "screen_recording";
export const AX: Perm = "accessibility";
const PERMS: Perm[] = [SR, AX];
type Row = "none" | "off" | "on";
type GuideState = "waiting" | "shown" | "given" | "closed" | "replaced" | "ended";
export type Kind = "host" | "get" | "post";

export interface Mac {
  name: string;
  url: string;
  rows: Record<Perm, Row>;
  /** Screen Recording counts in this daemon process (a grant given after it started waits for a restart). */
  srLive: boolean;
  /** Listed by macOS, but the person does not see Mewla's row in System Settings. */
  unseen: Partial<Record<Perm, boolean>>;
  asked: Partial<Record<Perm, number>>;
  dialog: Partial<Record<Perm, boolean>>;
  /** System Settings is open on this permission's list. */
  settings: Perm | null;
  guides: Map<number, { perm: Perm; state: GuideState }>;
  newest: number;
  live: number | null;
  followed: Partial<Record<Perm, boolean>>;
  /** How many of the next requests of a kind are held. */
  hold: Partial<Record<Kind, number>>;
  held: { kind: Kind; go: () => void; value: unknown }[];
  /** Hold the grant read a guide's watch makes right after it reads the guide by its id (not the page's own read). */
  holdWatchRead: boolean;
  watchReadNext: boolean;
  /** The next POST fails with this error (the daemon's answer, 500). */
  postFails: string | null;
  /** An update replaced the app: a grant reads restart (`restart_for: "update"`) until Mewla starts again, given or not. */
  updated: Partial<Record<Perm, boolean>>;
  /** An older daemon: no `restart_for` on a grant waiting for a restart. */
  oldDaemon: boolean;
  /** The panel's Can't find Mewla? is open (the host says `help`); a host that does not say leaves it out. */
  help: Partial<Record<Perm, boolean>>;
  /** The host says `listed` and `help` on a guide's status (the current host); false for an older one. */
  hostSaysList: boolean;
  /** What `{restart: true}` does: restarts (the new process reads the grants afresh), fails (500), or restarts with
   * nothing changed (the grant still waits). */
  restart: "works" | "fails" | "no_effect" | "same_process";
  /** The daemon names its process on each reading (`computer.started`, 30e75393b); an older one does not. */
  namesProcess: boolean;
  /** Its process: a restart that happened, or the person quitting and opening Mewla again, starts a new one. */
  process: number;
  /** macOS's request lists Mewla (switched off) with its dialog; false: it lists nothing and shows nothing (a row of
   * another signature, a restriction), so permissions.rs `decide` waits its 2 s and answers add. */
  promptLists: boolean;
  /** `/daemon-update`'s answer (none: not served). */
  update?: Record<string, unknown>;
  /** Reads the daemon is away for (refused) after a restart it accepted. */
  away: number;
}

export function mac(name: string, url: string, rows: Partial<Record<Perm, Row>> = {}): Mac {
  const r = { screen_recording: "on" as Row, accessibility: "on" as Row, ...rows };
  return {
    name, url, rows: r, srLive: r.screen_recording === "on", unseen: {}, asked: {}, dialog: {}, settings: null, guides: new Map(), newest: 0, live: null,
    followed: {}, hold: {}, held: [], holdWatchRead: false, watchReadNext: false, postFails: null, updated: {}, oldDaemon: false, help: {}, hostSaysList: true,
    restart: "works", away: 2, namesProcess: false, process: 1, promptLists: true,
  };
}

export function grant(m: Mac, p: Perm): "granted" | "restart" | "off" | "missing" {
  if (m.updated[p]) return "restart";
  const row = m.rows[p];
  if (row === "on") return p === SR && !m.srLive ? "restart" : "granted";
  return row === "off" ? "off" : "missing";
}

/** Why a grant waits for a restart, as daemon/screen restartReason says it (none from an older daemon). */
function restartFor(m: Mac, p: Perm): "grant" | "update" | undefined {
  if (m.oldDaemon || grant(m, p) !== "restart") return undefined;
  return m.updated[p] ? "update" : "grant";
}

function reading(m: Mac): Record<string, unknown> {
  const permissions = PERMS.map((id) => {
    const why = restartFor(m, id);
    return { id, name: id === SR ? "Screen Recording" : "Accessibility", state: grant(m, id), ...(why ? { restart_for: why } : {}) };
  });
  const first = permissions.find((p) => p.state !== "granted");
  const started = m.namesProcess ? { started: `2026-12-14T00:00:0${m.process}Z#${m.process}` } : {};
  const computer = first
    ? { state: "permission", summary: `Mewla needs ${first.name} on this computer for agents to use the screen.`, fix: "open_settings", permission: first.id, permissions, ...started }
    : { state: "ready", summary: "Agents can use this computer's screen.", permissions, ...started };
  return { enabled: true, browser: { state: "ready", summary: "Extension on" }, computer };
}

/** The answer now, or held: computed now (as the daemon or host had it), delivered on release. */
function answer<T>(m: Mac, kind: Kind, value: T): T | Promise<T> {
  if (!m.hold[kind]) return value;
  m.hold[kind]! -= 1;
  return new Promise((resolve) => m.held.push({ kind, go: () => resolve(value), value }));
}

export function holdNext(m: Mac, kind: Kind, count = 1): void {
  m.hold[kind] = (m.hold[kind] ?? 0) + count;
}
/** Hold the next grant read of a guide's watch (the one after its `{guide}` status read). */
export function holdWatchRead(m: Mac): void {
  m.holdWatchRead = true;
}
export const heldCount = (m: Mac, kind?: Kind) => m.held.filter((h) => !kind || h.kind === kind).length;
/** What the held answers say (a reading's grants), for a test to show what it let go. */
export const heldSays = (m: Mac) => m.held.map((h) => {
  const body = (h.value as { body?: string })?.body;
  try {
    const perms = (JSON.parse(body ?? "{}") as { computer?: { permissions?: { id: string; state: string }[] } }).computer?.permissions;
    return `${h.kind}:${perms ? perms.map((p) => `${p.id}=${p.state}`).join(",") : JSON.stringify(h.value)}`;
  } catch {
    return `${h.kind}:${JSON.stringify(h.value)}`;
  }
});
export function release(m: Mac): void {
  m.hold = {};
  m.held.splice(0).forEach((h) => h.go());
}

// --- What the person does in macOS ----------------------------------------------------------------------------------

/** The switch in System Settings' list (only open on that list, a row there, one the person sees). */
export function switchOn(m: Mac, p: Perm): boolean {
  if (m.settings !== p || m.rows[p] !== "off" || m.unseen[p]) return false;
  m.rows[p] = "on";
  return true;
}
/** Given straight in System Settings, not through Mewla (no guide, no follow). */
export function givenElsewhere(m: Mac, p: Perm): void {
  m.rows[p] = "on";
}
export function switchOff(m: Mac, p: Perm): void {
  if (m.rows[p] === "on") m.rows[p] = "off";
  if (p === SR) m.srLive = false;
}
/** The person quits Mewla and opens it again: a new process, the grant read afresh only if macOS counts it now (`counts`). */
export function quitAndOpen(m: Mac, counts = false): void {
  m.process += 1;
  if (counts) m.srLive = m.rows.screen_recording === "on";
}
/** The panel's Can't find Mewla? (open, or closed again): what the host then says on the guide's status. */
export function panelHelp(m: Mac, p: Perm, open: boolean): void {
  m.help[p] = open;
}
/** The panel's close button: that guide ends, closed. */
export function closePanel(m: Mac): void {
  if (m.live !== null) setGuide(m, m.live, "closed");
  m.live = null;
}

function setGuide(m: Mac, id: number, state: GuideState): void {
  const g = m.guides.get(id);
  if (g) g.state = state;
}

// --- The host and the daemons ---------------------------------------------------------------------------------------

export type Seen = { at: number; kind: Kind; url?: string; data: Record<string, unknown>; answer?: unknown };

/** This Mac's host guide, as main.rs answers each call. */
export function guideHost(m: Mac, log: Seen[]) {
  return {
    "app.permissionGuide": (data: Record<string, unknown>) => {
      const seen: Seen = { at: Date.now(), kind: "host", data };
      log.push(seen);
      if (typeof data.guide === "number" && data.given === undefined) {
        const g = m.guides.get(data.guide);
        const list = (p: Perm) => (m.rows[p] === "on" ? "granted" : m.rows[p] === "off" ? "off" : "missing");
        const status = g
          ? { state: g.state, dialog: Boolean(m.dialog[g.perm]), settings: m.settings === g.perm, ...(m.hostSaysList ? { listed: list(g.perm), help: Boolean(m.help[g.perm]) } : {}) }
          : { state: "replaced", dialog: false, settings: false };
        seen.answer = status;
        if (m.holdWatchRead) m.watchReadNext = true;
        return answer(m, "host", status);
      }
      if (typeof data.given === "string") {
        const id = typeof data.guide === "number" ? data.guide : m.live;
        if (id !== null) setGuide(m, id, "given");
        if (m.live === id) m.live = null;
        return null;
      }
      if (typeof data.permission !== "string") {
        // {close: id} or {}: that guide's panel, or whatever is open.
        const id = typeof data.close === "number" ? data.close : m.live;
        if (id !== null && m.live === id) {
          setGuide(m, id, "closed");
          m.live = null;
        }
        return null;
      }
      const p = data.permission as Perm;
      const id = ++m.newest;
      if (m.live !== null) setGuide(m, m.live, "replaced");
      // permission_flow.rs first_step / after_ask.
      let step: "asked" | "turn_on" | "add" | "granted";
      const at = m.asked[p];
      if (m.rows[p] === "on") step = "granted";
      else if (at !== undefined && (Date.now() - at < 3_000 || m.dialog[p])) step = "asked";
      else if (m.rows[p] === "off") step = "turn_on";
      else if (at !== undefined) step = "add";
      else if (m.promptLists) {
        m.asked[p] = Date.now();
        m.rows[p] = "off";
        m.dialog[p] = true;
        step = "asked";
      } else {
        // Asked, and macOS lists nothing new: after decide's 2 s, System Settings with the panel to add Mewla.
        m.asked[p] = Date.now();
        m.settings = p;
        m.guides.set(id, { perm: p, state: "shown" });
        m.live = id;
        seen.answer = { step: "add", listed: "missing", guide: id };
        const late = seen.answer;
        return new Promise((resolve) => setTimeout(() => resolve(answer(m, "host", late)), 2_000));
      }
      const opens = step === "turn_on" || step === "add";
      if (opens) m.settings = p;
      m.guides.set(id, { perm: p, state: step === "granted" ? "given" : opens ? "shown" : "waiting" });
      m.live = step === "granted" ? null : id;
      const listed = m.rows[p] === "on" ? "granted" : m.rows[p] === "off" ? "off" : "missing";
      seen.answer = { step, listed, guide: id };
      return answer(m, "host", seen.answer);
    },
  };
}

/** Each Mac's `/agent-use`. A followed Screen Recording grant given since: the daemon starts again in place after the read that sees it. */
export function daemons(macs: Mac[], log: Seen[]) {
  const json = (status: number, body: unknown) => ({ status, headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
  const out: Record<string, (request: { body?: string | null }) => unknown> = {};
  for (const m of macs) {
    const url = m.url.replace(/^ws/, "http").replace(/\/ws$/, "") + "/agent-use";
    let away = 0;
    out[`GET ${url}`] = () => {
      if (away > 0) {
        // Restarting: this daemon does not answer (the app reads again).
        away -= 1;
        log.push({ at: Date.now(), kind: "get", url, data: {}, answer: "away" });
        if (away === 0) m.process += 1;
        if (away === 0 && m.restart === "works") {
          // The new process: grants read afresh, an update's wait over (given or not, as macOS holds it).
          m.srLive = m.rows.screen_recording === "on";
          m.updated = {};
        }
        return json(503, { error: "daemon restarting" });
      }
      const now = json(200, reading(m));
      log.push({ at: Date.now(), kind: "get", url, data: {}, answer: (JSON.parse(now.body) as { computer: { permissions: unknown } }).computer.permissions });
      if (m.watchReadNext) {
        // The watch's read: it follows the guide's status read.
        m.watchReadNext = false;
        m.holdWatchRead = false;
        m.hold.get = (m.hold.get ?? 0) + 1;
      }
      if (m.followed.screen_recording && m.rows.screen_recording === "on" && !m.srLive) {
        m.srLive = true;
        m.followed.screen_recording = false;
      }
      return answer(m, "get", now);
    };
    if (m.update) out[`GET ${url.replace(/\/agent-use$/, "/daemon-update")}`] = () => json(200, m.update);
    out[`POST ${url}`] = (request) => {
      let body: Record<string, unknown> = {};
      try {
        body = JSON.parse(request.body ?? "{}") as Record<string, unknown>;
      } catch {
        // logged as is
      }
      log.push({ at: Date.now(), kind: "post", url, data: body });
      if (body.follow === SR || body.follow === AX) m.followed[body.follow as Perm] = true;
      if (body.restart === true) {
        // agentuse RestartForPermission: only while a grant waits for it; answers, then restarts.
        if (!PERMS.some((p) => grant(m, p) === "restart")) return answer(m, "post", json(409, { error: "no permission waits for Mewla to restart" }));
        if (m.restart === "fails") return answer(m, "post", json(500, { error: "restart Mewla: exit status 1" }));
        const before = json(200, reading(m));
        // Accepted, and the same process answers on (no restart happened): no sign of one.
        away = m.restart === "same_process" ? 0 : m.away;
        return answer(m, "post", before);
      }
      if (body.fix === "open_settings") {
        const p = (reading(m).computer as { permission?: Perm }).permission;
        if (p && !m.postFails) m.settings = p;
      }
      const failed = m.postFails;
      m.postFails = null;
      return answer(m, "post", failed ? json(500, { error: failed }) : json(200, reading(m)));
    };
  }
  return out;
}

// --- The app --------------------------------------------------------------------------------------------------------

export const DESK_URL = "ws://127.0.0.1:1/ws";
export const LAB_URL = "ws://127.0.0.1:2/ws";
export const deskAgentUse = DESK_URL.replace(/^ws/, "http").replace(/\/ws$/, "") + "/agent-use";
export const labAgentUse = LAB_URL.replace(/^ws/, "http").replace(/\/ws$/, "") + "/agent-use";
const APP = "../../FakeDaemonApp.tsx";
const pairing = {
  expires_at: "2099-01-01T00:00:00Z", daemon_id: "a".repeat(64), daemon_public_key: "b".repeat(64),
  phone_address: "Mewla Relay", phone_link: "mewla://settings?p=phone", phone_relay: true, phone_qr: { size: 1, rows: ["1"] },
};

export type App = Awaited<ReturnType<typeof open>>;
export interface Macs {
  app: App;
  log: Seen[];
  desk: Mac;
  lab: Mac;
  current(): string;
}

/** Mewla for Mac on Desk (this Mac's own daemon, s1) with Lab (s2) paired; `current` is the one in use. */
export async function openMacs(desk: Mac, lab: Mac, current: "s1" | "s2" = "s1"): Promise<Macs> {
  const log: Seen[] = [];
  const storage = {
    ...paired,
    "mewla:v3:servers": JSON.stringify([
      { id: "s1", name: desk.name, url: desk.url, daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64) },
      { id: "s2", name: lab.name, url: lab.url, daemonId: "c".repeat(64), daemonPublicKey: "d".repeat(64) },
    ]),
    "mewla:v1:current_server_id": current,
  };
  const host = phoneHost({ brain: { chat_thread_id: "t-now" }, conversations: { "brain-host": [] } }, { "app.pairing": () => pairing, ...guideHost(desk, log) });
  const app = await open(APP, { platform: "macos", width: 1280, height: 800, storage, host, network: daemons([desk, lab], log) as never });
  return { app, log, desk, lab, current: () => app.storage()["mewla:v1:current_server_id"] ?? "" };
}

export const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

/**
 * nsh's waits settle every request they see, so a held answer is caught under a pending wait (app time runs on), the
 * test acts meanwhile (concurrent presses, the person in macOS), then the answer is let go.
 */
export async function whileHeld(o: Macs, m: Mac, kind: Kind, act: () => Promise<void>, settle = 6_000, after?: () => void): Promise<boolean> {
  const waiting = o.app.wait(after ? 300 : settle);
  const t0 = Date.now();
  while (!heldCount(m, kind) && Date.now() - t0 < 15_000) await sleep(20);
  const held = heldCount(m, kind) > 0;
  await act();
  release(m);
  await waiting;
  // What the screen shows from the release on, step by step (a leak may last only until the next read).
  if (after) {
    for (let t = 0; t < settle; t += 100) {
      after();
      await o.app.wait(100);
    }
    after();
  }
  return held;
}

/** A press made while something is held: it ends once the held answer goes, so it is waited on separately. */
export async function pressDuring(app: App, selector: string, until: () => boolean, timeout = 10_000): Promise<Promise<unknown>> {
  const pressing = app.press(selector);
  const t0 = Date.now();
  while (!until() && Date.now() - t0 < timeout) await sleep(20);
  return pressing;
}
