// Run by TestRelayHeal: node testdata/relay_test.mjs <path to extension/relay.js>
//
// relay.js with a stand-in `chrome` and WebSocket: Chrome takes an agent's tab from the debugger (a password
// manager's menu frame), and the page stays Playwright's. It checks what the relay tells Playwright and asks of
// Chrome, never Chrome itself.
import assert from 'node:assert/strict';
import { pathToFileURL } from 'node:url';

console.log = (...args) => console.error(...args);

function event() {
  const listeners = new Set();
  return {
    addListener: listener => listeners.add(listener),
    removeListener: listener => listeners.delete(listener),
    fire: (...args) => { for (const listener of [...listeners]) listener(...args); },
  };
}

const FOREIGN = 'Cannot access a chrome-extension:// URL of different extension';
const tabs = new Map([[7, { id: 7, windowId: 3, url: 'https://github.com/sessions/sudo' }]]);
let tabZoom = 1; // the zoom of the page's tab
const sent = []; // commands that reached Chrome: [method, params]
const tabUpdates = []; // chrome.tabs.update calls: [tabId, props]
let attached = new Set();
let refuseAttach = []; // errors the next attaches throw, in order
let failNext = ''; // an error the next page command throws
let afterFailure; // what Chrome does a moment after that error
let frames = 2; // frames of other extensions in the page, taken out by frames.js
const dropped = [];
let nextScript = 1;
const events = { debuggerEvent: event(), debuggerDetach: event(), tabsCreated: event(), tabsRemoved: event() };
globalThis.chrome = {
  runtime: { id: 'mewla' },
  debugger: {
    onEvent: events.debuggerEvent, onDetach: events.debuggerDetach,
    attach: async target => {
      if (attached.has(target.tabId)) throw new Error(`Another debugger is already attached to the tab with id: ${target.tabId}.`);
      const refusal = refuseAttach.shift();
      if (refusal) throw new Error(refusal);
      if (frames) throw new Error(FOREIGN);
      attached.add(target.tabId);
    },
    detach: async target => { attached.delete(target.tabId); },
    sendCommand: async (target, method, params) => {
      await null;
      if (!attached.has(target.tabId)) throw new Error(`Debugger is not attached to the tab with id: ${target.tabId}.`);
      if (failNext) { const why = failNext; failNext = ''; afterFailure?.(); afterFailure = undefined; throw new Error(why); }
      sent.push([method, params, target.sessionId]);
      if (method === 'Page.addScriptToEvaluateOnNewDocument') return { identifier: String(nextScript++) };
      if (method === 'Page.getLayoutMetrics') {
        const sizes = by => ({ layoutViewport: { clientWidth: 400 * by }, visualViewport: { pageX: 0, pageY: 100 * by, clientWidth: 400 * by, scale: 1 }, contentSize: { width: 400 * by, height: 3000 * by } });
        const css = sizes(1);
        return { ...sizes(tabZoom), cssLayoutViewport: css.layoutViewport, cssVisualViewport: css.visualViewport, cssContentSize: css.contentSize };
      }
      return {};
    },
  },
  tabs: {
    getZoom: async () => tabZoom,
    onCreated: events.tabsCreated, onRemoved: events.tabsRemoved,
    get: async id => { if (!tabs.has(id)) throw new Error('No tab with id ' + id); return { ...tabs.get(id) }; },
    update: async (id, props) => {
      tabUpdates.push([id, props]);
      if (props.active) for (const tab of tabs.values()) if (tab.windowId === tabs.get(id).windowId) tab.active = false;
      Object.assign(tabs.get(id), props);
    },
    sendMessage: async (tabId, message) => {
      assert.equal(message.type, 'mewla-drop-foreign-frames');
      dropped.push(tabId);
      const n = frames;
      frames = 0;
      return n;
    },
  },
};
const sockets = [];
globalThis.WebSocket = class {
  static OPEN = 1;
  readyState = 1;
  out = [];
  constructor() { sockets.push(this); }
  send(text) { this.out.push(JSON.parse(text)); }
  close() { this.readyState = 3; this.closed = true; }
};

const { RelayConnection, heals, sendAsPerson, personHolds } = await import(pathToFileURL(process.argv[2]).href);

const settle = async (ms = 0) => { await new Promise(resolve => setTimeout(resolve, ms)); for (let i = 0; i < 20; i++) await new Promise(resolve => setImmediate(resolve)); };
const ws = new WebSocket();
const relay = new RelayConnection(ws, { windowId: 3 });
const notes = [];
relay.onnote = text => notes.push(text);
let nextId = 1;
// A command from Playwright; resolves to the relay's answer.
const command = async (method, params) => {
  const id = nextId++;
  ws.onmessage({ data: JSON.stringify({ id, method, params }) });
  for (let i = 0; i < 400; i++) {
    const answer = ws.out.find(message => message.id === id);
    if (answer) return answer;
    await settle(5);
  }
  throw new Error(`no answer to ${method}`);
};
const page = (method, params = {}) => command('chrome.debugger.sendCommand', [{ tabId: 7 }, method, params]);
const toPlaywright = method => ws.out.filter(message => message.method === method);

// Playwright attaches the agent's tab and turns things on, as Playwright 0.0.83 does (logged through this relay).
frames = 0;
assert.ok(!(await command('chrome.debugger.attach', [{ tabId: 7 }, '1.3'])).error);
for (const [method, params] of [
  ['Page.enable'], ['Page.getFrameTree'], ['Log.enable'], ['Page.setLifecycleEventsEnabled', { enabled: true }], ['Runtime.enable'],
  ['Page.addScriptToEvaluateOnNewDocument', { source: '', worldName: 'utility' }], ['Network.enable'],
  ['Target.setAutoAttach', { autoAttach: true, waitForDebuggerOnStart: true, flatten: true }],
  ['Page.createIsolatedWorld', { frameId: 'F1', worldName: 'utility' }], ['Page.setInterceptFileChooserDialog', { enabled: true }],
  ['Network.disable'], ['Network.enable', { maxPostDataSize: 1 }], ['Runtime.evaluate', { expression: '1' }],
])
  assert.ok(!(await page(method, params)).error, method);
const firstScript = sent.find(([method]) => method === 'Page.addScriptToEvaluateOnNewDocument');
assert.ok(firstScript);
// An out-of-process frame and a worker of the page are attached as child sessions.
events.debuggerEvent.fire({ tabId: 7 }, 'Target.attachedToTarget', { sessionId: 'S1', targetInfo: { targetId: 'T1', type: 'iframe' } });
events.debuggerEvent.fire({ tabId: 7 }, 'Target.attachedToTarget', { sessionId: 'S2', targetInfo: { targetId: 'T2', type: 'worker' } });

// 2026-12-30: a page laid out for the person's phone is zoomed, and the agent's screenshot of it was its top left
// corner. Playwright measures and clips in the page's own pixels; Chrome gets the clip in the zoomed ones.
tabZoom = 2;
const metrics = (await page('Page.getLayoutMetrics')).result;
assert.equal(metrics.contentSize.width, 400);
assert.equal(metrics.visualViewport.pageY, 100);
await page('Page.captureScreenshot', { format: 'png', clip: { x: 0, y: 100, width: 400, height: 800, scale: 1 } });
assert.deepEqual(sent.at(-1)[1], { format: 'png', clip: { x: 0, y: 200, width: 800, height: 1600, scale: 0.5 } });
tabZoom = 1;
await page('Page.captureScreenshot', { format: 'png', clip: { x: 0, y: 100, width: 400, height: 800, scale: 1 } });
assert.deepEqual(sent.at(-1)[1].clip, { x: 0, y: 100, width: 400, height: 800, scale: 1 }, 'a page at its own size is captured as asked');

// 2026-12-30: a page drawn larger for the person's phone (layOut). The agent's tools count in the page's own pixels and
// Chrome takes their input in the window's; distances to scroll stay. A page size the agent pins comes first.
assert.equal(await relay.layOut(7, 2), true);
assert.equal(await relay.layOut(99, 2), false, 'a tab these tools do not hold is the caller\'s to zoom');
const over = () => sent.filter(([method]) => /DeviceMetricsOverride$/.test(method)).map(([, params]) => params.scale ?? params.width ?? 'cleared');
sent.length = 0;
await page('Input.dispatchMouseEvent', { type: 'mouseWheel', x: 10, y: 20, deltaX: 0, deltaY: 100 });
assert.deepEqual(sent.at(-1)[1], { type: 'mouseWheel', x: 20, y: 40, deltaX: 0, deltaY: 100 });
await page('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [{ x: 10, y: 20, id: 1 }] });
assert.deepEqual(sent.at(-1)[1], { type: 'touchStart', touchPoints: [{ x: 20, y: 40, id: 1 }] });
await page('Emulation.setDeviceMetricsOverride', { width: 800, height: 600, deviceScaleFactor: 1, mobile: false });
await page('Input.dispatchMouseEvent', { type: 'mousePressed', x: 10, y: 20 });
assert.equal(sent.at(-1)[1].x, 10, 'a pinned page is not drawn larger');
await page('Emulation.clearDeviceMetricsOverride');
assert.deepEqual(over(), [800, 'cleared', 2], 'the layout did not come back once the agent let its size go');
assert.equal(relay.scaleOf(7), 2);

// ---- Chrome takes the tab: a password manager's menu put two frames of its own into the page ----------------
sent.length = 0;
frames = 2;
attached.delete(7);
const outBefore = ws.out.length;
// Chrome first says the out-of-process frame's session is gone, then takes the tab.
events.debuggerEvent.fire({ tabId: 7 }, 'Target.detachedFromTarget', { sessionId: 'S1', targetId: 'T1' });
events.debuggerDetach.fire({ tabId: 7 }, 'target_closed');
// A command Playwright sends meanwhile waits for the page to come back, then goes.
const held = page('Runtime.evaluate', { expression: 'document.title' });
await settle(50);
const answerHeld = await held;
assert.ok(!answerHeld.error, `the held command failed: ${answerHeld.error}`);
const said = ws.out.slice(outBefore);
// Playwright never hears that the page went: it hears that the worker and the contexts are gone. The frame is
// attached again by the new session (a frame swap to Playwright), never said to be gone.
assert.equal(said.filter(m => m.method === 'chrome.debugger.onDetach').length, 0, 'Playwright heard the page close');
assert.deepEqual(said.filter(m => m.params?.[1] === 'Target.detachedFromTarget').map(m => m.params), [[{ tabId: 7 }, 'Target.detachedFromTarget', { sessionId: 'S2', targetId: 'T2' }]]);
assert.ok(said.some(m => m.params?.[1] === 'Runtime.executionContextsCleared'));
assert.deepEqual(dropped, [7], 'the frames were not taken out');
await settle(80);
assert.equal(ws.out.slice(outBefore).filter(m => m.params?.[1] === 'Target.detachedFromTarget' && m.params?.[2]?.sessionId === 'S1').length, 0, 'Playwright heard the frame go');
// What Playwright had turned on is put back on the new session, in the order sent, before the held command.
assert.deepEqual(sent.map(([method]) => method), [
  'Emulation.setFocusEmulationEnabled', 'Page.enable', 'Log.enable', 'Page.setLifecycleEventsEnabled', 'Runtime.enable',
  'Page.addScriptToEvaluateOnNewDocument', 'Target.setAutoAttach', 'Page.createIsolatedWorld', 'Page.setInterceptFileChooserDialog',
  'Network.enable', 'Emulation.setDeviceMetricsOverride', 'Runtime.evaluate',
]);
assert.equal(sent.at(-2)[1].scale, 2, "the person's layout did not come back with the page");
assert.deepEqual(sent.find(([method]) => method === 'Network.enable')[1], { maxPostDataSize: 1 });
assert.equal(heals.at(-1).outcome, 'healed');
assert.equal(heals.at(-1).frames, 2);
assert.equal(ws.closed, undefined);
// Playwright removes its script by the identifier it was given: the new session's one is removed.
sent.length = 0;
assert.ok(!(await page('Page.removeScriptToEvaluateOnNewDocument', { identifier: '1' })).error);
assert.deepEqual(sent[0][1], { identifier: '2' });

// ---- an out-of-process frame that goes on its own is told to Playwright, a moment later -------------------
events.debuggerEvent.fire({ tabId: 7 }, 'Target.attachedToTarget', { sessionId: 'S3', targetInfo: { targetId: 'T3', type: 'iframe' } });
events.debuggerEvent.fire({ tabId: 7 }, 'Target.detachedFromTarget', { sessionId: 'S3', targetId: 'T3' });
await settle(80);
assert.equal(ws.out.filter(m => m.params?.[1] === 'Target.detachedFromTarget' && m.params?.[2]?.sessionId === 'S3').length, 1);

// ---- a command Chrome cut short by taking the tab says so --------------------------------------------------
failNext = 'Detached while handling command.';
// The detach comes a moment after the failure, inside the relay's wait for it. Its timer is set before the relay's
// longer one, so a stalled machine cannot run them the other way round (a timer of the test's own, set later, could).
afterFailure = () => setTimeout(() => {
  frames = 1;
  attached.delete(7);
  events.debuggerDetach.fire({ tabId: 7 }, 'target_closed');
}, 10);
const cutAnswer = await page('Input.insertText', { text: '12345678' });
assert.match(cutAnswer.error, /Input\.insertText was cut short: Chrome took this page from the browser tools for a moment/);
assert.equal(heals.at(-1).outcome, 'healed');

// ---- Chrome takes it again while it is being given back: the heal starts over -----------------------------
frames = 1;
refuseAttach = [FOREIGN];
attached.delete(7);
events.debuggerDetach.fire({ tabId: 7 }, 'target_closed');
await settle(300);
assert.equal(heals.at(-1).outcome, 'healed');
assert.ok(heals.at(-1).tries >= 2);

// ---- a page that cannot be had back: Playwright lets go, the agent hears why, the window stays ------------
refuseAttach = Array(200).fill('Cannot access a chrome:// URL');
attached.delete(7);
const outLost = ws.out.length;
events.debuggerDetach.fire({ tabId: 7 }, 'target_closed');
await settle(100);
assert.equal(heals.at(-1).outcome, 'lost');
assert.equal(ws.out.slice(outLost).filter(m => m.method === 'chrome.debugger.onDetach').length, 1);
assert.equal(notes.length, 1);
assert.match(notes[0], /^Chrome took the page https:\/\/github.com\/sessions\/sudo from your browser tools and did not give it back: Cannot access a chrome:\/\/ URL\. The page is still open/);
assert.equal(ws.closed, undefined, 'the relay closed (and with it the agent window) over a page that is still open');
const lostAnswer = await page('Runtime.evaluate', { expression: '1' });
assert.match(lostAnswer.error, /not attached/);
// Once Chrome lets it, the tab is offered again, as a new page.
refuseAttach = [];
await settle(1300);
assert.equal(toPlaywright('chrome.tabs.onCreated').at(-1)?.params?.[0]?.id, 7);
assert.match(notes.at(-1), /is yours again, as a new tab/);

// ---- the tab went to another extension's own page: given up at once, and said so ----------------------------
assert.ok(!(await command('chrome.debugger.attach', [{ tabId: 7 }, '1.3'])).error);
tabs.get(7).url = 'chrome-extension://otherext/popup.html';
refuseAttach = Array(200).fill(FOREIGN);
attached.delete(7);
events.debuggerDetach.fire({ tabId: 7 }, 'target_closed');
await settle(100);
assert.equal(heals.at(-1).outcome, 'lost');
assert.equal(heals.at(-1).tries, 1);
assert.match(notes.at(-1), /chrome-extension:\/\/otherext\/popup\.html from your browser tools .*the tab went to another extension's own page/);
// Chrome hides the address of another extension's page: the same, with no address.
refuseAttach = [];
await settle(1300);
assert.ok(!(await command('chrome.debugger.attach', [{ tabId: 7 }, '1.3'])).error);
tabs.get(7).url = undefined;
refuseAttach = Array(200).fill(FOREIGN);
attached.delete(7);
events.debuggerDetach.fire({ tabId: 7 }, 'target_closed');
await settle(100);
assert.equal(heals.at(-1).tries, 1);
assert.match(notes.at(-1), /^Chrome took the page from your browser tools and did not give it back: the tab went to another extension's own page/);
refuseAttach = [];
tabs.get(7).url = 'https://github.com/sessions/sudo';
await settle(1300);
assert.match(notes.at(-1), /is yours again, as a new tab/);

// ---- the tab the agent acts in is the one its window shows (12-07) --------------------------------------------
// Chrome took the Groups tab from the agent, which went on in another tab of its window, behind it: the person's
// view showed the old page a step behind, and their input went there.
tabs.get(7).active = true;
tabUpdates.length = 0;
tabs.set(8, { id: 8, windowId: 3, url: 'about:blank', active: false });
frames = 0;
assert.ok(!(await command('chrome.debugger.attach', [{ tabId: 8 }, '1.3'])).error);
const tab8 = (method, params = {}) => command('chrome.debugger.sendCommand', [{ tabId: 8 }, method, params]);
// What Playwright sets up in a tab it is given does not bring the tab up, nor its evaluations there (it evaluates in
// every new page at once: on real Chrome a Runtime.callFunctionOn brought a stale tab back to the front).
assert.ok(!(await tab8('Page.enable')).error);
assert.ok(!(await tab8('Runtime.evaluate', { expression: '1' })).error);
assert.ok(!(await tab8('Runtime.callFunctionOn', { functionDeclaration: '() => 1' })).error);
await settle();
assert.deepEqual(tabUpdates, []);
// The agent's own step in it does.
assert.ok(!(await tab8('Page.navigate', { url: 'https://groups.google.com/' })).error);
await settle();
assert.deepEqual(tabUpdates, [[8, { active: true }]]);
assert.equal(tabs.get(8).active, true);
assert.equal(tabs.get(7).active, false);
// A tab already in front is left as it is; a window kept out of the way (minimized) is never brought up.
assert.ok(!(await tab8('Input.dispatchMouseEvent', { type: 'mouseMoved', x: 1, y: 1 })).error);
await settle();
assert.equal(tabUpdates.length, 1);
const hidden = new RelayConnection(new WebSocket(), { windowId: 3, minimize: true });
hidden._show(7);
await settle();
assert.equal(tabUpdates.length, 1);
hidden.close('done');

// ---- the person's input reaches a tab the agent's tools do not hold ----------------------------------------
// Tab 9: Chrome took it from the agent (a password manager's frame is in it), or the agent's tools let go of the
// window it is in (a page left for the person). The extension's own debugger takes the person's input there.
tabs.set(9, { id: 9, windowId: 3, url: 'https://accounts.example.com/', active: false });
frames = 1;
sent.length = 0;
dropped.length = 0;
await sendAsPerson(9, 'Input.dispatchKeyEvent', { type: 'keyDown', text: 'a' });
assert.deepEqual(dropped, [9], "the other extension's frames were not taken out first");
assert.ok(personHolds(9));
assert.deepEqual(sent.map(([method]) => method), ['Emulation.setFocusEmulationEnabled', 'Input.dispatchKeyEvent']);
// Kept for the next key: not attached again.
await sendAsPerson(9, 'Input.dispatchKeyEvent', { type: 'keyUp' });
assert.equal(sent.filter(([method]) => method === 'Emulation.setFocusEmulationEnabled').length, 1);
// Chrome takes it mid-key (the menu came back as the click focused the field): attached again, the key sent again.
failNext = 'Detached while handling command.';
frames = 1;
await sendAsPerson(9, 'Input.dispatchKeyEvent', { type: 'keyDown', text: 'b' });
assert.deepEqual(sent.at(-1), ['Input.dispatchKeyEvent', { type: 'keyDown', text: 'b' }, undefined]);
assert.ok(personHolds(9));
// The relay routes the person's input: through the agent's debugger on a tab its tools hold, else the person's.
sent.length = 0;
await relay.inputTo(8, 'Input.dispatchMouseEvent', { type: 'mousePressed', x: 5, y: 5 });
assert.ok(!personHolds(8), "the person's debugger took a tab the agent's tools hold");
assert.equal(sent.at(-1)[0], 'Input.dispatchMouseEvent');
await relay.inputTo(9, 'Input.dispatchMouseEvent', { type: 'mouseReleased', x: 5, y: 5 });
assert.ok(personHolds(9));
// The agent's tools take the tab: the person's debugger lets go first, and the agent's attach goes through.
assert.ok(!(await command('chrome.debugger.attach', [{ tabId: 9 }, '1.3'])).error);
assert.ok(!personHolds(9));
assert.ok(relay.attachedTabs.has(9));
// Chrome took it from the agent on its own: the person's debugger is forgotten.
await sendAsPerson(10, 'Input.dispatchKeyEvent', { type: 'keyUp' }).catch(() => {});
tabs.set(10, { id: 10, windowId: 3, url: 'https://example.com/', active: false });
await sendAsPerson(10, 'Input.dispatchKeyEvent', { type: 'keyUp' });
assert.ok(personHolds(10));
attached.delete(10);
events.debuggerDetach.fire({ tabId: 10 }, 'target_closed');
assert.ok(!personHolds(10));
tabs.delete(8);
tabs.delete(9);
tabs.delete(10);
attached.delete(8);
attached.delete(9);
relay.attachedTabs.delete(8);
relay.attachedTabs.delete(9);

// ---- a closed tab ends the connection, as ever -------------------------------------------------------------
assert.ok(!(await command('chrome.debugger.attach', [{ tabId: 7 }, '1.3'])).error);
tabs.delete(7);
attached.delete(7);
events.debuggerDetach.fire({ tabId: 7 }, 'target_closed');
await settle(50);
assert.equal(heals.at(-1).outcome, 'closed');
assert.equal(ws.closed, true);

process.stdout.write('ok\n');
process.exit(0);
