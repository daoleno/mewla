/**
 * Copyright (c) Microsoft Corporation.
 * Licensed under the Apache License, Version 2.0 (see LICENSE-NOTICE.md).
 *
 * Derived from the Playwright Extension's relayConnection.ts, in plain
 * JavaScript. Changed: tabs the relay creates go to the agent's own window,
 * an agent may remove cookies and site data only of sites it works on, a
 * page Chrome takes from the debugger while it is still open stays the agent's,
 * and a page size the agent pins is the size of its window (see pinOf).
 */

import { SiteDataGuard } from './sitedata.js';

// When each agent window was last driven by its agent (any command it sent): a
// focus change to that window right after one is the agent's doing.
export const drivenAt = new Map();

export function debugLog(...args) {
  console.log('[Mewla]', ...args);
}

// The tabs of agent windows that the person's input from Screen reaches through a debugger of this extension's own,
// because the agent's tools do not hold them: Chrome took the tab from them (another extension's frame) or they let
// go of the window (a page left for the person). One extension has one debugger per tab, so it is let go at once
// when the agent's tools take the tab again, and after a while without input (tabId → idle timer).
const personTabs = new Map();
const PERSON_IDLE_MS = 10_000;
globalThis.chrome?.debugger?.onDetach?.addListener?.(source => {
  if (source?.tabId === undefined || !personTabs.has(source.tabId))
    return;
  clearTimeout(personTabs.get(source.tabId));
  personTabs.delete(source.tabId);
});

/** Whether the person's input holds the tab with a debugger of its own now. */
export function personHolds(tabId) {
  return personTabs.has(tabId);
}

/** Lets go of the person's debugger on the tab, if it has one: the agent's tools take the tab. */
export async function releasePersonTab(tabId) {
  if (tabId === undefined || !personTabs.has(tabId))
    return;
  clearTimeout(personTabs.get(tabId));
  personTabs.delete(tabId);
  await chrome.debugger.detach({ tabId }).catch(() => {});
}

/**
 * Sends one of the person's DevTools commands to a tab the agent's tools do not hold, through the extension's own
 * debugger: attached on first use (other extensions' frames taken out first, as a heal does), kept while the person
 * goes on, and attached again once when Chrome takes it mid-command (a password manager's menu comes back the
 * moment the person's click focuses a field).
 */
export async function sendAsPerson(tabId, method, params) {
  for (let attempt = 0; ; attempt++) {
    if (!personTabs.has(tabId)) {
      await dropForeignFrames(tabId);
      await chrome.debugger.attach({ tabId }, '1.3');
      personTabs.set(tabId, undefined);
      // Clicks and typing focus the page's fields without the window taking the focus from the person's app.
      await chrome.debugger.sendCommand({ tabId }, 'Emulation.setFocusEmulationEnabled', { enabled: true }).catch(() => {});
    }
    clearTimeout(personTabs.get(tabId));
    personTabs.set(tabId, setTimeout(() => void releasePersonTab(tabId), PERSON_IDLE_MS));
    try {
      return await chrome.debugger.sendCommand({ tabId }, method, params);
    } catch (error) {
      if (attempt >= 1 || !TAKEN.test(String(error?.message || error)))
        throw error;
      await releasePersonTab(tabId);
      await sleep(HEAL_RETRY_MS);
    }
  }
}

// The chrome.* commands the Playwright MCP server may invoke, and the events
// forwarded to it.
const ALLOWED_CHROME_COMMANDS = new Set([
  'chrome.debugger.attach',
  'chrome.debugger.detach',
  'chrome.debugger.sendCommand',
  'chrome.tabs.create',
  'chrome.tabs.remove',
]);
const CHROME_EVENT_METHODS = [
  'chrome.debugger.onEvent',
  'chrome.debugger.onDetach',
  'chrome.tabs.onCreated',
  'chrome.tabs.onRemoved',
];

// Chrome takes a tab's debugger from this extension the moment a frame of
// another extension starts loading in it (an extension may not debug another's
// pages), and refuses it back while one is there. A password manager's inline
// menu is such a frame, put into a sign-in when a field gets the focus
// (Bitwarden, 1Password); so is its "save this login?" bar. Chrome reports it
// as target_closed, as it does a closed tab. When the tab is still open, the
// page stays the agent's (heal): the frames are taken out (frames.js), the
// debugger attached again, and what Playwright had turned on in the tab put
// back, while its commands wait; the same Playwright page goes on with its
// state. A heal that cannot get the page back says so to the agent, and the
// window stays.
const HEAL_MS = 8000;
const HEAL_RETRY_MS = 100;
// A page a heal gave up on is tried every second for a minute, then every five, while the agent is connected.
const WATCH_EVERY_MS = 1000;
const WATCH_LATER_MS = 5000;
const WATCH_SOON_MS = 60_000;
const CHILD_DETACH_MS = 50;
const FOREIGN_FRAME = /chrome-extension:\/\/ URL of different extension/;
// A command that failed because Chrome took the tab while it ran.
const TAKEN = /Detached while handling command|Debugger is not attached|chrome-extension:\/\/ URL of different extension/;
// The agent's own steps in a tab (not what Playwright sets up in every tab it is given): the tab they go to is the
// one the agent works in, and its window shows it, so the person's view of the window is the agent's page now.
// A page Playwright is given gets evaluations of its own at once (Runtime.*), so only navigation and input count.
const ACTS_IN_TAB = /^(Page\.(navigate|reload|navigateToHistoryEntry|bringToFront)|Input\.(dispatch\w+|insertText|imeSetComposition)|DOM\.setFileInputFiles)$/;
// What Playwright turns on in a tab that a new debugger session no longer has
// (besides every Domain.enable): put back after a heal, in the order sent.
const SESSION_STATE = new Set([
  'Page.setLifecycleEventsEnabled', 'Page.setInterceptFileChooserDialog', 'Page.setBypassCSP', 'Page.setDownloadBehavior',
  'Target.setAutoAttach', 'Security.setIgnoreCertificateErrors', 'Log.startViolationsReport',
  'Network.setExtraHTTPHeaders', 'Network.setUserAgentOverride', 'Network.setCacheDisabled', 'Network.setBypassServiceWorker',
  'Network.setBlockedURLs', 'Network.emulateNetworkConditions', 'Network.emulateNetworkConditionsByRule', 'Network.overrideNetworkState',
]);
const CLEARS = {
  'Emulation.clearDeviceMetricsOverride': 'Emulation.setDeviceMetricsOverride',
  'Emulation.clearGeolocationOverride': 'Emulation.setGeolocationOverride',
  'Emulation.clearIdleOverride': 'Emulation.setIdleOverride',
};
// The last heals, for a look from DevTools or a test (self.mewlaHeals).
export const heals = [];
globalThis.mewlaHeals = heals;
const HEALS_KEPT = 20;

const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

export class RelayConnection {
  /** @param {WebSocket} ws @param {{windowId: number}} home the agent's window: tabs the server opens go there */
  constructor(ws, home) {
    this._ws = ws;
    this._home = home;
    this.attachedTabs = new Set();
    this._hasEverAttached = false;
    this._eventListeners = [];
    this._closed = false;
    // Per attached tab: the session state to put back after a heal, and its child sessions.
    this._sessions = new Map();
    // Tabs being healed (tabId → {promise, again, started}), each tab's last heal, and open tabs a heal gave up
    // on, watched to be offered again.
    this._healing = new Map();
    this._lastHeal = new Map();
    this._watching = new Set();
    // The sites this agent works on: only their cookies and data may it remove.
    this.siteData = new SiteDataGuard();
    this.onclose = undefined;
    // onnote(text) tells the agent something about its pages with the answer to its next browser call.
    this.onnote = undefined;
    this._installEventForwarders();
    this._ws.onmessage = event => this._onMessage(event);
    this._ws.onclose = () => this._onClose();
  }

  didInitialize() {
    this._sendMessage({ method: 'extension.initialized', params: [] });
  }

  close(message) {
    try { this._ws.close(1000, message); } catch {}
    this._onClose();
  }

  attachTab(tab) {
    if (this._closed || this.attachedTabs.has(tab.id))
      return;
    this._sendMessage({ method: 'chrome.tabs.onCreated', params: [tab] });
  }

  detachTab(tabId) {
    if (this._closed || !this.attachedTabs.has(tabId))
      return;
    detachDebugger(tabId);
    this._notifyTabDetached(tabId);
    this._sendMessage({ method: 'chrome.debugger.onDetach', params: [{ tabId }, 'target_closed'] });
    this._checkLastTabDetached();
  }

  _notifyTabAttached(tabId) {
    this.attachedTabs.add(tabId);
    this._hasEverAttached = true;
    this._watching.delete(tabId);
    this._sessions.set(tabId, { state: new Map(), children: new Map(), scripts: new Map() });
  }

  _notifyTabDetached(tabId) {
    // The page size the agent pinned went with its debugger session: Chrome lays the page out for the window again.
    if (this._sessions.get(tabId)?.pinned)
      void Promise.resolve(this._home.pin?.(tabId, null)).catch(error => debugLog('unpin', error));
    this.attachedTabs.delete(tabId);
    this._sessions.delete(tabId);
    this._lastHeal.delete(tabId);
    this._home.held?.(tabId);
  }

  /**
   * Draws a tab's page `scale` times as large, laid out for a window that much smaller; 1 lets go. Unlike a tab's
   * zoom it holds over every navigation, from a page's first frame, and Chrome shows no zoom bubble for it. The
   * agent's tools see the smaller page in its own pixels, but for their input, which Chrome takes in the window's
   * (see _sendCommand). A page size the agent pins comes first. It answers false when these tools do not hold the
   * tab: the caller zooms it.
   */
  async layOut(tabId, scale) {
    const session = this._sessions.get(tabId);
    if (this._closed || !session || !this.attachedTabs.has(tabId))
      return false;
    if (session.scale === scale || (!session.scale && scale === 1))
      return true;
    session.scale = scale === 1 ? undefined : scale;
    try {
      await this._drawLaidOut(tabId, session, true);
    } catch (error) {
      // Chrome took the tab just now: it is drawn so once given back (_restore).
      if (TAKEN.test(String(error?.message || error)))
        return true;
      session.scale = undefined;
      throw error;
    }
    return true;
  }

  async _drawLaidOut(tabId, session, clear = false) {
    if (session.pinned)
      return;
    if (session.scale)
      await chrome.debugger.sendCommand({ tabId }, 'Emulation.setDeviceMetricsOverride', { width: 0, height: 0, deviceScaleFactor: 0, mobile: false, scale: session.scale, dontSetVisibleSize: true });
    else if (clear)
      await chrome.debugger.sendCommand({ tabId }, 'Emulation.clearDeviceMetricsOverride', {});
  }

  /**
   * Sets the page sizes the agent pinned aside, so its pages lay themselves out for the person's view (layOut), or puts
   * them back as the agent gave them. The agent's tools are not told: it is done with them, or reads the page again.
   */
  async setAside(aside) {
    for (const [tabId, session] of [...this._sessions]) {
      if (!this.attachedTabs.has(tabId))
        continue;
      if (aside && session.pinned) {
        session.aside = session.state.get(PINS)?.params;
        session.pinned = false;
        // A heal (_restore) puts back what is remembered: not the size set aside.
        session.state.delete(PINS);
        await chrome.debugger.sendCommand({ tabId }, 'Emulation.clearDeviceMetricsOverride', {});
        await this._drawLaidOut(tabId, session);
      } else if (!aside && session.aside) {
        const params = session.aside;
        session.aside = undefined;
        session.pinned = true;
        session.state.set(PINS, { method: PINS, params });
        await chrome.debugger.sendCommand({ tabId }, PINS, params);
      }
    }
  }

  /** How many times larger than its own pixels these tools' page is drawn for the person (layOut); 1 for any other. */
  scaleOf(tabId) {
    const session = this._sessions.get(tabId);
    return (session && !session.pinned && session.scale) || 1;
  }

  _installEventForwarders() {
    for (const fullMethod of CHROME_EVENT_METHODS) {
      const target = resolveChromeMember(fullMethod);
      const listener = (...args) => this._onChromeEvent(fullMethod, args);
      target.obj[target.name].addListener(listener);
      this._eventListeners.push({ remove: () => target.obj[target.name].removeListener(listener) });
    }
  }

  _onClose() {
    if (this._closed)
      return;
    this._closed = true;
    this._watching.clear();
    for (const l of this._eventListeners)
      l.remove();
    this._eventListeners = [];
    for (const tabId of [...this.attachedTabs]) {
      detachDebugger(tabId);
      this._notifyTabDetached(tabId);
    }
    this.onclose?.();
  }

  _checkLastTabDetached() {
    if (this._hasEverAttached && this.attachedTabs.size === 0 && this._healing.size === 0 && this._watching.size === 0)
      this.close('All controlled tabs detached');
  }

  _onChromeEvent(fullMethod, args) {
    const tabId = tabIdForEventArgs(fullMethod, args);
    if (tabId === undefined || !this.attachedTabs.has(tabId))
      return;
    if (fullMethod === 'chrome.debugger.onDetach') {
      // Chrome took the tab (or it closed): it is healed or let go, and Playwright hears only the outcome.
      if (args[1] === 'target_closed') {
        void this._heal(tabId);
        return;
      }
      this._sendMessage({ method: fullMethod, params: args });
      this._notifyTabDetached(tabId);
      this._checkLastTabDetached();
      return;
    }
    if (fullMethod === 'chrome.debugger.onEvent') {
      const [source, method, params] = args;
      if (method === 'Page.frameNavigated' && !params?.frame?.parentId)
        this.siteData.workedOn(params?.frame?.url);
      const children = this._sessions.get(tabId)?.children;
      if (method === 'Target.attachedToTarget' && params?.sessionId)
        children?.set(params.sessionId, { targetId: params.targetInfo?.targetId, type: params.targetInfo?.type, parent: source.sessionId });
      else if (method === 'Target.detachedFromTarget' && params?.sessionId) {
        const child = children?.get(params.sessionId);
        children?.delete(params.sessionId);
        // Chrome says an out-of-process frame's session is gone just before it takes the whole tab for a frame of
        // another extension. Playwright hears it a moment later, and not at all if the tab is being given back
        // (the frame is attached again; see _forgetSession).
        if (child?.type === 'iframe') {
          const at = Date.now();
          setTimeout(() => {
            if (this._healing.has(tabId) || (this._lastHeal.get(tabId)?.started ?? 0) >= at)
              return;
            this._sendMessage({ method: fullMethod, params: args });
          }, CHILD_DETACH_MS);
          return;
        }
      }
    }
    this._sendMessage({ method: fullMethod, params: args });
  }

  /** Gets the page back after Chrome took its debugger; resolves to whether it did. One heal per tab at a time. */
  _heal(tabId) {
    const running = this._healing.get(tabId);
    if (running) {
      // Chrome took it again while it was being given back: the heal starts over.
      running.again = true;
      return running.promise;
    }
    const job = { again: false, started: Date.now() };
    job.promise = this._healRun(tabId, job).catch(error => {
      debugLog('heal', error);
      return this._letGo(tabId, String(error?.message || error), '');
    }).finally(() => {
      this._healing.delete(tabId);
      this._checkLastTabDetached();
    });
    this._healing.set(tabId, job);
    this._lastHeal.set(tabId, job);
    return job.promise;
  }

  async _healRun(tabId, job) {
    const started = Date.now();
    const record = { at: new Date(started).toISOString(), tabId, url: '', frames: 0, tries: 0, ms: 0, outcome: 'healing' };
    heals.push(record);
    heals.splice(0, heals.length - HEALS_KEPT);
    const done = (outcome, why) => {
      Object.assign(record, { outcome, ms: Date.now() - started }, why ? { why } : {});
      debugLog('heal', JSON.stringify(record));
    };
    const tab = await chrome.tabs.get(tabId).catch(() => undefined);
    if (!tab) {
      done('closed');
      return this._letGo(tabId);
    }
    record.url = tab.url ?? '';
    // What the old session had is gone: Playwright drops its child sessions and execution contexts now, and makes
    // them again from what the new session reports.
    this._forgetSession(tabId);
    let why = 'Chrome took the page from the browser tools';
    let restored = false;
    let otherPage = false;
    while (!this._closed && Date.now() - started < HEAL_MS) {
      // Taken again after a restore began: what that restore made is gone too.
      if (restored)
        this._forgetSession(tabId);
      record.tries++;
      job.again = false;
      record.frames += await dropForeignFrames(tabId);
      try {
        await chrome.debugger.attach({ tabId }, '1.3');
      } catch (error) {
        why = String(error?.message || error);
        if (!FOREIGN_FRAME.test(why))
          break;
        // The page itself is another extension's (the tab went to one): no frame to take out. Chrome hides the
        // address of such a page from this extension (it has no "tabs" permission), and shows it of a web page.
        const now = await chrome.tabs.get(tabId).catch(() => undefined);
        if (now && (isOtherExtensionPage(now.pendingUrl || now.url) || !(now.pendingUrl || now.url))) {
          record.url = now.pendingUrl || now.url || '';
          otherPage = true;
          break;
        }
        await sleep(HEAL_RETRY_MS);
        continue;
      }
      restored = true;
      try {
        await this._restore(tabId);
      } catch (error) {
        why = String(error?.message || error);
        continue;
      }
      if (job.again)
        continue;
      done('healed');
      return true;
    }
    done(this._closed ? 'relay closed' : 'lost', why);
    return this._letGo(tabId, why, record.url, otherPage);
  }

  // Tells Playwright the session's execution contexts and child workers are gone, and forgets the children. An
  // out-of-process frame is not said to be gone: Playwright would take the frame out of the page after a round trip
  // that waits for the heal, by then attached again; the frame attached again is a frame swap to Playwright.
  _forgetSession(tabId) {
    const session = this._sessions.get(tabId);
    if (!session)
      return;
    const children = [...session.children].reverse();
    session.children.clear();
    for (const [sessionId, child] of children) {
      if (child.type !== 'iframe')
        this._sendMessage({ method: 'chrome.debugger.onEvent', params: [{ tabId, sessionId: child.parent }, 'Target.detachedFromTarget', { sessionId, targetId: child.targetId }] });
    }
    this._sendMessage({ method: 'chrome.debugger.onEvent', params: [{ tabId }, 'Runtime.executionContextsCleared', {}] });
  }

  // Puts back on a new debugger session what Playwright had turned on in the tab, and the focus emulation this
  // extension turns on. It throws only when Chrome takes the tab again.
  async _restore(tabId) {
    const target = { tabId };
    const session = this._sessions.get(tabId);
    const commands = [{ method: 'Emulation.setFocusEmulationEnabled', params: { enabled: true } }, ...(session?.state.values() ?? [])];
    for (const command of commands) {
      let result;
      try {
        result = await chrome.debugger.sendCommand(target, command.method, command.params);
      } catch (error) {
        // A frame an isolated world was made in may be gone; Chrome taking the tab again is not for skipping.
        if (TAKEN.test(String(error?.message || error)))
          throw error;
        continue;
      }
      if (command.method === 'Page.addScriptToEvaluateOnNewDocument' && result?.identifier)
        session.scripts.set(command.identifier, result.identifier);
    }
    if (session)
      await this._drawLaidOut(tabId, session);
  }

  // A tab the heal could not get back: Playwright lets go of the page. A closed tab may end the connection, as
  // ever; an open one keeps the window, the agent hears why, and the tab is offered to it again once Chrome lets it.
  _letGo(tabId, why, url, otherPage = false) {
    if (this._closed)
      return false;
    this._sendMessage({ method: 'chrome.debugger.onDetach', params: [{ tabId }, 'target_closed'] });
    this._notifyTabDetached(tabId);
    if (why === undefined)
      return false;
    const cause = !FOREIGN_FRAME.test(why) ? why
      : otherPage ? 'the tab went to another extension\'s own page, and Chrome does not let one extension work in the pages of another'
      : 'another extension in this Chrome (most likely a password manager showing its menu in a field) put a frame of its own into the page, and Chrome does not let one extension work in the frames of another';
    this.onnote?.(`Chrome took the page ${url ? url + ' ' : ''}from your browser tools and did not give it back: ${cause}. The page is still open in your window, with what you typed; Mewla hands it to you again as a new tab when Chrome lets it. List the tabs (browser_tabs) and take a snapshot before you go on.`);
    this._watch(tabId);
    return false;
  }

  async _watch(tabId) {
    this._watching.add(tabId);
    const started = Date.now();
    while (this._watching.has(tabId) && !this._closed) {
      await sleep(Date.now() - started < WATCH_SOON_MS ? WATCH_EVERY_MS : WATCH_LATER_MS);
      const tab = await chrome.tabs.get(tabId).catch(() => undefined);
      if (!tab || tab.windowId !== this._home.windowId)
        break;
      // The person is working in it through Screen: it is offered again once they let it be.
      if (personTabs.has(tabId))
        continue;
      await dropForeignFrames(tabId);
      const free = await chrome.debugger.attach({ tabId }, '1.3').then(() => chrome.debugger.detach({ tabId })).then(() => true, () => false);
      if (free && this._watching.has(tabId)) {
        this._watching.delete(tabId);
        this.attachTab(tab);
        this.onnote?.(`The page ${tab.url || ''} is yours again, as a new tab: list the tabs (browser_tabs) and select it.`);
        return;
      }
    }
    this._watching.delete(tabId);
    this._checkLastTabDetached();
  }

  // Keeps what a command turned on in a tab, to put back after a heal.
  _remember(tabId, method, params, result) {
    const state = this._sessions.get(tabId)?.state;
    if (!state)
      return;
    const domain = method.slice(0, method.indexOf('.'));
    if (method.endsWith('.enable'))
      state.set(method, { method, params });
    else if (method.endsWith('.disable'))
      state.delete(`${domain}.enable`);
    else if (SESSION_STATE.has(method) || method.startsWith('Emulation.set'))
      state.set(method, { method, params });
    else if (CLEARS[method])
      state.delete(CLEARS[method]);
    else if (method === 'Page.addScriptToEvaluateOnNewDocument' && result?.identifier)
      state.set(`${method}:${result.identifier}`, { method, params, identifier: result.identifier });
    else if (method === 'Page.removeScriptToEvaluateOnNewDocument')
      state.delete(`Page.addScriptToEvaluateOnNewDocument:${params?.identifier}`);
    else if (method === 'Runtime.addBinding')
      state.set(`${method}:${params?.name}`, { method, params });
    else if (method === 'Runtime.removeBinding')
      state.delete(`Runtime.addBinding:${params?.name}`);
    else if (method === 'Page.createIsolatedWorld')
      state.set(`${method}:${params?.frameId}:${params?.worldName}`, { method, params });
  }

  async _onMessage(event) {
    let message;
    try {
      message = JSON.parse(event.data);
    } catch (error) {
      this._sendMessage({ error: { code: -32700, message: `Error parsing message: ${error.message}` } });
      return;
    }
    const response = { id: message.id };
    try {
      response.result = await this._handleCommand(message);
    } catch (error) {
      debugLog('Error handling command', message.method, error);
      response.error = error.message;
    }
    this._sendMessage(response);
  }

  async _handleCommand(message) {
    if (!ALLOWED_CHROME_COMMANDS.has(message.method))
      throw new Error(`Unknown method: ${message.method}`);
    const args = [...(message.params ?? [])];
    drivenAt.set(this._home.windowId, Date.now());
    if (message.method === 'chrome.debugger.sendCommand')
      return await this._sendCommand(args);
    if (message.method === 'chrome.tabs.create') {
      this.siteData.workedOn(args[0]?.url);
      // The server opens its tabs in the agent's window, never the person's.
      args[0] = { ...(args[0] ?? {}), windowId: this._home.windowId };
      // A window kept out of the way stays so: a tab made the active one brings the window up.
      if (this._home.minimize) args[0].active = false;
    }
    if (message.method === 'chrome.debugger.attach')
      await releasePersonTab(args[0]?.tabId);
    const result = await invokeChromeMethod(message.method, args);
    if (message.method === 'chrome.debugger.attach') {
      const target = args[0];
      if (target?.tabId !== undefined) {
        if (this._closed)
          detachDebugger(target.tabId);
        else {
          // The page believes it has the focus without the window taking it
          // from the person's app: clicks and typing then don't change which
          // window or app is in front.
          await chrome.debugger.sendCommand(target, 'Emulation.setFocusEmulationEnabled', { enabled: true }).catch(() => {});
          // A tab the agent is given is a site it works on.
          await chrome.tabs.get(target.tabId).then(tab => this.siteData.workedOn(tab?.url)).catch(() => {});
          this._notifyTabAttached(target.tabId);
          this._home.held?.(target.tabId);
        }
      }
    }
    return result ?? {};
  }

  // A DevTools command from Playwright: it waits while its tab is being healed, and one that Chrome cut short by
  // taking the tab says so.
  async _sendCommand(args) {
    const [target, method] = args;
    const params = { ...(args[2] ?? {}) };
    const refusal = this.siteData.check(method, params);
    if (refusal)
      throw new Error(refusal);
    const tabId = target?.tabId;
    const root = target?.sessionId === undefined;
    const healing = this._healing.get(tabId);
    if (healing && !(await healing.promise))
      throw new Error(lostMessage());
    if (root && ACTS_IN_TAB.test(method))
      this._show(tabId);
    if (root && method === 'Input.dispatchMouseEvent')
      this._home.pointed?.(tabId, params);
    const session = this._sessions.get(tabId);
    // A page size the agent pins: its window takes that size first (or the size is refused, and the page keeps
    // its own), so the person watching the window sees the page the agent tests, whole.
    const pin = root && session ? pinOf(method, params) : undefined;
    if (pin)
      await this._home.pin?.(tabId, pin);
    if (root && method === 'Page.removeScriptToEvaluateOnNewDocument' && session?.scripts.has(params.identifier))
      args[2] = { ...params, identifier: session.scripts.get(params.identifier) };
    // A page laid out for the person's view is zoomed, and Chrome then measures and clips in the zoomed pixels where
    // Playwright counts in the page's own: a screenshot came out as the page's top left corner.
    const zoom = root && MEASURES.has(method) ? await chrome.tabs.getZoom?.(tabId).catch(() => 1) ?? 1 : 1;
    if (method === 'Page.captureScreenshot' && params.clip && zoom !== 1)
      args[2] = { ...params, clip: zoomedClip(params.clip, zoom) };
    const scale = root && AT_A_PLACE.has(method) ? this.scaleOf(tabId) : 1;
    if (scale !== 1)
      args[2] = scaledInput(params, scale);
    let result;
    const sentAt = Date.now();
    try {
      result = await chrome.debugger.sendCommand(...args);
      if (method === 'Page.getLayoutMetrics' && zoom !== 1)
        result = pageMetrics(result);
    } catch (error) {
      if (!TAKEN.test(String(error?.message || error)))
        throw error;
      // Chrome says the command failed a moment before it says it took the tab, and a heal may be over already.
      await sleep(50);
      const heal = this._healing.get(tabId) ?? this._lastHeal.get(tabId);
      if (!heal || heal.started < sentAt)
        throw error;
      throw new Error(await heal.promise ? cutShortMessage(method) : lostMessage());
    }
    if (root)
      this._remember(tabId, method, params, result);
    if (pin !== undefined && session) {
      session.pinned = !!pin;
      session.aside = undefined;
      if (!pin) {
        await this._home.pin?.(tabId, null);
        // The agent let its size go, and with it Chrome let go of the person's layout.
        await this._drawLaidOut(tabId, session).catch(error => debugLog('lay out', error));
      }
    }
    return result;
  }

  // Makes the tab the agent acts in the one its window shows (12-07: after Chrome took a tab from the agent, it
  // went on in another tab of its window, behind the old one; the person's view showed the old page, a step behind,
  // and their input went to it). A window kept out of the way stays so.
  _show(tabId) {
    if (this._home.minimize)
      return;
    void chrome.tabs.get(tabId).then(tab => {
      if (tab && !tab.active && tab.windowId === this._home.windowId)
        return chrome.tabs.update(tabId, { active: true });
    }).catch(() => {});
  }

  /**
   * One of the person's DevTools commands from Screen to a tab of the agent's window: through the agent's debugger
   * while its tools hold the tab (after a heal under way), else through the person's own (sendAsPerson).
   */
  async inputTo(tabId, method, params) {
    for (let attempt = 0; ; attempt++) {
      const healing = this._healing.get(tabId);
      if (healing)
        await healing.promise;
      if (this._closed || !this.attachedTabs.has(tabId))
        return await sendAsPerson(tabId, method, params);
      try {
        return await chrome.debugger.sendCommand({ tabId }, method, params);
      } catch (error) {
        if (attempt >= 2 || !TAKEN.test(String(error?.message || error)))
          throw error;
        await sleep(150);
      }
    }
  }

  _sendMessage(message) {
    if (this._ws.readyState === WebSocket.OPEN)
      this._ws.send(JSON.stringify(message));
  }
}

/** The commands whose sizes are in a zoomed page's pixels on Chrome's side and in the page's own on Playwright's. */
/** The command that pins a page's size. */
const PINS = 'Emulation.setDeviceMetricsOverride';
const MEASURES = new Set(['Page.getLayoutMetrics', 'Page.captureScreenshot']);

/** The commands that act at a place of the page. */
const AT_A_PLACE = new Set(['Input.dispatchMouseEvent', 'Input.dispatchTouchEvent', 'Input.dispatchDragEvent']);

/** An input event at the same place of a page drawn `scale` times as large (layOut). Distances to scroll stay the page's own. */
export function scaledInput(params, scale) {
  const at = point => ({ ...point, ...(point.x === undefined ? {} : { x: point.x * scale }), ...(point.y === undefined ? {} : { y: point.y * scale }) });
  return { ...at(params), ...(params.touchPoints ? { touchPoints: params.touchPoints.map(at) } : {}) };
}

/** A screenshot's clip in the page's own pixels, as Chrome takes it from a page zoomed by `zoom`: the picture keeps the clip's size. */
export function zoomedClip(clip, zoom) {
  return { x: clip.x * zoom, y: clip.y * zoom, width: clip.width * zoom, height: clip.height * zoom, scale: (clip.scale ?? 1) / zoom };
}

/** A page's metrics with every size in the page's own pixels. */
export function pageMetrics(metrics) {
  return {
    ...metrics,
    layoutViewport: metrics.cssLayoutViewport ?? metrics.layoutViewport,
    visualViewport: metrics.cssVisualViewport ?? metrics.visualViewport,
    contentSize: metrics.cssContentSize ?? metrics.contentSize,
  };
}

/**
 * The page size a DevTools command pins (Emulation.setDeviceMetricsOverride, as Playwright sends for a viewport:
 * {width, height} in pixels), null for one that lets go (Emulation.clearDeviceMetricsOverride, or a size of 0), and
 * undefined for any other command. Chrome draws a pinned page at its window's top left whatever the window's size:
 * cut off in a smaller window, beside an empty band in a larger one. Playwright's own Chrome makes its window the
 * page's size as it pins (Browser.setWindowBounds, which an extension cannot send), so the window that shows the
 * page does it here (AgentWindow.pin).
 */
export function pinOf(method, params) {
  if (method === 'Emulation.clearDeviceMetricsOverride')
    return null;
  if (method !== 'Emulation.setDeviceMetricsOverride')
    return undefined;
  const width = Math.round(Number(params?.width) || 0);
  const height = Math.round(Number(params?.height) || 0);
  return width > 0 && height > 0 ? { width, height } : null;
}

function isOtherExtensionPage(url) {
  return !!url && url.startsWith('chrome-extension://') && !url.startsWith(`chrome-extension://${chrome.runtime.id}/`);
}

function cutShortMessage(method) {
  return `${method} was cut short: Chrome took this page from the browser tools for a moment (another extension, most likely a password manager's menu, put a frame of its own into it). The page is still open and yours again; this step may not have happened, so check the page and do it again.`;
}

function lostMessage() {
  return 'Chrome took this page from the browser tools and did not give it back (another extension, most likely a password manager\'s menu, put a frame of its own into it). The page is still open in your window; list the tabs before going on.';
}

// Asks every frame of the tab (frames.js) to take out the frames of other extensions; resolves to how many the
// first frame that took some out took (0 when none did). A tab opened before this extension was (re)loaded has no
// frames.js and answers nothing.
async function dropForeignFrames(tabId) {
  try {
    return Number(await chrome.tabs.sendMessage(tabId, { type: 'mewla-drop-foreign-frames' })) || 0;
  } catch {
    return 0;
  }
}

function tabIdForEventArgs(fullMethod, args) {
  switch (fullMethod) {
    case 'chrome.debugger.onEvent':
    case 'chrome.debugger.onDetach':
      return args[0]?.tabId;
    case 'chrome.tabs.onCreated':
      // Only popups opened by an attached tab are forwarded.
      return args[0].openerTabId;
    case 'chrome.tabs.onRemoved':
      return args[0];
  }
  return undefined;
}

function resolveChromeMember(fullMethod) {
  const parts = fullMethod.split('.');
  if (parts[0] !== 'chrome' || parts.length < 3)
    throw new Error(`Invalid chrome method: ${fullMethod}`);
  let obj = chrome;
  for (let i = 1; i < parts.length - 1; i++) {
    obj = obj?.[parts[i]];
    if (obj === undefined)
      throw new Error(`Unknown chrome path: ${parts.slice(0, i + 1).join('.')}, calling ${fullMethod}`);
  }
  return { obj, name: parts[parts.length - 1] };
}

function detachDebugger(tabId) {
  chrome.debugger.detach({ tabId }).catch(error => debugLog('Error detaching tab:', error));
}

async function invokeChromeMethod(fullMethod, args) {
  const { obj, name } = resolveChromeMember(fullMethod);
  if (typeof obj[name] !== 'function')
    throw new Error(`Not a function: ${fullMethod}`);
  return await obj[name].apply(obj, args);
}

export async function openRelayConnection(url, home) {
  const started = Date.now();
  const where = (() => { try { return new URL(url).host; } catch { return 'the relay'; } })();
  const socket = new WebSocket(url);
  await new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      socket.close();
      reject(new Error(`No answer from the relay at ${where} after ${Date.now() - started} ms (socket state ${socket.readyState})`));
    }, 10000);
    socket.onopen = () => { clearTimeout(timer); resolve(); };
    socket.onerror = () => {
      clearTimeout(timer);
      reject(new Error(`The relay at ${where} refused the connection after ${Date.now() - started} ms (socket state ${socket.readyState})`));
    };
    socket.onclose = event => {
      clearTimeout(timer);
      reject(new Error(`The relay at ${where} closed the connection (code ${event.code}${event.reason ? ', ' + event.reason : ''}) after ${Date.now() - started} ms`));
    };
  });
  socket.onclose = null;
  return new RelayConnection(socket, home);
}
