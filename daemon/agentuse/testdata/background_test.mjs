// Run by TestBackground: node testdata/background_test.mjs <path to extension/background.js>
//
// The extension's service worker with a stand-in `chrome`: the real background.js and relay.js, driven the
// way the daemon drives them (messages on the native-messaging port) and the way Chrome does (events on
// chrome.tabs and chrome.windows). It checks what the extension asks Chrome to do, never Chrome itself.
import assert from 'node:assert/strict';
import { pathToFileURL } from 'node:url';

// The extension logs to the console; this script's one line of output is "ok".
console.log = (...args) => console.error(...args);

const calls = [];
const record = (name, ...args) => calls.push({ name, args });
const callsOf = name => calls.filter(call => call.name === name);

function event() {
  const listeners = new Set();
  return {
    addListener: listener => listeners.add(listener),
    removeListener: listener => listeners.delete(listener),
    fire: (...args) => { for (const listener of [...listeners]) listener(...args); },
  };
}

// Windows and tabs as Chrome keeps them: a window has a top bar of 60 px that its page does not.
const TOP_BAR = 60;
const windows = new Map();
const tabs = new Map();
const zoom = new Map();
let nextWindow = 100;
let nextTab = 500;
const makeTab = windowId => {
  const tab = { id: nextTab++, windowId, active: true, url: 'about:blank' };
  tabs.set(tab.id, tab);
  zoom.set(tab.id, 1);
  return tab;
};
const pageOf = tab => {
  const window = windows.get(tab.windowId);
  return { ...tab, width: window.width, height: window.height - TOP_BAR };
};

// While set, a window being made waits for it (Chrome takes a moment to make one).
let holdCreate = null;
// While above 0, Chrome does not know the agent's monitor yet: a window placed on it is refused.
let offScreen = 0;
const port = { sent: [], onMessage: event(), onDisconnect: event(), postMessage(message) { this.sent.push(message); } };
let manifestVersion = '0.4.1';
let refuseInput = '';
// What a page measures of its window (outer less inner): a page pinned to a size measures that size, not its window's.
let measured;
const chromeEvents = {
  windowsFocus: event(), windowsRemoved: event(), windowsBounds: event(), tabsCreated: event(), tabsUpdated: event(), tabsActivated: event(),
  tabsZoom: event(), tabsRemoved: event(), debuggerEvent: event(), debuggerDetach: event(),
};
globalThis.chrome = {
  runtime: {
    id: 'mewla-test',
    lastError: undefined,
    connectNative: () => port,
    getManifest: () => ({ version: manifestVersion }),
    reload: () => record('runtime.reload'),
    onMessage: event(), onStartup: event(), onInstalled: event(),
  },
  windows: {
    WINDOW_ID_NONE: -1,
    onFocusChanged: chromeEvents.windowsFocus,
    onRemoved: chromeEvents.windowsRemoved,
    onBoundsChanged: chromeEvents.windowsBounds,
    getLastFocused: async () => ({ focused: false }),
    create: async options => {
      if (holdCreate) await holdCreate;
      if (offScreen > 0 && offScreen--) throw new Error('Invalid value for bounds. Bounds must be at least 50% within visible screen space.');
      const window = { id: nextWindow++, left: options.left ?? 0, top: options.top ?? 0, width: options.width ?? 1000, height: options.height ?? 800 };
      windows.set(window.id, window);
      return { ...window, tabs: [makeTab(window.id)] };
    },
    get: async id => ({ ...windows.get(id) }),
    update: async (id, info) => {
      record('windows.update', id, info);
      const { state, focused, ...place } = info;
      Object.assign(windows.get(id), place);
    },
    remove: async id => { record('windows.remove', id); windows.delete(id); },
  },
  tabs: {
    onCreated: chromeEvents.tabsCreated,
    onUpdated: chromeEvents.tabsUpdated,
    onActivated: chromeEvents.tabsActivated,
    onZoomChange: chromeEvents.tabsZoom,
    onRemoved: chromeEvents.tabsRemoved,
    group: async () => 7,
    query: async ({ windowId, active }) => [...tabs.values()].filter(tab => tab.windowId === windowId && (active === undefined || tab.active === active)).map(pageOf),
    get: async id => {
      if (!tabs.has(id)) throw new Error('No tab with id ' + id);
      return pageOf(tabs.get(id));
    },
    setZoomSettings: async (id, settings) => record('tabs.setZoomSettings', id, settings),
    getZoom: async id => zoom.get(id),
    setZoom: async (id, factor) => { record('tabs.setZoom', id, factor); zoom.set(id, factor || 1); },
  },
  tabGroups: { update: async () => {} },
  debugger: {
    onEvent: chromeEvents.debuggerEvent, onDetach: chromeEvents.debuggerDetach, detach: async target => record('debugger.detach', target), attach: async target => record('debugger.attach', target),
    // The page's offset in its window takes a while to come back, as a real page's evaluation does.
    sendCommand: async (target, method, params) => {
      if (method === 'Runtime.evaluate') {
        await new Promise(resolve => setTimeout(resolve, 20));
        return { result: { value: measured ?? [0, TOP_BAR] } };
      }
      if (refuseInput) throw new Error(refuseInput);
      record('debugger.sendCommand', target, method, params);
      return {};
    },
  },
};
// The relay's WebSocket to the daemon opens at once.
const sockets = [];
globalThis.WebSocket = class {
  static OPEN = 1;
  readyState = 0;
  constructor() { sockets.push(this); queueMicrotask(() => { this.readyState = 1; this.onopen?.(); }); }
  sent = [];
  send(data) { this.sent.push(JSON.parse(data)); }
  close() { this.readyState = 3; }
};

await import(pathToFileURL(process.argv[2]).href);

const settle = async () => { for (let i = 0; i < 8; i++) await new Promise(resolve => setImmediate(resolve)); };
const settleInput = async () => { await new Promise(resolve => setTimeout(resolve, 200)); await settle(); };
const hostMessage = async message => { port.onMessage.fire(message); await settle(); };
const told = type => port.sent.filter(message => message.type === type);
const lastTold = type => told(type).at(-1);
const phone = (extra = {}) => ({ bounds: { left: 40, top: 20, width: 390, height: 844 }, zoom: 2.5, ...extra });
const connect = async (id, bounds = { left: 0, top: 0, width: 1000, height: 800 }) => {
  await hostMessage({ type: 'connect', id, relayUrl: 'ws://127.0.0.1:1/relay', worker: id, label: id, bounds });
  const { windowId } = lastTold('connected');
  return { windowId, tabId: [...tabs.values()].find(tab => tab.windowId === windowId).id };
};

// The extension says hello with its version when it connects to the host.
assert.deepEqual(port.sent[0], { type: 'hello', version: '0.4.1', windows: [] });

// Chrome just up, the agent's monitor new to it (12-30): the window is asked for again until Chrome knows the monitor.
offScreen = 2;
await hostMessage({ type: 'connect', id: 'early', relayUrl: 'ws://127.0.0.1:1/relay', worker: 'early', label: 'early', bounds: { left: 1280, top: 0, width: 1000, height: 800 } });
await new Promise(resolve => setTimeout(resolve, 400));
await settle();
assert.equal(lastTold('connected')?.id, 'early', 'a window refused while Chrome did not know its monitor was not asked for again');
await hostMessage({ type: 'disconnect', id: 'early' });
await settle();
calls.length = 0;

// ---- the extension updates itself: isNewer reads numbers, not text -------------------------------------
// With no agent window open, a newer daemon's extension reloads this one; anything else does not.
for (const [version, reloads] of [['0.4.2', true], ['0.4.1', false], ['0.4.0', false], ['0.10.0', true], ['0.4.1.1', true], ['0.4', false], ['1', true], ['0.5.x', false], ['', false], [undefined, false], ['-1', false]]) {
  calls.length = 0;
  await hostMessage({ type: 'reload', version });
  assert.equal(callsOf('runtime.reload').length, reloads ? 1 : 0, `reload for version ${JSON.stringify(version)}`);
}
manifestVersion = '0.9.9';
calls.length = 0;
await hostMessage({ type: 'reload', version: '0.10.0' });
assert.equal(callsOf('runtime.reload').length, 1, '0.10.0 is newer than 0.9.9 (a text comparison says it is not)');
manifestVersion = '0.4.1';

// An open agent window is never closed by a reload: it waits until the last one is gone.
let agent = await connect('update-wait');
calls.length = 0;
await hostMessage({ type: 'reload', version: '0.4.2' });
assert.equal(callsOf('runtime.reload').length, 0, 'a reload closed an agent window');
await hostMessage({ type: 'disconnect', id: 'update-wait' });
assert.equal(callsOf('runtime.reload').length, 1, 'the reload did not follow the last window');

// ---- connect, ping ------------------------------------------------------------------------------------
agent = await connect('phone');
assert.deepEqual(lastTold('connected'), { type: 'connected', id: 'phone', windowId: agent.windowId });
await hostMessage({ type: 'ping' });
assert.deepEqual(lastTold('pong'), { type: 'pong', sessions: ['phone'], version: '0.4.1' });
await hostMessage({ type: 'connect', id: 'phone', relayUrl: 'ws://127.0.0.1:1/relay' });
assert.equal(lastTold('error').message, 'already connected');

// ---- the person's input from Screen ----------------------------------------------------------------------
// 2026-11-21: a click's page offset takes a moment; typing right after it reached the page first, into no
// field. Events reach the page in the order they came, a click at the page's own point.
// The agent's browser tools attach the window's tab, as Playwright does through the relay.
sockets.at(-1).onmessage({ data: JSON.stringify({ id: 1, method: 'chrome.debugger.attach', params: [{ tabId: agent.tabId }, '1.3'] }) });
await settle();
calls.length = 0;
const mouse = type => ({ type: 'input', id: 'phone', input: { method: 'Input.dispatchMouseEvent', params: { type, x: 200, y: 100 + TOP_BAR, button: 'left', clickCount: 1 } } });
const key = (type, text) => ({ type: 'input', id: 'phone', input: { method: 'Input.dispatchKeyEvent', params: { type, key: text, text } } });
for (const message of [mouse('mousePressed'), mouse('mouseReleased'), key('keyDown', 'a'), key('keyUp', 'a'), key('keyDown', 'b')])
  port.onMessage.fire(message);
await settleInput();
const sent = callsOf('debugger.sendCommand').map(call => [call.args[1], call.args[2].type, call.args[2].key ?? '']);
assert.deepEqual(sent, [
  ['Input.dispatchMouseEvent', 'mousePressed', ''], ['Input.dispatchMouseEvent', 'mouseReleased', ''],
  ['Input.dispatchKeyEvent', 'keyDown', 'a'], ['Input.dispatchKeyEvent', 'keyUp', 'a'], ['Input.dispatchKeyEvent', 'keyDown', 'b'],
], 'the keys reached the page before the click');
assert.deepEqual([callsOf('debugger.sendCommand')[0].args[2].x, callsOf('debugger.sendCommand')[0].args[2].y], [200, 100]);
assert.deepEqual(callsOf('debugger.sendCommand')[0].args[0], { tabId: agent.tabId });
assert.equal(told('input').length, 0, 'input that reached the page was reported as a problem');

// Input that cannot reach the page is said once, and so is its coming back.
refuseInput = 'Cannot access a chrome:// URL';
port.onMessage.fire(key('keyDown', 'c'));
port.onMessage.fire(key('keyUp', 'c'));
await settleInput();
assert.deepEqual(told('input'), [{ type: 'input', id: 'phone', message: 'Cannot access a chrome:// URL' }]);
refuseInput = '';
port.onMessage.fire(key('keyDown', 'd'));
await settleInput();
assert.deepEqual(told('input').at(-1), { type: 'input', id: 'phone' });
// The page in front is not one the tools hold (12-07: Chrome took it from them for a password manager's frame;
// or a page opened one of its own): the person's keys reach it all the same, through the extension's own debugger.
const own = makeTab(agent.windowId);
tabs.get(agent.tabId).active = false;
calls.length = 0;
port.onMessage.fire(key('keyDown', 'e'));
await settleInput();
assert.deepEqual(told('input').at(-1), { type: 'input', id: 'phone' });
assert.deepEqual(callsOf('debugger.attach').map(call => call.args[0]), [{ tabId: own.id }]);
assert.deepEqual(callsOf('debugger.sendCommand').at(-1).args.slice(0, 2), [{ tabId: own.id }, 'Input.dispatchKeyEvent']);
// Chrome's own pages take nothing from Screen, and that is said.
tabs.get(own.id).url = 'chrome://settings/';
port.onMessage.fire(key('keyDown', 'f'));
await settleInput();
assert.match(told('input').at(-1).message, /one of Chrome's own/);
tabs.delete(own.id);
tabs.get(agent.tabId).active = true;
// A window the extension does not have.
await hostMessage({ type: 'input', id: 'nobody', input: key('keyDown', 'g').input });
assert.deepEqual(told('input').at(-1), { type: 'input', id: 'nobody', message: 'the agent window is gone' });

// ---- laying a page its agent's tools hold out for the phone ----------------------------------------------
// 2026-12-30: laid out by the tab's zoom, every page the agent opened stood under Chrome's zoom bubble for a second
// and a half, and one gone back to showed small first: Chrome drops a tab's zoom on each navigation. DevTools' own
// scale holds over them all, and follows the window's size.
const drawn = () => callsOf('debugger.sendCommand').filter(call => /DeviceMetricsOverride$/.test(call.args[1])).map(call => call.args[2].scale ?? 'cleared');
calls.length = 0;
await hostMessage({ type: 'reflow', id: 'phone', req: 'h1', ...phone() });
assert.equal(lastTold('reflowed').message, undefined);
assert.deepEqual(callsOf('debugger.sendCommand').at(-1).args, [{ tabId: agent.tabId }, 'Emulation.setDeviceMetricsOverride', { width: 0, height: 0, deviceScaleFactor: 0, mobile: false, scale: 2.5, dontSetVisibleSize: true }]);
assert.equal(callsOf('tabs.setZoom').length, 0, 'a page its tools hold was zoomed (Chrome shows its zoom bubble)');
// Neither the next page nor a refit asks anything again.
calls.length = 0;
for (const status of ['loading', 'complete'])
  chromeEvents.tabsUpdated.fire(agent.tabId, { status }, { ...tabs.get(agent.tabId) });
await hostMessage({ type: 'reflow', id: 'phone', req: 'h2', ...phone({ bounds: { left: 40, top: 20, width: 390, height: 500 } }) });
assert.deepEqual([drawn(), callsOf('tabs.setZoom').length], [[], 0]);
await hostMessage({ type: 'reflow', id: 'phone', req: 'h3', ...phone() });

// ---- the agent's pointer, for the person's view ----------------------------------------------------------
// The agent's mouse is told as parts of the page: its events count in the page's own pixels, 156 across a window of
// 390 zoomed 2.5 times (12-30: the arrow stood three stories above the link that was pressed).
const agentMouse = async (type, x, y) => {
  sockets.at(-1).onmessage({ data: JSON.stringify({ id: 900, method: 'chrome.debugger.sendCommand', params: [{ tabId: agent.tabId }, 'Input.dispatchMouseEvent', { type, x, y }] }) });
  await settle();
};
await agentMouse('mousePressed', 78, 84.4);
assert.deepEqual(lastTold('pointer'), { type: 'pointer', id: 'phone', act: 'press', x: 0.5, y: 0.25 });
// Moves in quick succession are told once in a while (the view glides between them); a press always.
let pointers = told('pointer').length;
await agentMouse('mouseMoved', 10, 10);
await agentMouse('mouseReleased', 10, 10);
assert.equal(told('pointer').length, pointers);
await agentMouse('mousePressed', 15.6, 84.4);
assert.equal(lastTold('pointer').x, 0.1);
// Chrome takes the event in the window's pixels.
assert.deepEqual(callsOf('debugger.sendCommand').at(-1).args[2], { type: 'mousePressed', x: 39, y: 211 });
// The person's input comes from the daemon (a Mac's, Windows') in the page's own pixels past what lies above and beside
// the page as the page measures it: a window of 390 less its page's 156, and 844 with the bar less its page's 338.
measured = [234, TOP_BAR + 506];
port.onMessage.fire({ type: 'input', id: 'phone', input: { method: 'Input.dispatchMouseEvent', params: { type: 'mousePressed', x: 234 + 78, y: TOP_BAR + 506 + 100, button: 'left', clickCount: 1 } } });
await settleInput();
measured = undefined;
assert.deepEqual([callsOf('debugger.sendCommand').at(-1).args[2].x, callsOf('debugger.sendCommand').at(-1).args[2].y], [195, 250], "the person's tap missed on a page drawn larger");

// A press in a text field is told for the page laid out for the person, and for no other window's.
chrome.runtime.onMessage.fire({ type: 'mewla-field', on: true }, { id: chrome.runtime.id, tab: { id: 9999, windowId: 9999 } }, () => {});
assert.equal(told('field').length, 0);
chrome.runtime.onMessage.fire({ type: 'mewla-field', on: true }, { id: chrome.runtime.id, tab: { ...tabs.get(agent.tabId) } }, () => {});
assert.deepEqual(told('field'), [{ type: 'field', id: 'phone', on: true }]);

// A field that opens Chrome's own picker: Chrome places that by the tab's zoom, so the page is zoomed until its next
// one and the press, held back meanwhile, is made there again.
calls.length = 0;
chrome.runtime.onMessage.fire({ type: 'mewla-picker', x: 50, y: 60 }, { id: chrome.runtime.id, tab: { ...tabs.get(agent.tabId) } }, () => {});
await settleInput();
assert.deepEqual(callsOf('debugger.sendCommand').slice(1).map(call => [call.args[2].type, call.args[2].x, call.args[2].y]), [['mousePressed', 50, 60], ['mouseReleased', 50, 60]]);
assert.deepEqual([drawn(), callsOf('tabs.setZoom').map(call => call.args)], [['cleared'], [[agent.tabId, 2.5]]]);
calls.length = 0;
chromeEvents.tabsUpdated.fire(agent.tabId, { status: 'loading' }, { ...tabs.get(agent.tabId) });
await settle();
assert.deepEqual([drawn(), callsOf('tabs.setZoom').map(call => call.args)], [[2.5], [[agent.tabId, 0]]]);
// Let go of, the page is its own size again.
calls.length = 0;
await hostMessage({ type: 'reflow', id: 'phone', req: 'h4', zoom: 0 });
assert.deepEqual(drawn(), ['cleared']);
// Nobody watches it as their page: its pointer is not told.
pointers = told('pointer').length;
await agentMouse('mousePressed', 78, 84.4);
assert.equal(told('pointer').length, pointers);
// Its tools let go of the tab while the person looks: the page is zoomed instead.
await hostMessage({ type: 'reflow', id: 'phone', req: 'h5', ...phone() });
calls.length = 0;
await hostMessage({ type: 'keep', id: 'phone', keep: true });
sockets.at(-1).onclose();
await settle();
assert.deepEqual(callsOf('tabs.setZoom').map(call => call.args), [[agent.tabId, 2.5]]);
await hostMessage({ type: 'reflow', id: 'phone', req: 'h6', zoom: 0 });

// ---- laying any other page out: by its tab's zoom ---------------------------------------------------------
calls.length = 0;
await hostMessage({ type: 'reflow', id: 'phone', req: 1, ...phone() });
let reflowed = lastTold('reflowed');
assert.equal(reflowed.req, 1);
assert.equal(reflowed.message, undefined, reflowed.message);
// The page is exactly the size asked for, its top left where the window's is plus the bar's size.
assert.deepEqual(reflowed.bounds, { left: 40, top: 20 + TOP_BAR, width: 390, height: 844 });
assert.deepEqual(callsOf('tabs.setZoom').map(call => call.args), [[agent.tabId, 2.5]]);
assert.deepEqual(callsOf('tabs.setZoomSettings').map(call => call.args), [[agent.tabId, { mode: 'automatic', scope: 'per-tab' }]]);

// 2026-11-17 (da7864539): Chrome shows its zoom bubble over the page on every setZoom, so a refit at the
// same scale (a taller view when the key bar comes up) sets nothing.
calls.length = 0;
await hostMessage({ type: 'reflow', id: 'phone', req: 2, ...phone({ bounds: { left: 40, top: 20, width: 390, height: 500 } }) });
assert.deepEqual(lastTold('reflowed').bounds, { left: 40, top: 20 + TOP_BAR, width: 390, height: 500 });
assert.equal(callsOf('tabs.setZoom').length, 0, 'a refit at the same zoom set the zoom again (Chrome shows its zoom bubble)');
// A different scale does set it.
calls.length = 0;
await hostMessage({ type: 'reflow', id: 'phone', req: 3, ...phone({ zoom: 3 }) });
assert.deepEqual(callsOf('tabs.setZoom').map(call => call.args), [[agent.tabId, 3]]);
await hostMessage({ type: 'reflow', id: 'phone', req: 4, ...phone() });
assert.equal(zoom.get(agent.tabId), 2.5);

// 2026-11-19 (2fd5d0891): Chrome puts a tab's own zoom back on every navigation (a reload, the next step of a
// sign-in). The page keeps the phone's zoom: Chrome's zoom change event, a navigation's status and a tab
// coming to the front each bring it back.
calls.length = 0;
zoom.set(agent.tabId, 1);
chromeEvents.tabsZoom.fire({ tabId: agent.tabId, newZoomFactor: 1 });
await settle();
assert.deepEqual(callsOf('tabs.setZoom').map(call => call.args), [[agent.tabId, 2.5]], "a navigation's zoom reset was not undone");
calls.length = 0;
chromeEvents.tabsZoom.fire({ tabId: agent.tabId, newZoomFactor: 2.5 });
await settle();
assert.equal(callsOf('tabs.setZoom').length, 0, "the phone's own zoom change was answered");
zoom.set(agent.tabId, 1);
chromeEvents.tabsUpdated.fire(agent.tabId, { status: 'loading' }, { ...tabs.get(agent.tabId) });
await settle();
assert.deepEqual(callsOf('tabs.setZoom').map(call => call.args), [[agent.tabId, 2.5]], 'a page load did not get the phone zoom back');
const second = makeTab(agent.windowId);
second.active = false;
chromeEvents.tabsActivated.fire({ tabId: second.id, windowId: agent.windowId });
await settle();
assert.deepEqual(callsOf('tabs.setZoom').at(-1).args, [second.id, 2.5], 'a tab brought to the front was not zoomed');
// A tab in a window that is not this agent's keeps its own zoom.
calls.length = 0;
const stranger = (await chrome.windows.create({})).tabs[0];
chromeEvents.tabsZoom.fire({ tabId: stranger.id, newZoomFactor: 1.5 });
chromeEvents.tabsUpdated.fire(stranger.id, { status: 'complete' }, { ...stranger });
chromeEvents.tabsActivated.fire({ tabId: stranger.id, windowId: stranger.windowId });
await settle();
assert.equal(callsOf('tabs.setZoom').length, 0, "another window's tab was zoomed for the phone");

// ---- letting go: zoom 0 ---------------------------------------------------------------------------------
// Every tab of the window comes back to zoom 0, also one that came in after the layout, and the window goes
// back to where it was; afterwards a zoom change is nobody's business.
calls.length = 0;
const late = makeTab(agent.windowId);
late.active = false;
await hostMessage({ type: 'reflow', id: 'phone', req: 5, zoom: 0 });
assert.equal(lastTold('reflowed').req, 5);
assert.equal(lastTold('reflowed').message, undefined);
assert.deepEqual(new Set(callsOf('tabs.setZoom').map(call => call.args[0])), new Set([agent.tabId, second.id, late.id]));
assert.ok(callsOf('tabs.setZoom').every(call => call.args[1] === 0), 'a tab was zoomed instead of put back');
assert.deepEqual(callsOf('windows.update').at(-1).args, [agent.windowId, { left: 0, top: 0, width: 1000, height: 800, state: 'normal' }]);
calls.length = 0;
chromeEvents.tabsZoom.fire({ tabId: agent.tabId, newZoomFactor: 1 });
await settle();
assert.equal(callsOf('tabs.setZoom').length, 0, 'a window let go of was zoomed again');

// A reflow of a window that is gone says so.
await hostMessage({ type: 'reflow', id: 'nobody', req: 6, ...phone() });
assert.deepEqual(lastTold('reflowed'), { type: 'reflowed', id: 'nobody', req: 6, message: 'the agent window is gone' });

// ---- every window an agent or its pages opened goes with it ----------------------------------------------
// 12-01 (the agent display's stray Chrome #95639): a window the agent's page opened (a sign-in popup), put
// at the agent's place, stayed open with no session after the agent's window closed.
const opener = await connect('opener', { left: 1600, top: 0, width: 800, height: 500 });
const popupWindow = await chrome.windows.create({});
const popupTab = { ...tabs.get(popupWindow.tabs[0].id), openerTabId: opener.tabId };
chromeEvents.tabsCreated.fire(popupTab);
await settle();
// A popup the popup opened (the next step of a sign-in) is the agent's too.
const nextWindow_ = await chrome.windows.create({});
chromeEvents.tabsCreated.fire({ ...tabs.get(nextWindow_.tabs[0].id), openerTabId: popupTab.id });
await settle();
assert.ok(callsOf('windows.update').some(call => call.args[0] === popupWindow.id), "the page's popup was not put at the agent's place");
calls.length = 0;
await hostMessage({ type: 'disconnect', id: 'opener' });
const removed = callsOf('windows.remove').map(call => call.args[0]);
assert.ok(removed.includes(opener.windowId), "the agent's window outlived it");
assert.ok(removed.includes(popupWindow.id), "a window the agent's page opened outlived the agent");
assert.ok(removed.includes(nextWindow_.id), 'a window its popup opened outlived the agent');

// A disconnect that comes while the window is being made: the window, once made, goes at once, and nothing
// of the agent is left (12-01: a window made after its session was closed stayed for good).
let letCreate;
holdCreate = new Promise(resolve => { letCreate = resolve; });
const before_ = new Set(windows.keys());
port.onMessage.fire({ type: 'connect', id: 'racing', relayUrl: 'ws://127.0.0.1:1/relay', worker: 'racing', label: 'racing', bounds: { left: 0, top: 0, width: 800, height: 500 } });
await settle();
await hostMessage({ type: 'disconnect', id: 'racing' });
holdCreate = null;
letCreate();
await settle();
await settle();
const left = [...windows.keys()].filter(id => !before_.has(id));
assert.deepEqual(left, [], 'a window made while its agent disconnected outlived it');
await hostMessage({ type: 'ping' });
assert.ok(!lastTold('pong').sessions.includes('racing'), 'the disconnected agent still has a session');

// ---- a page left for the person outlives its agent's tools -----------------------------------------------
// 12-03: a Google sign-in left for the person closed with its Worker. A window the daemon keeps stays open when
// the agent's tools let go of it, says its page's host, and closes only at the daemon's word.
const kept = await connect('kept');
const keptSocket = sockets.at(-1);
tabs.get(kept.tabId).url = 'https://accounts.google.com/signin';
await hostMessage({ type: 'keep', id: 'kept', keep: true });
assert.deepEqual(lastTold('page'), { type: 'page', id: 'kept', host: 'accounts.google.com' });
calls.length = 0;
keptSocket.onclose(); // the agent's tools go
await settle();
assert.equal(callsOf('windows.remove').length, 0, 'the window left for the person closed with its agent');
assert.ok(!told('closed').some(message => message.id === 'kept'), 'the daemon was told the kept window closed');
await hostMessage({ type: 'ping' });
assert.ok(lastTold('pong').sessions.includes('kept'), 'the kept window has no session');
// The person's input reaches the kept page with its agent's tools gone (Mewla for Mac's left page, 12-07).
calls.length = 0;
port.onMessage.fire({ type: 'input', id: 'kept', input: { method: 'Input.dispatchKeyEvent', params: { type: 'keyDown', key: 'x', text: 'x' } } });
await settleInput();
assert.ok(!told('input').some(message => message.id === 'kept' && message.message), 'input to the kept page was refused');
assert.deepEqual(callsOf('debugger.sendCommand').at(-1).args.slice(0, 2), [{ tabId: kept.tabId }, 'Input.dispatchKeyEvent']);
// The person goes on to the next step of the sign-in: the host is said again.
tabs.get(kept.tabId).url = 'https://myaccount.google.com/';
chromeEvents.tabsUpdated.fire(kept.tabId, { url: 'https://myaccount.google.com/' }, pageOf(tabs.get(kept.tabId)));
await settle();
assert.deepEqual(lastTold('page'), { type: 'page', id: 'kept', host: 'myaccount.google.com' });
// The person is done (Close, or an hour unused): the daemon closes it.
await hostMessage({ type: 'disconnect', id: 'kept' });
assert.ok(callsOf('windows.remove').some(call => call.args[0] === kept.windowId), 'the kept window stayed after the daemon closed it');
// Kept while the person held it and let go once its tools were gone: nothing holds it open, it closes.
const once = await connect('once');
const onceSocket = sockets.at(-1);
await hostMessage({ type: 'keep', id: 'once', keep: true });
onceSocket.onclose();
await settle();
calls.length = 0;
await hostMessage({ type: 'keep', id: 'once', keep: false });
assert.ok(callsOf('windows.remove').some(call => call.args[0] === once.windowId), 'a window no longer kept, with no tools, stayed');
// Not kept: the window goes with its agent's tools, as before.
const plain = await connect('plain');
calls.length = 0;
sockets.at(-1).onclose();
await settle();
assert.ok(callsOf('windows.remove').some(call => call.args[0] === plain.windowId), "an agent's window outlived its tools");

// ---- a Worker's tools restart: its next tools take its window back ----------------------------------------
// 12-07: Claude restarted a Session's MCP servers, and the Worker's Apple account page closed with the old tools. A
// window the daemon keeps as its tools go is taken back by the Worker's next tools, with every tab in it.
const restarted = await connect('restarted');
const oldSocket = sockets.at(-1);
const account = makeTab(restarted.windowId);
account.url = 'https://account.apple.com/';
makeTab(restarted.windowId).url = 'chrome://newtab/';
await hostMessage({ type: 'keep', id: 'restarted', keep: true });
oldSocket.onclose(); // the old tools go
await settle();
const windowsBefore = windows.size;
calls.length = 0;
await hostMessage({ type: 'rejoin', id: 'restarted', relayUrl: 'ws://127.0.0.1:1/relay', worker: 'restarted' });
assert.deepEqual(lastTold('rejoined'), { type: 'rejoined', id: 'restarted', windowId: restarted.windowId });
const newSocket = sockets.at(-1);
assert.notEqual(newSocket, oldSocket, 'the new tools got no relay connection of their own');
const offered = newSocket.sent.filter(message => message.method === 'chrome.tabs.onCreated').map(message => message.params[0].id);
assert.deepEqual(offered.sort(), [restarted.tabId, account.id].sort(), "the new tools weren't offered every tab of the window (and no chrome:// page)");
assert.ok(newSocket.sent.some(message => message.method === 'extension.initialized'), 'the new tools never heard the extension is ready');
assert.equal(windows.size, windowsBefore, 'the new tools opened a window');
assert.equal(callsOf('windows.remove').length, 0, 'the window closed as its tools came back');
// The Worker ends: the daemon lets go of the window and its tools close it as they go.
await hostMessage({ type: 'keep', id: 'restarted', keep: false });
assert.equal(callsOf('windows.remove').length, 0, 'the window closed under the tools at work in it');
newSocket.onclose();
await settle();
assert.ok(callsOf('windows.remove').some(call => call.args[0] === restarted.windowId), "an ended Worker's window stayed");
// The next tools come before the old ones are gone (Claude starts them at once): the old connection is let go, and
// its end later does not close the window the new one works in.
const overlap = await connect('overlap');
const goingSocket = sockets.at(-1);
await hostMessage({ type: 'keep', id: 'overlap', keep: true });
await hostMessage({ type: 'rejoin', id: 'overlap', relayUrl: 'ws://127.0.0.1:1/relay', worker: 'overlap' });
assert.deepEqual(lastTold('rejoined'), { type: 'rejoined', id: 'overlap', windowId: overlap.windowId });
assert.equal(goingSocket.readyState, 3, 'the old tools kept their connection to the window');
const comingSocket = sockets.at(-1);
await hostMessage({ type: 'keep', id: 'overlap', keep: false });
calls.length = 0;
goingSocket.onclose();
await settle();
assert.equal(callsOf('windows.remove').length, 0, "the old tools' end closed the window the new ones work in");
comingSocket.onclose();
await settle();
assert.ok(callsOf('windows.remove').some(call => call.args[0] === overlap.windowId), 'the window outlived its last tools');
// A window that is not kept and whose tools are at work is theirs: other tools get a new window. So does a window
// gone, or another Worker's.
await connect('busy');
await hostMessage({ type: 'rejoin', id: 'busy', relayUrl: 'ws://127.0.0.1:1/relay', worker: 'busy' });
assert.ok(lastTold('rejoined').message, 'tools took a window that other tools work in');
await hostMessage({ type: 'rejoin', id: 'gone', relayUrl: 'ws://127.0.0.1:1/relay', worker: 'gone' });
assert.deepEqual(lastTold('rejoined'), { type: 'rejoined', id: 'gone', message: 'no such window' });
await hostMessage({ type: 'keep', id: 'busy', keep: true });
await hostMessage({ type: 'rejoin', id: 'busy', relayUrl: 'ws://127.0.0.1:1/relay', worker: 'someone-else' });
assert.deepEqual(lastTold('rejoined'), { type: 'rejoined', id: 'busy', message: 'no such window' });
await hostMessage({ type: 'disconnect', id: 'busy' });

// ---- Mewla goes away while a window is laid out ---------------------------------------------------------
// Nobody views the window from a phone any more: it is put back, and in the person's own Chrome the agent's
// window closes with the daemon.
const held = await connect('held');
await hostMessage({ type: 'reflow', id: 'held', req: 7, ...phone() });
assert.equal(zoom.get(held.tabId), 2.5);
calls.length = 0;
port.onDisconnect.fire();
await settle();
assert.equal(zoom.get(held.tabId), 1, 'the window stayed laid out for a phone that is gone');
assert.ok(callsOf('windows.remove').some(call => call.args[0] === held.windowId), 'the agent window outlived the daemon');

// ---- an agent pins its page's size ---------------------------------------------------------------------------
// 12-09 (owner, 0G App test site): an agent's Playwright pinned its page to 1440x900 and 390x844 in the agent
// browser, whose window the person's phone view had laid out in the phone's shape; Chrome drew the page at the
// window's top left, cut off on the right, an empty band below. The size is asked of the daemon first, which lays
// the window out for that page (or refuses it); only then does the size reach the page.
// Mewla comes back (the agent browser's extension reconnects by itself): fresh listeners for the new connection.
const reconnect = async ms => {
  port.onMessage = event();
  port.onDisconnect = event();
  await new Promise(resolve => setTimeout(resolve, ms));
  await settle();
};
await reconnect(1100);
// A window the daemon does not lay out (the person's own Chrome, an older daemon): the size goes to the page as it
// is, nothing asked.
const outsider = await connect('outsider', { left: 0, top: 0, width: 1280, height: 800 });
const outsiderTools = sockets.at(-1);
outsiderTools.onmessage({ data: JSON.stringify({ id: 90, method: 'chrome.debugger.attach', params: [{ tabId: outsider.tabId }, '1.3'] }) });
await settle();
outsiderTools.onmessage({ data: JSON.stringify({ id: 91, method: 'chrome.debugger.sendCommand', params: [{ tabId: outsider.tabId }, 'Emulation.setDeviceMetricsOverride', { width: 800, height: 600, deviceScaleFactor: 1, mobile: false }] }) });
for (let i = 0; i < 20 && !outsiderTools.sent.some(message => message.id === 91); i++) await settle();
assert.ok(outsiderTools.sent.some(message => message.id === 91 && !message.error), "a size in a window the daemon does not lay out failed");
assert.equal(told('pin').length, 0, 'a window the daemon does not lay out was asked about');
await hostMessage({ type: 'disconnect', id: 'outsider' });
await hostMessage({ type: 'connect', id: 'pinner', relayUrl: 'ws://127.0.0.1:1/relay', worker: 'pinner', label: 'pinner', bounds: { left: 1280, top: 0, width: 1280, height: 800 }, pins: true });
const pinner = { windowId: lastTold('connected').windowId };
pinner.tabId = [...tabs.values()].find(tab => tab.windowId === pinner.windowId).id;
const tools = sockets.at(-1);
let nextCommand = 100;
// One of Playwright's commands through the relay; resolves to the relay's answer.
const fromTools = async (method, params, tabId = pinner.tabId) => {
  const id = nextCommand++;
  tools.onmessage({ data: JSON.stringify({ id, method: 'chrome.debugger.sendCommand', params: [{ tabId }, method, params] }) });
  for (let i = 0; i < 100; i++) {
    await settle();
    const answer = tools.sent.find(message => message.id === id);
    if (answer) return answer;
    await new Promise(resolve => setTimeout(resolve, 5));
  }
  return undefined;
};
const reaching = method => callsOf('debugger.sendCommand').filter(call => call.args[1] === method).map(call => call.args[2]);
tools.onmessage({ data: JSON.stringify({ id: nextCommand++, method: 'chrome.debugger.attach', params: [{ tabId: pinner.tabId }, '1.3'] }) });
await settle();
await hostMessage({ type: 'role', agent: true });
// The daemon's answer to the next pin, once asked.
const answerPin = async (message) => {
  for (let i = 0; i < 50 && !told('pin').some(pin => !pin.answered); i++) await settle();
  const pin = told('pin').find(pin => !pin.answered);
  assert.ok(pin, 'the daemon was not asked to lay the window out for the page');
  pin.answered = true;
  await hostMessage({ type: 'pinned', id: pin.id, req: pin.req, ...(message ? { message } : {}) });
  return pin;
};
calls.length = 0;
const phoneSize = { width: 390, height: 844, deviceScaleFactor: 3, mobile: true };
let answer = fromTools('Emulation.setDeviceMetricsOverride', phoneSize);
await settle();
assert.equal(reaching('Emulation.setDeviceMetricsOverride').length, 0, 'the page took the size before its window did');
let pin = await answerPin();
assert.deepEqual([pin.id, pin.bounds], ['pinner', { width: 390, height: 844 }]);
answer = await answer;
assert.ok(answer && !answer.error, `the pin failed: ${answer?.error}`);
assert.deepEqual(reaching('Emulation.setDeviceMetricsOverride'), [phoneSize]);
// The person's tap through the view reaches the pinned page where it was made: the page measures its pinned size,
// not its window's (12-09 on a Mac: a 390-wide page in Chrome's narrowest window, 500 wide), so the window's bars
// are what the window and the tab say.
measured = [110, TOP_BAR];
calls.length = 0;
await hostMessage({ type: 'input', id: 'pinner', input: { method: 'Input.dispatchMouseEvent', params: { type: 'mousePressed', x: 380, y: 800 + TOP_BAR, button: 'left', clickCount: 1 } } });
await settleInput();
const tap = callsOf('debugger.sendCommand').find(call => call.args[1] === 'Input.dispatchMouseEvent');
assert.deepEqual([tap?.args[2].x, tap?.args[2].y], [380, 800], 'a tap on a pinned page landed off where it was made');
measured = undefined;
// 12-31: the agent is done, and the person's phone opens its page: the pinned size gives way to the view's layout, and
// comes back as it was. Where the page is in its window is said for a picture without the window's bars.
await hostMessage({ type: 'where', id: 'pinner', req: 'w1' });
assert.deepEqual(lastTold('reflowed').bounds, { left: 1280, top: TOP_BAR, width: 1280, height: 800 - TOP_BAR });
calls.length = 0;
await hostMessage({ type: 'aside', id: 'pinner', req: 'a1', aside: true });
assert.deepEqual([lastTold('reflowed').req, lastTold('reflowed').message], ['a1', undefined]);
await hostMessage({ type: 'reflow', id: 'pinner', req: 'r-aside', bounds: { left: 1280, top: 0, width: 744, height: 1200 }, zoom: 2 });
assert.equal(reaching('Emulation.clearDeviceMetricsOverride').length, 1, 'the pinned size stayed');
assert.deepEqual(reaching('Emulation.setDeviceMetricsOverride').map(params => params.scale), [2], 'the page was not laid out for the phone');
calls.length = 0;
await hostMessage({ type: 'aside', id: 'pinner', req: 'a2', aside: false });
assert.deepEqual(reaching('Emulation.setDeviceMetricsOverride'), [phoneSize], 'the agent\'s size did not come back');
await hostMessage({ type: 'reflow', id: 'pinner', req: 'r-back', bounds: { left: 1280, top: 0, width: 500, height: 844 }, zoom: 1 });
await hostMessage({ type: 'reflow', id: 'pinner', req: 'r-home', zoom: 0 });
// The same size again asks nothing.
const pinsAsked = told('pin').length;
assert.ok(!(await fromTools('Emulation.setDeviceMetricsOverride', phoneSize)).error);
assert.equal(told('pin').length, pinsAsked, 'the same size was asked again');
// A size the daemon cannot lay out: the agent hears why, and the page keeps its size.
calls.length = 0;
const refusal = 'a page of 1440x900 does not fit this browser window: … headless browser …';
answer = fromTools('Emulation.setDeviceMetricsOverride', { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
await answerPin(refusal);
answer = await answer;
assert.equal(answer.error, refusal);
assert.equal(reaching('Emulation.setDeviceMetricsOverride').length, 0, 'a refused size reached the page');
// The window shows another tab of the agent's: it lets go of the size; back on the pinned tab, it takes it again.
const other = makeTab(pinner.windowId);
tabs.get(pinner.tabId).active = false;
chromeEvents.tabsActivated.fire({ tabId: other.id, windowId: pinner.windowId });
pin = await answerPin();
assert.deepEqual(pin.bounds, { width: 0, height: 0 });
tabs.get(other.id).active = false;
tabs.get(pinner.tabId).active = true;
chromeEvents.tabsActivated.fire({ tabId: pinner.tabId, windowId: pinner.windowId });
pin = await answerPin();
assert.deepEqual(pin.bounds, { width: 390, height: 844 });
tabs.delete(other.id);
// Mewla restarts: the window keeps the page's layout (nobody else is to put it back), and the hello lists the
// size for the next daemon to lay out again.
await hostMessage({ type: 'reflow', id: 'pinner', req: 'r-pin', bounds: { left: 1280, top: 0, width: 500, height: 844 }, zoom: 1 });
calls.length = 0;
port.onDisconnect.fire();
await settle();
assert.equal(callsOf('windows.update').filter(call => call.args[0] === pinner.windowId).length, 0, 'a window pinned by its agent was put back while Mewla was away');
const hellos = told('hello').length;
await reconnect(2200);
assert.equal(told('hello').length, hellos + 1, 'the extension did not say hello again');
assert.deepEqual(lastTold('hello').windows.find(window => window.id === 'pinner')?.pin, { width: 390, height: 844 });
await hostMessage({ type: 'role', agent: true });
// The agent lets go of the size: the daemon hears it.
answer = fromTools('Emulation.clearDeviceMetricsOverride', {});
pin = await answerPin();
assert.deepEqual(pin.bounds, { width: 0, height: 0 });
assert.ok(!(await answer).error);
// A size pinned and then its tools' debugger gone (Chrome drops the size with it), the window kept for the person:
// the daemon hears it let go. (A window that closes with its tools takes its size with it.)
await hostMessage({ type: 'keep', id: 'pinner', keep: true });
answer = fromTools('Emulation.setDeviceMetricsOverride', { width: 1280, height: 720, deviceScaleFactor: 1, mobile: false });
await answerPin();
assert.ok(!(await answer).error);
tools.onclose();
pin = await answerPin();
assert.deepEqual(pin.bounds, { width: 0, height: 0 });

// ---- a Mac: the person's Chrome keeps the windows on an agent display that outlives the daemon ------------------
// 12-13: a Mac's agent display went with every restart of Mewla, and the person's Chrome closed the agents' windows
// with it. A daemon whose display a helper keeps says so (role keepsDisplay); its windows there then stay, untouched,
// for the next daemon, which the hello tells where each is. One without a place there closes as before; so does one
// the window server moves off the display all the same (it went), which would otherwise sit on the person's screen.
port.onDisconnect.fire();
await settle();
await reconnect(1500);
await hostMessage({ type: 'role', keepsDisplay: true });
const macCell = { left: 3024, top: 0, width: 800, height: 500 };
const onDisplay = await connect('mac-kept', macCell);
await hostMessage({ type: 'connect', id: 'mac-loose', relayUrl: 'ws://127.0.0.1:1/relay', worker: 'mac-loose', label: 'mac-loose' });
const loose = lastTold('connected').windowId;
calls.length = 0;
port.onDisconnect.fire();
await settle();
assert.ok(!callsOf('windows.remove').some(call => call.args[0] === onDisplay.windowId), 'a window on the surviving agent display closed with the daemon');
assert.ok(!callsOf('windows.update').some(call => call.args[0] === onDisplay.windowId), 'a window kept for the next daemon was moved or focused');
assert.ok(callsOf('windows.remove').some(call => call.args[0] === loose), 'a window with no place on the agent display outlived the daemon');
await reconnect(1500);
const macHello = lastTold('hello').windows.find(window => window.id === 'mac-kept');
assert.deepEqual(macHello?.bounds, macCell, 'the hello did not say where the kept window is');
assert.equal(macHello?.worker, 'mac-kept');
await hostMessage({ type: 'role', keepsDisplay: true });
// Away again, and the display goes all the same: the window server moves the window onto the person's screen. On the
// MacBook (12-13) the extension was trying to reconnect by then (its port set again, no daemon behind it), and Chrome
// said nothing of the move: the window stayed there. It is looked at while the daemon is away, whatever the port.
calls.length = 0;
port.onDisconnect.fire();
await settle();
assert.ok(!callsOf('windows.remove').some(call => call.args[0] === onDisplay.windowId));
await reconnect(1500); // a reconnect is tried: no daemon answers with its role
Object.assign(windows.get(onDisplay.windowId), { left: 200, top: 120 });
await new Promise(resolve => setTimeout(resolve, 400));
await settle();
assert.ok(callsOf('windows.remove').some(call => call.args[0] === onDisplay.windowId), 'a kept window moved onto the person\'s screen stayed');
// Chrome's own word of a move closes one at once too.
port.onDisconnect.fire();
await settle();
await reconnect(1500);
await hostMessage({ type: 'role', keepsDisplay: true });
const keptTwo = await connect('mac-kept-2', macCell);
port.onDisconnect.fire();
await settle();
const movedSecond = { ...windows.get(keptTwo.windowId), left: 200, top: 120 };
Object.assign(windows.get(keptTwo.windowId), movedSecond);
chromeEvents.windowsBounds.fire(movedSecond);
await settle();
assert.ok(callsOf('windows.remove').some(call => call.args[0] === keptTwo.windowId), 'a kept window Chrome said moved stayed');
// A daemon that does not say its display survives: the person's Chrome closes its windows with it, as before.
await reconnect(1500);
await hostMessage({ type: 'role' });
const macPlain = await connect('mac-plain', macCell);
calls.length = 0;
port.onDisconnect.fire();
await settle();
assert.ok(callsOf('windows.remove').some(call => call.args[0] === macPlain.windowId), 'a window outlived a daemon whose display goes with it');

console.log = () => {};
process.stdout.write('ok\n');
process.exit(0);
