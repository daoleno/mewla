/**
 * Mewla extension: lets the agents Mewla starts on this computer work in a
 * window of their own in this Chrome, with its logged-in sites.
 *
 * The daemon asks over Chrome's native messaging (only this extension's ID is
 * allowed by the host manifest, so there is no key to copy or leak):
 *   {type: "connect", id, relayUrl, client, label?, bounds?: {left, top, width, height}}
 * and gets back {type: "connected" | "closed" | "error", id, ...}; {type: "note", id, worker, message}
 * is something the Worker should hear about its pages.
 * Each connection gets a new, unfocused window, placed on its bounds (the
 * agent's monitor on the agent screen; minimized when there are none), and a
 * window its pages open goes to the same place; the person's own windows and
 * tabs are never attached, moved, focused or listed. Its tabs are in a tab
 * group named for the Worker, so the person can see whose they are, and any
 * number of Workers can work in this Chrome at once, each in its own window.
 * When the agent is done its window closes with its tabs.
 *
 * In the agent browser (the daemon says so with {type: "role", agent: true})
 * the windows outlive a daemon that goes away for a restart or an update: they
 * keep working, the extension reconnects, and its hello lists them again
 * ({windows: [{id, worker, windowId, bounds?}]}). With no daemon back in
 * AGENT_KEEP_MS they close. The person's Chrome does the same with the windows
 * the daemon laid out on an agent display that outlives it (a Mac's, kept by a
 * helper process while Mewla restarts: the daemon says so with {type: "role",
 * keepsDisplay: true}); they stay where they are, and one the window server
 * moves off it all the same (its display went) closes at once, so it never
 * sits on the person's screen. Its other windows close at once.
 *
 * A window the daemon says to keep ({type: "keep", id, keep: true}: a page the
 * agent left for the person, or one the person holds) stays open when its
 * agent's tools let go of it; the person finishes it in Screen, and the
 * daemon's disconnect closes it then. While kept, its page's host is told as
 * it changes ({type: "page", id, host}), to name it in Screen. A Worker's window
 * is also kept while the Worker is open and its tools restart; the new tools
 * take it back ({type: "rejoin", id, relayUrl, worker} → {type: "rejoined", id,
 * message?}) with every tab in it.
 *
 * A page size an agent pins (a Playwright viewport) in a window the daemon
 * lays out for it (its connect or rejoin says pins: true) is asked of it
 * first ({type: "pin", id, req, bounds: {width, height}} → {type: "pinned", id,
 * req, message?}; 0 x 0 lets go): it lays the window out for that page (on a
 * Mac, while a person views it), which the views then show whole, or says why it
 * cannot (the agent hears that, and the page keeps its size). The hello lists
 * each window's pinned size again for the next daemon.
 */
import { debugLog, drivenAt, openRelayConnection, sendAsPerson } from './relay.js';

const HOST = 'com.mewla.browser';
const NON_DEBUGGABLE_SCHEMES = ['chrome:', 'edge:', 'devtools:', 'chrome-extension:'];
const isNonDebuggableUrl = url => !!url && NON_DEBUGGABLE_SCHEMES.some(s => url.startsWith(s));

// The last of the person's own windows that had the focus. If an agent's
// window takes the focus from it (some desktops focus a window on a click it
// is sent, even with no pointer), it goes straight back.
let personWindowId;
const agentWindowIds = new Set();
const minimizeAgentWindows = new Set();
// Agent windows the person brought onto their own screen, in front (a page left for them, at this computer): the
// focus they take there is the person's, and stays.
const frontWindowIds = new Set();
// Windows being made right now: until they are known as agent windows, a focus
// change to a window nobody has seen yet could be theirs, so it waits.
// The person's window, and when focus left Chrome from it: a window that
// opens and takes the focus right then took it from the person, not from
// another app.
let lostPersonWindowId;
let lostAt = 0;
const createdAt = new Map();
let creating = 0;
let creatingWaiters = [];
function startCreating() { creating++; }
function doneCreating() {
  if (--creating === 0)
    creatingWaiters.splice(0).forEach(resume => resume());
}
chrome.windows.onFocusChanged.addListener(async windowId => {
  if (windowId === chrome.windows.WINDOW_ID_NONE) {
    // The person is in another app: there is no window of Chrome's to hand the
    // focus back to, and handing back a stale one would bring Chrome in front
    // of the app they are using. (Some desktops pass through "no window" for
    // an instant when one opens; see below.)
    if (personWindowId !== undefined) {
      lostPersonWindowId = personWindowId;
      lostAt = Date.now();
    }
    personWindowId = undefined;
    return;
  }
  if (creating > 0 && !agentWindowIds.has(windowId))
    await new Promise(resume => creatingWaiters.push(resume));
  if (!agentWindowIds.has(windowId) || frontWindowIds.has(windowId)) {
    personWindowId = windowId;
    return;
  }
  // The window took the focus because of something the agent did to it (it
  // opened, or a command just reached it): the person's window had it a moment
  // ago, and some desktops pass through "no window" in between. It goes back.
  const agentCaused = Date.now() - (createdAt.get(windowId) ?? 0) < 2500 || Date.now() - (drivenAt.get(windowId) ?? 0) < 500;
  if (personWindowId === undefined && lostPersonWindowId !== undefined &&
      Date.now() - lostAt < 1500 && agentCaused)
    personWindowId = lostPersonWindowId;
  if (personWindowId !== undefined) {
    await chrome.windows.update(personWindowId, { focused: true }).catch(() => {});
    // Without an agent display to put it on, the window the person was in is the only place the agent's
    // can go that is not over theirs: out of the way, still working.
    if (minimizeAgentWindows.has(windowId))
      await chrome.windows.update(windowId, { state: 'minimized' }).catch(() => {});
  }
});

const GROUP_COLORS = ['blue', 'green', 'orange', 'purple', 'cyan', 'pink', 'yellow', 'red', 'grey'];
// The same Worker gets the same color each time.
function groupColor(label) {
  let h = 0;
  for (const c of String(label || '')) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  return GROUP_COLORS[h % GROUP_COLORS.length];
}

/** @type {Map<string, AgentWindow>} */
const sessions = new Map();
/** @type {chrome.runtime.Port | undefined} */
let port;
let backoff = 1000;
// This is the agent browser's extension: its windows outlive the daemon.
let agentBrowser = false;
// The daemon's agent display outlives it (role keepsDisplay): the person's Chrome keeps the windows laid out there.
let displayKept = false;
// The daemon is away: from the host's disconnect until a daemon's role, whatever reconnects are tried meanwhile
// (each sets port until the host, with no daemon to reach, ends again).
let away = false;
let awayPoll;
const AGENT_KEEP_MS = 10 * 60_000;
// What the person's input from Screen may be (AgentWindow.input).
/** The least time between two moves of the agent's pointer told to the person's view, which glides between them. */
const POINTED_GAP_MS = 60;
const INPUT_METHODS = new Set(['Input.dispatchMouseEvent', 'Input.dispatchKeyEvent']);
let keepTimer;

// Questions to the daemon waiting for its answer, by request (askHost).
const asks = new Map();
let nextAsk = 0;
const ASK_MS = 15_000;

/** Asks the daemon something and resolves to its answer, or to undefined with no daemon or no answer in time. */
function askHost(message) {
  if (!port)
    return Promise.resolve(undefined);
  const req = `a${++nextAsk}`;
  return new Promise(resolve => {
    const timer = setTimeout(() => { asks.delete(req); resolve(undefined); }, ASK_MS);
    asks.set(req, answer => { clearTimeout(timer); asks.delete(req); resolve(answer); });
    tell({ ...message, req });
  });
}

const sameSize = (a, b) => (a?.width ?? 0) === (b?.width ?? 0) && (a?.height ?? 0) === (b?.height ?? 0);

function tell(message) {
  try { port?.postMessage(message); } catch (error) { debugLog('host gone', error); }
}

const hostOf = url => {
  try { return new URL(url).host; } catch { return ''; }
};

/** The page's area of a window, in the screen's pixels. */
const contentOf = (window, page) => ({
  left: window.left + (window.width - (page.width ?? window.width)),
  top: window.top + (window.height - (page.height ?? window.height)),
  width: page.width ?? window.width,
  height: page.height ?? window.height,
});

const options_bounds = bounds => ({
  left: Math.round(bounds.left),
  top: Math.round(bounds.top),
  width: Math.round(bounds.width),
  height: Math.round(bounds.height),
});

class AgentWindow {
  constructor(id) {
    this.id = id;
    this.worker = '';
    this.bounds = undefined;
    this.windowId = undefined;
    this.groupId = undefined;
    this.connection = undefined;
    this.closed = false;
    // Kept: the window outlives its agent's tools (a page left for the person).
    this.keep = false;
    // The windows this agent's pages opened (a popup, a sign-in, a popup's own popup): they close with it.
    this.opened = new Set();
    // The page sizes its agent pinned, by tab, and the size the window is laid out for (the active tab's, as the
    // daemon took it); pins are asked one at a time.
    this.pins = new Map();
    this.pinned = undefined;
    // That size gave way to the person's view for now (setAside).
    this.aside = false;
    // The daemon lays this window out for its agent's pinned page (connect or rejoin with pins: true).
    this.laysOut = false;
    this._pinning = Promise.resolve();
    // The person's input runs one event at a time, in the order it came: a click's page offset takes a moment,
    // and the keys typed right after it must not reach the page before it.
    this._inputs = Promise.resolve();
    // The tabs zoomed for a picker of their page (picker).
    this.picking = new Set();
    // Why the person's input last could not reach the page ('' when it did), as last told to the daemon.
    this._inputProblem = '';
    this._onUpdated = (tabId, changeInfo, tab) => {
      if (this.reflowed && changeInfo.url !== undefined && tab.active && (tab.windowId === this.windowId || this.reflowed.popups.has(tab.windowId)))
        tell({ type: 'page', id: this.id, host: hostOf(changeInfo.url) });
      else if (this.keep && changeInfo.url !== undefined && tab.active && tab.windowId === this.windowId)
        tell({ type: 'page', id: this.id, host: hostOf(changeInfo.url) });
      // Chrome puts a tab's own zoom back on every navigation (a reload, the next step of a sign-in): laid out
      // for the phone, the page keeps the phone's zoom.
      if (changeInfo.status === 'loading')
        this.picking.delete(tabId);
      if (this.reflowed && changeInfo.status !== undefined && this._laidOut(tab.windowId))
        void this._fit(tabId, this.reflowed.zoom).catch(() => {});
      if (tab.windowId !== this.windowId || this.connection?.attachedTabs.has(tabId))
        return;
      if (changeInfo.url !== undefined && !isNonDebuggableUrl(changeInfo.url))
        this.connection?.attachTab(tab);
    };
    // A tab the agent's tools open in its window joins its tab group.
    this._onCreated = tab => {
      if (tab.windowId === this.windowId && this.groupId !== undefined && tab.groupId !== this.groupId)
        void chrome.tabs.group({ groupId: this.groupId, tabIds: [tab.id] }).catch(() => {});
      // A window the page opened (a popup, a sign-in) appears at the screen's
      // corner, which is not this agent's monitor: it goes there.
      else if (tab.windowId !== this.windowId && tab.openerTabId !== undefined)
        void this._follow(tab);
    };
    this._onRemoved = windowId => {
      if (windowId === this.windowId)
        this.close('The agent window was closed');
      this.opened.delete(windowId);
      this.reflowed?.popups.delete(windowId);
    };
    // While the window is laid out for the phone, a tab that comes to the front is zoomed the same way.
    this._onActivated = ({ tabId, windowId }) => {
      if (this.reflowed && windowId === this.windowId)
        void this._fit(tabId, this.reflowed.zoom).catch(() => {});
      // The window shows another tab: it takes that tab's pinned size, or lets go of the last one's.
      if (windowId === this.windowId && (this.pins.size > 0 || this.pinned))
        void this.pin(undefined, undefined).catch(error => debugLog('pin', error));
    };
    // A navigation's zoom reset reaches here before the page paints: the phone's zoom goes back at once.
    this._onZoomChange = ({ tabId, newZoomFactor }) => {
      if (!this.reflowed || Math.abs(newZoomFactor - this.reflowed.zoom) <= 0.001)
        return;
      void chrome.tabs.get(tabId).then(tab => {
        if (this.reflowed && this._laidOut(tab.windowId))
          return this._fit(tabId, this.reflowed.zoom);
      }).catch(() => {});
    };
  }

  /**
   * A window that one of this agent's pages opened (or a window they opened did) is the agent's: it closes with
   * the agent's window, and it is put where the agent's window is.
   */
  async _follow(tab) {
    const opener = await chrome.tabs.get(tab.openerTabId).catch(() => undefined);
    if (opener === undefined || (opener.windowId !== this.windowId && !this.opened.has(opener.windowId)))
      return;
    if (tab.windowId === this.windowId || this.closed)
      return;
    this.opened.add(tab.windowId);
    if (!this.bounds)
      return;
    await chrome.windows.update(tab.windowId, { ...(this.reflowed?.window ?? this.bounds), state: 'normal' }).catch(() => {});
    if (this.reflowed) {
      this.reflowed.popups.add(tab.windowId);
      await this._fit(tab.id, this.reflowed.zoom);
    }
  }

  /**
   * Lays the window out for the person's phone while they hold it: the page's content takes `bounds.width` x
   * `bounds.height` pixels with the window's top left at `bounds.left`, `bounds.top`, and the tab is zoomed by
   * `zoom`, so the page lays itself out at the phone's width and is drawn at its sharpness. zoom 0 restores the
   * window's place and the tabs' zoom. Answers with the content's area in the screen's pixels and the page's host.
   * front: the person brings the window onto their own screen, at the computer: it takes the focus there.
   */
  async reflow({ req, bounds, zoom, front } = {}) {
    try {
      if (!(zoom > 0)) {
        await this._restore();
        tell({ type: 'reflowed', id: this.id, req });
        return;
      }
      const [tab] = await chrome.tabs.query({ windowId: this.windowId, active: true });
      if (!tab)
        throw new Error('the agent window has no page');
      const before = await chrome.windows.get(this.windowId);
      this.reflowed ??= { saved: { left: before.left, top: before.top, width: before.width, height: before.height }, tabs: new Set(), popups: new Set() };
      this.reflowed.zoom = zoom;
      await this._fit(tab.id, zoom);
      // What the window draws above and beside its page (tabs, toolbar, an infobar) stays at its own size.
      const chromeTop = Math.max(0, before.height - (tab.height ?? before.height));
      const chromeSide = Math.max(0, before.width - (tab.width ?? before.width));
      const window = { left: Math.round(bounds.left), top: Math.round(bounds.top), width: Math.round(bounds.width) + chromeSide, height: Math.round(bounds.height) + chromeTop };
      // The monitor grows for the window just before this; Chrome hears of it a moment later.
      for (let attempt = 0; ; attempt++) {
        try {
          await chrome.windows.update(this.windowId, { ...window, state: 'normal' });
          break;
        } catch (error) {
          if (attempt >= 10 || !/visible screen/i.test(String(error?.message)))
            throw error;
          await new Promise(resolve => setTimeout(resolve, 150));
        }
      }
      // The toolbar can change height with the window: measure once more and make the page exactly the size asked.
      let placed = await chrome.windows.get(this.windowId);
      let page = await chrome.tabs.get(tab.id);
      const short = Math.round(bounds.height) - (page.height ?? 0);
      if (short !== 0 && page.height) {
        window.height += short;
        await chrome.windows.update(this.windowId, { height: window.height });
        placed = await chrome.windows.get(this.windowId);
        page = await chrome.tabs.get(tab.id);
      }
      this.reflowed.window = window;
      // Brought onto the person's own screen: in front, with the focus, until it is put back.
      if (front) {
        frontWindowIds.add(this.windowId);
        await chrome.windows.update(this.windowId, { focused: true }).catch(() => {});
      }
      tell({ type: 'reflowed', id: this.id, req, bounds: contentOf(placed, page), host: hostOf(page.url) });
    } catch (error) {
      tell({ type: 'reflowed', id: this.id, req, message: String(error?.message || error) });
    }
  }

  /** Where the window's page is, in the screen's pixels, laid out for nobody: below the tabs and the address. */
  async where({ req } = {}) {
    try {
      const [tab] = await chrome.tabs.query({ windowId: this.windowId, active: true });
      const placed = await chrome.windows.get(this.windowId);
      if (!tab || this.minimize)
        throw new Error('the agent window shows no page');
      const page = await chrome.tabs.get(tab.id);
      tell({ type: 'reflowed', id: this.id, req, host: hostOf(page.url), bounds: contentOf(placed, page) });
    } catch (error) {
      tell({ type: 'reflowed', id: this.id, req, message: String(error?.message || error) });
    }
  }

  /** The page size the agent pinned gives way to the person's view, or comes back (the daemon says when). */
  async setAside({ req, aside } = {}) {
    try {
      this.aside = !!aside;
      await this.connection?.setAside(this.aside);
      tell({ type: 'reflowed', id: this.id, req });
    } catch (error) {
      tell({ type: 'reflowed', id: this.id, req, message: String(error?.message || error) });
    }
  }

  /**
   * The agent pinned the page of a tab to `size` ({width, height}; null lets go): the window is laid out for the
   * page of the tab it shows (the pinned tab is brought to the front), so the person's view shows that page, whole.
   * It throws the daemon's refusal (a page larger than the window can be), and the tab keeps its earlier size. Only
   * a window the daemon said it lays out (an agent screen's, a Mac agent display's) is asked about: any other keeps
   * its size. With no tab, the window takes its active tab's.
   */
  pin(tabId, size) {
    const run = async () => {
      if (tabId === undefined)
        return await this._pinActive();
      const before = this.pins.get(tabId);
      if (size && this.aside) {
        // It works on: the size it asks for is asked of the daemon again, whatever it was before.
        this.aside = false;
        this.pinned = undefined;
      }
      if (size) {
        this.pins.set(tabId, size);
        const tab = await chrome.tabs.get(tabId).catch(() => undefined);
        if (tab && !tab.active && tab.windowId === this.windowId && this.laysOut && !this.minimize)
          await chrome.tabs.update(tabId, { active: true }).catch(() => {});
      } else {
        this.pins.delete(tabId);
      }
      try {
        await this._pinActive();
      } catch (error) {
        if (before) this.pins.set(tabId, before);
        else this.pins.delete(tabId);
        throw error;
      }
    };
    const job = this._pinning.then(run, run);
    this._pinning = job.catch(() => {});
    return job;
  }

  async _pinActive() {
    if (!this.laysOut || this.minimize || this.windowId === undefined || this.closed)
      return;
    const [tab] = await chrome.tabs.query({ windowId: this.windowId, active: true }).catch(() => []);
    const size = (tab && this.pins.get(tab.id)) || undefined;
    if (sameSize(size, this.pinned))
      return;
    const answer = await askHost({ type: 'pin', id: this.id, bounds: size ?? { width: 0, height: 0 } });
    if (answer?.message)
      throw new Error(answer.message);
    this.pinned = size;
  }

  /** Whether a window is this agent's window or one of its popups while laid out for the phone. */
  _laidOut(windowId) {
    return !!this.reflowed && (windowId === this.windowId || this.reflowed.popups.has(windowId));
  }

  /**
   * The agent's mouse moved over or pressed the page that is laid out for the person: where, as parts of the page's
   * width and height, for their view to show its pointer (the page itself shows none for DevTools' events).
   */
  pointed(tabId, { type, x, y }) {
    const act = { mouseMoved: 'move', mousePressed: 'press', mouseWheel: 'scroll' }[type];
    if (!this.reflowed || !act || (act !== 'press' && Date.now() - (this._pointedAt ?? 0) < POINTED_GAP_MS))
      return;
    this._pointedAt = Date.now();
    // The event counts in the page's own pixels, the tab in its window's: a page zoomed for the phone has fewer.
    const scale = this.connection?.scaleOf(tabId) ?? 1;
    void Promise.all([chrome.tabs.get(tabId), chrome.tabs.getZoom(tabId)]).then(([tab, tabZoom]) => {
      const zoom = tabZoom * scale;
      if (tab?.active && tab.width && tab.height && tab.windowId === this.windowId)
        tell({ type: 'pointer', id: this.id, act, x: x * zoom / tab.width, y: y * zoom / tab.height });
    }).catch(() => {});
  }

  /**
   * Draws a tab's page `zoom` times as large, laid out for a window that much smaller. The agent's tools hold the
   * tab as a rule, and draw it so over every navigation (relay.js, layOut). A page they do not hold (a popup, a
   * window kept for the person after them), and one whose own picker the person opens (picker), is zoomed: Chrome
   * drops that on every navigation, and shows its bubble over the page when it is set again.
   */
  async _fit(tabId, zoom) {
    this.reflowed?.tabs.add(tabId);
    const drawn = await this.connection?.layOut(tabId, this.picking.has(tabId) ? 1 : zoom).catch(error => { debugLog('lay out', error); return false; });
    if (drawn && !this.picking.has(tabId)) {
      if (Math.abs(await chrome.tabs.getZoom(tabId).catch(() => 1) - 1) > 0.001)
        await chrome.tabs.setZoom(tabId, 0).catch(() => {});
      return;
    }
    await chrome.tabs.setZoomSettings(tabId, { mode: 'automatic', scope: 'per-tab' }).catch(() => {});
    // Chrome shows its zoom bubble over the page on every set: a refit at the same scale (a taller view) sets nothing.
    const current = await chrome.tabs.getZoom(tabId).catch(() => 0);
    if (Math.abs(current - zoom) > 0.001)
      await chrome.tabs.setZoom(tabId, zoom);
  }

  /** The agent's tools took hold of a tab, or let go of it: a page laid out for the phone stays so. */
  held(tabId) {
    if (!this.reflowed || this.closed)
      return;
    void chrome.tabs.get(tabId).then(tab => {
      if (this._laidOut(tab.windowId))
        return this._fit(tabId, this.reflowed.zoom);
    }).catch(() => {});
  }

  /**
   * A press at x, y of a tab's page, on a field that opens Chrome's own picker (a list, a calendar), was held back
   * (frames.js): Chrome places and sizes a picker by the tab's zoom only. The page is zoomed until its next one,
   * which looks the same, and pressed there again.
   */
  async picker(tabId, x, y) {
    if (!this.reflowed || (this.connection?.scaleOf(tabId) ?? 1) === 1)
      return;
    this.picking.add(tabId);
    await this._fit(tabId, this.reflowed.zoom);
    // The page lays itself out for its zoom first.
    await new Promise(resolve => setTimeout(resolve, 120));
    for (const type of ['mousePressed', 'mouseReleased'])
      await this.connection?.inputTo(tabId, 'Input.dispatchMouseEvent', { type, x, y, button: 'left', clickCount: 1 });
  }

  /**
   * The daemon went while this window stays on the agent display for the next one: where the window is now (once
   * put back from a phone's layout), to know it if the window server moves it off (moveOffWhileAway).
   */
  async noteAway() {
    this.awayAt = undefined;
    await this.restored;
    const window = this.windowId === undefined ? undefined : await chrome.windows.get(this.windowId).catch(() => undefined);
    if (window && away && !this.closed)
      this.awayAt = { left: window.left, top: window.top };
  }

  async _restore() {
    const reflowed = this.reflowed;
    if (!reflowed)
      return;
    this.reflowed = undefined;
    frontWindowIds.delete(this.windowId);
    // Every tab of the window and its popups, not only the ones zoomed here: one may have come in since.
    const tabs = new Set(reflowed.tabs);
    for (const windowId of [this.windowId, ...reflowed.popups])
      for (const tab of await chrome.tabs.query({ windowId }).catch(() => []))
        tabs.add(tab.id);
    this.picking.clear();
    for (const tabId of tabs) {
      await this.connection?.layOut(tabId, 1).catch(() => {});
      await chrome.tabs.setZoom(tabId, 0).catch(() => {});
    }
    for (const windowId of reflowed.popups)
      await chrome.windows.update(windowId, { ...this.bounds, state: 'normal' }).catch(() => {});
    await chrome.windows.update(this.windowId, { ...(this.bounds ?? reflowed.saved), state: 'normal' }).catch(() => {});
  }

  async open({ relayUrl, bounds, label, pins }) {
    this.laysOut = !!pins;
    const options = { url: 'about:blank', type: 'normal', focused: false };
    this.minimize = !bounds;
    if (!bounds) options.state = 'minimized';
    if (bounds) {
      options.left = Math.round(bounds.left);
      options.top = Math.round(bounds.top);
      options.width = Math.round(bounds.width);
      options.height = Math.round(bounds.height);
    }
    // A new window can take the focus even when asked not to (some desktops
    // give it to any window that appears). If the person's Chrome window had
    // it, hand it straight back; if Chrome wasn't the app they were using,
    // nothing is touched.
    const before = await chrome.windows.getLastFocused().catch(() => undefined);
    startCreating();
    let window;
    try {
      // The agent's own monitor is made as it starts, and a Chrome just up may not know it yet: it refuses a place
      // it takes for off the screen. Asked again until it knows; the agent waited half a minute for nothing (12-30).
      for (const until = Date.now() + 5000; !window;) {
        window = await chrome.windows.create(options).catch(error => {
          if (this.closed || Date.now() > until || !/visible screen/.test(error?.message))
            throw error;
        });
        if (!window)
          await new Promise(resolve => setTimeout(resolve, 100));
      }
      // The daemon let go of this agent while Chrome made its window (a disconnect that came meanwhile found
      // no window to close): it goes at once, and nothing of the agent is left (12-01).
      if (this.closed) {
        await chrome.windows.remove(window.id).catch(() => {});
        throw new Error('The daemon asked to disconnect');
      }
      this.windowId = window.id;
      if (bounds) {
        // A new window ignores the position it is created at on a screen with
        // no window manager; moving it does not.
        this.bounds = options_bounds(bounds);
        await chrome.windows.update(window.id, { ...this.bounds, state: 'normal' }).catch(() => {});
      }
      agentWindowIds.add(window.id);
      if (this.minimize) minimizeAgentWindows.add(window.id);
      createdAt.set(window.id, Date.now());
    } finally {
      doneCreating();
    }
    // The window the person was in: the one known to be theirs, or else the
    // one that had the focus before, if it is not another agent's window.
    if (personWindowId === undefined && before?.focused && !agentWindowIds.has(before.id))
      personWindowId = before.id;
    if (personWindowId !== undefined)
      await chrome.windows.update(personWindowId, { focused: true }).catch(() => {});
    const tab = window.tabs?.[0] ?? (await chrome.tabs.query({ windowId: window.id }))[0];
    await this._group(tab, label);
    // Closed meanwhile: close() took the window, perhaps before it was listed here; its listeners are not to come back.
    if (this.closed) {
      agentWindowIds.delete(window.id);
      minimizeAgentWindows.delete(window.id);
      createdAt.delete(window.id);
      await chrome.windows.remove(window.id).catch(() => {});
      throw new Error('The daemon asked to disconnect');
    }
    chrome.tabs.onCreated.addListener(this._onCreated);
    chrome.tabs.onUpdated.addListener(this._onUpdated);
    chrome.windows.onRemoved.addListener(this._onRemoved);
    chrome.tabs.onActivated.addListener(this._onActivated);
    chrome.tabs.onZoomChange.addListener(this._onZoomChange);
    try {
      await this._connect(relayUrl, [tab]);
    } catch (error) {
      if (!this.closed)
        await this.close(error.message, true);
      throw error;
    }
  }

  /**
   * The window's agent's tools came back (12-07: Claude restarted a Session's MCP servers, and the Worker's Apple
   * account page closed with the old ones): a window kept as they went is connected to the new ones' relay, with
   * every tab in it, where it is. Tools that still hold a window that is not kept are another agent's at work: the
   * new ones get a window of their own.
   */
  async rejoin({ relayUrl, pins }) {
    this.laysOut = !!pins;
    if (this.closed || (this.connection && !this.keep))
      throw new Error('the window is not kept for its agent\'s tools');
    const tabs = (await chrome.tabs.query({ windowId: this.windowId })).filter(tab => !isNonDebuggableUrl(tab.url));
    await this._connect(relayUrl, tabs);
  }

  /** Connects the window to the agent's tools' relay, with these tabs; tools it had before let go of it. */
  async _connect(relayUrl, tabs) {
    const connection = await openRelayConnection(relayUrl, this);
    if (this.closed) {
      connection.close('The daemon asked to disconnect');
      throw new Error('The daemon asked to disconnect');
    }
    const before = this.connection;
    this.connection = connection;
    connection.onclose = () => {
      // Tools that came after these have the window.
      if (this.connection !== connection)
        return;
      // A page left for the person, or a window kept for its agent's next tools, stays open; these are gone.
      if (this.keep && !this.closed) {
        this.connection = undefined;
        return;
      }
      void this.close('The agent finished');
    };
    // What the agent should hear about its pages (Chrome took one and did not give it back), with its next call.
    connection.onnote = text => tell({ type: 'note', id: this.id, worker: this.worker, message: text });
    before?.close('Its agent\'s new tools took the window');
    for (const tab of tabs)
      connection.attachTab(tab);
    connection.didInitialize();
  }

  // quiet: the open failed, and the failure itself is what the daemon hears.
  // The window's first tab goes in a group titled with the Worker's name.
  async _group(tab, label) {
    try {
      this.groupId = await chrome.tabs.group({ tabIds: [tab.id], createProperties: { windowId: this.windowId } });
      await chrome.tabGroups.update(this.groupId, { title: String(label || 'Mewla agent').slice(0, 40), color: groupColor(label) });
    } catch (error) {
      debugLog('tab group', error);
    }
  }

  /**
   * The person's input from Mewla's Screen, to this window's page: a DevTools Input command sent through the
   * debugger its tab is attached with, so it reaches that tab only, wherever the window is and whichever app is in
   * front. A mouse event comes in points from the window's top left and goes to the page at the same place.
   * Events run in order. Input that cannot reach the page is told to the daemon ({type: "input", id, message}),
   * once until it reaches the page again ({type: "input", id}).
   */
  input(event = {}) {
    this._inputs = this._inputs
      .then(() => this._deliver(event))
      .catch(error => String(error?.message || error))
      .then(problem => this._tellInput(problem));
    return this._inputs;
  }

  _tellInput(problem) {
    if (problem === this._inputProblem || this.closed)
      return;
    this._inputProblem = problem;
    tell(problem ? { type: 'input', id: this.id, message: problem } : { type: 'input', id: this.id });
  }

  /**
   * Sends one event to the page the window shows (the tab the agent acts in: relay.js makes it the active one);
   * answers why it could not, or '' when it went (or belongs to no page). It goes through the agent's debugger while
   * its tools hold the tab, else through the extension's own: a tab Chrome took from the agent, or a window kept for
   * the person after its agent's tools let go, takes the person's input all the same.
   */
  async _deliver({ method, params } = {}) {
    if (!INPUT_METHODS.has(method))
      return '';
    if (this.windowId === undefined)
      return 'the agent window is gone';
    const [tab] = await chrome.tabs.query({ windowId: this.windowId, active: true }).catch(() => []);
    if (!tab)
      return 'the agent window has no page';
    if (isNonDebuggableUrl(tab.pendingUrl || tab.url))
      return "the page in front is one of Chrome's own, which takes no input from Screen";
    const send = (m, p) => this.connection ? this.connection.inputTo(tab.id, m, p) : sendAsPerson(tab.id, m, p);
    const event = { ...params };
    if (method === 'Input.dispatchMouseEvent') {
      // What lies above and beside the page in the window: its tabs, toolbar and any infobar. A page its agent pinned
      // to a size (this.pinned) measures that size, not its window's, so the window and the tab say it then.
      const offset = this.pinned && !this.aside ? await this._chromeOffset(tab) : await send('Runtime.evaluate', {
        expression: '[window.outerWidth - window.innerWidth, window.outerHeight - window.innerHeight]',
        returnByValue: true,
      }).catch(() => undefined);
      const [left, top] = offset?.result?.value ?? [0, 0];
      event.x = Number(event.x) - left;
      event.y = Number(event.y) - top;
      if (event.y < 0 || event.x < 0)
        return ''; // on the window's own controls, not the page
      // The daemon counts in the page's own pixels, laid out for the phone or not (agentwindows.go, points); Chrome
      // takes a page drawn larger (layOut) in its window's.
      const scale = this.connection?.scaleOf(tab.id) ?? 1;
      event.x *= scale;
      event.y *= scale;
    }
    await send(method, event);
    return '';
  }

  /** The window's tabs and toolbar beside and above its tab's page, as Chrome measures the window and the tab. */
  async _chromeOffset(tab) {
    const window = await chrome.windows.get(this.windowId).catch(() => undefined);
    if (!window || !tab.width || !tab.height)
      return undefined;
    return { result: { value: [Math.max(0, window.width - tab.width), Math.max(0, window.height - tab.height)] } };
  }

  /** Keeps the window open when its agent's tools let go of it (on), or not; and tells the host of its page. */
  async setKeep(on) {
    this.keep = !!on;
    if (!this.keep) {
      // Its tools already let go: nothing holds it open any more.
      if (!this.connection)
        await this.close('The agent finished');
      return;
    }
    const [tab] = await chrome.tabs.query({ windowId: this.windowId, active: true }).catch(() => []);
    if (tab?.url)
      tell({ type: 'page', id: this.id, host: hostOf(tab.url) });
  }

  async close(reason, quiet) {
    if (this.closed)
      return;
    this.closed = true;
    chrome.tabs.onCreated.removeListener(this._onCreated);
    chrome.tabs.onUpdated.removeListener(this._onUpdated);
    chrome.windows.onRemoved.removeListener(this._onRemoved);
    chrome.tabs.onActivated.removeListener(this._onActivated);
    chrome.tabs.onZoomChange.removeListener(this._onZoomChange);
    this.connection?.close(reason);
    sessions.delete(this.id);
    agentWindowIds.delete(this.windowId);
    minimizeAgentWindows.delete(this.windowId);
    frontWindowIds.delete(this.windowId);
    drivenAt.delete(this.windowId);
    createdAt.delete(this.windowId);
    if (this.windowId !== undefined)
      await chrome.windows.remove(this.windowId).catch(() => {});
    // Every window its pages opened goes with it (12-01: a sign-in popup outlived its agent on the agent display).
    for (const windowId of [...this.opened])
      await chrome.windows.remove(windowId).catch(() => {});
    this.opened.clear();
    if (!quiet)
      tell({ type: 'closed', id: this.id, reason });
    reloadWhenIdle();
  }
}

async function onHostMessage(message) {
  switch (message?.type) {
    case 'connect': {
      if (sessions.has(message.id)) {
        tell({ type: 'error', id: message.id, message: 'already connected' });
        return;
      }
      const session = new AgentWindow(message.id);
      session.worker = String(message.worker || '');
      sessions.set(message.id, session);
      try {
        await session.open(message);
        tell({ type: 'connected', id: message.id, windowId: session.windowId });
      } catch (error) {
        sessions.delete(message.id);
        tell({ type: 'error', id: message.id, message: String(error?.message || error) });
      }
      return;
    }
    case 'rejoin': {
      // The same Worker's new tools take back the window its old ones kept: the answer is rejoined, with a message
      // when they can't (and get a new window instead).
      const session = sessions.get(message.id);
      try {
        if (!session || session.worker !== String(message.worker || ''))
          throw new Error('no such window');
        await session.rejoin(message);
        tell({ type: 'rejoined', id: message.id, windowId: session.windowId });
      } catch (error) {
        tell({ type: 'rejoined', id: message.id, message: String(error?.message || error) });
      }
      return;
    }
    case 'role':
      // The daemon is back: windows kept while it was gone carry on.
      agentBrowser = !!message.agent;
      displayKept = !!message.keepsDisplay;
      clearTimeout(keepTimer);
      keepTimer = undefined;
      away = false;
      clearInterval(awayPoll);
      awayPoll = undefined;
      for (const session of sessions.values())
        session.awayAt = undefined;
      return;
    case 'disconnect':
      await sessions.get(message.id)?.close('The daemon asked to disconnect');
      return;
    case 'keep':
      await sessions.get(message.id)?.setKeep(message.keep);
      return;
    case 'input': {
      const session = sessions.get(message.id);
      if (session)
        await session.input(message.input);
      else
        tell({ type: 'input', id: message.id, message: 'the agent window is gone' });
      return;
    }
    case 'pinned':
      asks.get(message.req)?.(message);
      return;
    case 'reflow': {
      const session = sessions.get(message.id);
      if (session)
        await session.reflow(message);
      else
        tell({ type: 'reflowed', id: message.id, req: message.req, message: 'the agent window is gone' });
      return;
    }
    case 'where':
    case 'aside': {
      const session = sessions.get(message.id);
      if (session)
        await (message.type === 'where' ? session.where(message) : session.setAside(message));
      else
        tell({ type: 'reflowed', id: message.id, req: message.req, message: 'the agent window is gone' });
      return;
    }
    case 'ping':
      tell({ type: 'pong', sessions: [...sessions.keys()], version: chrome.runtime.getManifest().version });
      return;
    case 'reload':
      // The daemon carries a newer extension than this one. Unpacked, its files on disk are the new
      // ones and a reload is the update; from the store, the store updates it and a reload changes
      // nothing (the daemon asks once per version, so that does not repeat). Never while an agent
      // has a window open: a reload would close it.
      if (isNewer(message.version, chrome.runtime.getManifest().version)) {
        reloadForVersion = message.version;
        reloadWhenIdle();
      }
      return;
  }
}

let reloadForVersion;
function reloadWhenIdle() {
  if (reloadForVersion === undefined || sessions.size > 0)
    return;
  reloadForVersion = undefined;
  chrome.runtime.reload();
}

/** Whether dotted version `a` is newer than `b`; anything that is not numbers is not. */
function isNewer(a, b) {
  const parse = v => String(v ?? '').split('.').map(Number);
  const x = parse(a), y = parse(b);
  if (x.some(n => !Number.isInteger(n) || n < 0) || y.some(n => !Number.isInteger(n) || n < 0))
    return false;
  for (let i = 0; i < Math.max(x.length, y.length); i++) {
    const p = x[i] ?? 0, q = y[i] ?? 0;
    if (p !== q)
      return p > q;
  }
  return false;
}

function connectHost() {
  try {
    port = chrome.runtime.connectNative(HOST);
  } catch (error) {
    scheduleReconnect();
    return;
  }
  port.onMessage.addListener(message => void onHostMessage(message));
  port.onDisconnect.addListener(() => {
    const error = chrome.runtime.lastError?.message;
    debugLog('native host disconnected', error);
    port = undefined;
    for (const answer of [...asks.values()])
      answer(undefined);
    // Nobody holds a window for a phone while Mewla is gone: put laid-out windows back for the agents. A window laid
    // out for the page its agent pinned keeps it (the next daemon takes it from the hello).
    const wasAway = away;
    away = true;
    for (const session of sessions.values()) {
      if (session.aside)
        void session.setAside({ aside: false });
    }
    for (const session of sessions.values())
      session.restored = session.pinned ? Promise.resolve() : session._restore().catch(() => {});
    if (agentBrowser || displayKept) {
      // Mewla is restarting or updating: the agents' windows keep working, for a while. In the person's Chrome only
      // those on the agent display, which stays: the others close as before. Where each is is noted once, as the
      // daemon goes, not again at each failed reconnect (by then the window server may have moved it).
      if (!agentBrowser) {
        for (const session of [...sessions.values()]) {
          if (!session.bounds)
            void session.close('The Mewla daemon disconnected');
          else if (!wasAway)
            void session.noteAway();
        }
        awayPoll ??= setInterval(() => void checkAwayWindows(), AWAY_POLL_MS);
      }
      keepTimer ??= setTimeout(() => {
        keepTimer = undefined;
        for (const session of [...sessions.values()])
          void session.close('Mewla did not come back');
      }, AGENT_KEEP_MS);
    } else {
      for (const session of [...sessions.values()])
        void session.close('The Mewla daemon disconnected');
    }
    scheduleReconnect();
  });
  const windows = [...sessions.values()]
    .filter(session => (session.connection || session.keep) && !session.closed)
    .map(session => ({
      id: session.id, worker: session.worker, windowId: session.windowId,
      ...(session.pinned ? { pin: session.pinned } : {}),
      ...(session.bounds ? { bounds: session.bounds } : {}),
    }));
  tell({ type: 'hello', version: chrome.runtime.getManifest().version, windows });
  backoff = 1000;
}

function scheduleReconnect() {
  // Chrome starts the host with the daemon's `mewla agent-use native-host`;
  // when Mewla isn't installed or isn't running the host exits at once. Keep
  // trying, slowly.
  setTimeout(connectHost, backoff);
  backoff = Math.min(backoff * 2, 60_000);
}

// A window kept on the agent display while the daemon is away that the window server moves off it (the display went
// with a helper that ended) is on the person's screen: it closes at once.
// Chrome may not say so for a move the window server makes, so the windows are also looked at every AWAY_POLL_MS.
const AWAY_POLL_MS = 250;
const movedOff = (window, at) => !!at && (Math.abs(window.left - at.left) > 8 || Math.abs(window.top - at.top) > 8);
function closeIfMovedOff(window) {
  if (!away)
    return;
  for (const session of sessions.values())
    if (session.windowId === window.id && movedOff(window, session.awayAt))
      void session.close('The agent display went away');
}
chrome.windows.onBoundsChanged?.addListener(closeIfMovedOff);
async function checkAwayWindows() {
  if (!away) {
    clearInterval(awayPoll);
    awayPoll = undefined;
    return;
  }
  for (const session of [...sessions.values()]) {
    if (!session.awayAt || session.windowId === undefined)
      continue;
    const window = await chrome.windows.get(session.windowId).catch(() => undefined);
    if (window)
      closeIfMovedOff(window);
  }
}

chrome.runtime.onMessage.addListener((message, sender, sendResponse) => {
  if (message?.type === 'status' && sender.id === chrome.runtime.id)
    sendResponse({ connected: !!port, sessions: sessions.size });
  if (message?.type === 'mewla-field' && sender.id === chrome.runtime.id && sender.tab) {
    const window = [...sessions.values()].find(session => session._laidOut(sender.tab.windowId));
    if (window)
      tell({ type: 'field', id: window.id, on: !!message.on });
  }
  if (message?.type === 'mewla-picker' && sender.id === chrome.runtime.id && sender.tab) {
    const window = [...sessions.values()].find(session => session.windowId === sender.tab.windowId);
    void Promise.resolve(window?.picker?.(sender.tab.id, Number(message.x), Number(message.y))).catch(error => debugLog('picker', error));
  }
});
chrome.runtime.onStartup.addListener(() => {});
chrome.runtime.onInstalled.addListener(() => {});
connectHost();
