// Remote screen viewer: the computer's screen as pushed video (video.js),
// touch control (core/screen/touchControl: one model, no modes), local zoom
// and key injection. The host owns the authenticated WebSocket and relays the
// WebRTC signalling both ways; the picture and the input go peer to peer.
// generate.mjs bundles it (with noVNC's keyboard module, for a real keyboard's keys) for
// the native WebView and for web; app code imports only the output.
import Keyboard from "@novnc/novnc/core/input/keyboard.js";
import { TOUCH, TouchControl } from "../../../../core/screen/touchControl";
import { switchesComputer } from "../../../../core/computer/quickSwitch";
import { appleKeyboard, composes, KEYSYM, RemoteKeys } from "../../../../core/screen/remoteKeys";
import { CLIPBOARD_MAX } from "../../../../core/screen/clipboardWire";
import { createVideoPicture } from "./video.js";

const XK = {
  BackSpace: 0xff08, Tab: 0xff09, Return: 0xff0d, Escape: 0xff1b, Delete: 0xffff,
  Home: 0xff50, Left: 0xff51, Up: 0xff52, Right: 0xff53, Down: 0xff54,
  PageUp: 0xff55, PageDown: 0xff56, End: 0xff57,
  Shift: 0xffe1, Control: 0xffe3, Option: 0xffe9, Command: 0xffeb,
  F1: 0xffbe,
};

// A desktop mouse's wheel: one notch moves a Chrome page about this many remote pixels (measured).
const NOTCH_REMOTE = 120;
const MIN_NOTCH_LOCAL = 8;
// Room kept around the field the keyboard comes up for.
const KEYBOARD_MARGIN = 48;
// The page's word that a press landed in a text field comes this soon after the person's own tap, also over the relay.
const OWN_TAP_MS = 2_000;
const KNOB = TOUCH.KNOB_R * 2;
/** The agent's pointer: how long it glides to a place, and how long it stays with nothing to do. */
const AGENT_GLIDE_MS = 280;
const AGENT_REST_MS = 6000;

const STYLE = `
.mewla-screen{position:absolute;inset:0;overflow:hidden;-webkit-user-select:none;user-select:none;-webkit-touch-callout:none}
.mewla-screen video.picture{position:absolute;left:0;top:0;margin:0!important;transform-origin:0 0}
.mewla-screen video.picture{background:#000;object-fit:fill;pointer-events:none}
.mewla-screen canvas.still{position:absolute;left:0;top:0;transform-origin:0 0;pointer-events:none}
.mewla-screen .cover{position:absolute;inset:0;background:#000;z-index:1;pointer-events:none}
.mewla-screen .touch{position:absolute;inset:0;touch-action:none;z-index:2}
.mewla-screen .keys{all:unset;position:absolute;left:0;top:0;width:1px;height:1em;font-size:16px;opacity:0;overflow:hidden;white-space:pre;pointer-events:none;z-index:0}
.mewla-screen .cursor{position:absolute;left:0;top:0;width:18px;height:24px;display:none;pointer-events:none;z-index:3;margin:-1px 0 0 -1px;transform-origin:1px 1px}
.mewla-screen .agent{position:absolute;left:0;top:0;width:22px;height:29px;margin:-1px 0 0 -1px;transform-origin:1px 1px;pointer-events:none;z-index:2;opacity:0;filter:drop-shadow(0 1px 3px rgba(0,0,0,.3));transition:transform .28s cubic-bezier(.3,.7,.2,1),opacity .2s}
.mewla-screen .agent.on{opacity:1}
.mewla-screen .agent path{transition:transform .12s;transform-origin:1px 1px}
.mewla-screen .agent.press path{transform:scale(.8)}
@media (prefers-reduced-motion:reduce){.mewla-screen .agent{transition:opacity .2s}}
.mewla-screen .cursor.pressed path{fill:#3a3a3c}
.mewla-screen .knob{position:absolute;left:0;top:0;width:${KNOB}px;height:${KNOB}px;margin:-${KNOB / 2}px 0 0 -${KNOB / 2}px;border-radius:50%;box-sizing:border-box;display:none;pointer-events:none;z-index:3;transition:background-color .12s,border-color .12s,opacity .12s}
.mewla-screen .knob{border:1.5px solid rgba(255,255,255,.75);background:rgba(0,0,0,.12);box-shadow:0 0 0 1px rgba(0,0,0,.25);opacity:.55}
.mewla-screen .knob.aimed{border:2px solid rgba(0,0,0,.45);background:#fff;box-shadow:0 1px 6px rgba(0,0,0,.45);opacity:1}
.mewla-screen .ring{position:absolute;width:36px;height:36px;margin:-18px 0 0 -18px;border-radius:50%;border:2px solid rgba(255,255,255,.9);box-shadow:0 0 0 1px rgba(0,0,0,.35);pointer-events:none;z-index:3;animation:mewla-ring .32s ease-out forwards}
@keyframes mewla-ring{from{transform:scale(.5);opacity:1}to{transform:scale(1.15);opacity:0}}
.mewla-screen .zoom,.mewla-screen .paste{all:unset;position:absolute;right:12px;bottom:${TOUCH.EDGE_BOTTOM}px;width:40px;height:40px;border-radius:50%;background:rgba(28,28,30,.72);display:none;align-items:center;justify-content:center;z-index:4;box-shadow:0 0 0 1px rgba(255,255,255,.18)}
.mewla-screen .paste{bottom:${TOUCH.EDGE_BOTTOM + 52}px}
.mewla-screen .zoom:active,.mewla-screen .paste:active{background:rgba(60,60,64,.9)}
.mewla-screen .zoom .out{display:none}
.mewla-screen .zoom.in .out{display:block}
.mewla-screen .zoom.in .plus{display:none}
`;

const ZOOM_ICON = '<svg width="20" height="20" viewBox="0 0 20 20" fill="none" stroke="#fff" stroke-width="1.8" stroke-linecap="round"><circle cx="8.5" cy="8.5" r="5.5"/><path d="M12.6 12.6 17 17M6 8.5h5"/><path class="plus" d="M8.5 6v5"/></svg>';

const PASTE_ICON = '<svg width="20" height="20" viewBox="0 0 20 20" fill="none" stroke="#fff" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M7 4H5.5A1.5 1.5 0 0 0 4 5.5v10A1.5 1.5 0 0 0 5.5 17h9a1.5 1.5 0 0 0 1.5-1.5v-10A1.5 1.5 0 0 0 14.5 4H13"/><rect x="7" y="2.5" width="6" height="3.2" rx="1"/><path d="M10 8.5v5M7.8 11.5 10 13.7l2.200-2.200"/></svg>';

/**
 * Mounts a viewer into `container` and returns its host interface. `post`
 * receives viewer messages; `handle` takes host message batches.
 */
export function mountScreenViewer(container, post) {
  const doc = container.ownerDocument;
  if (!doc.getElementById("mewla-screen-style")) {
    const style = doc.createElement("style");
    style.id = "mewla-screen-style";
    style.textContent = STYLE;
    doc.head.appendChild(style);
  }
  const root = doc.createElement("div");
  root.className = "mewla-screen";
  const overlay = doc.createElement("div");
  overlay.className = "touch";
  root.appendChild(overlay);
  // Black over the picture until its first frame is shown (the video element is never hidden: WebKit
  // stops a muted autoplay it thinks nobody sees).
  const cover = doc.createElement("div");
  cover.className = "cover";
  root.appendChild(cover);
  // The computer's pointer, drawn here at finger speed, and its handle.
  root.insertAdjacentHTML("beforeend", '<svg class="cursor" viewBox="0 0 18 24"><path d="M1 1v19l5-5 3.5 7 3-1.5L9 13.5h7z" fill="#000" stroke="#fff" stroke-width="1.5" stroke-linejoin="round"/></svg>');
  const cursorEl = root.lastChild;
  // The agent's own pointer, on a page whose picture has none (its browser is driven without the mouse).
  root.insertAdjacentHTML("beforeend", cursorEl.outerHTML.replace('"cursor"', '"agent"'));
  const agentEl = root.lastChild;
  const knobEl = doc.createElement("div");
  knobEl.className = "knob";
  root.appendChild(knobEl);
  // One hand's zoom on a whole desktop: in around the pointer, and back.
  const zoomEl = doc.createElement("button");
  zoomEl.className = "zoom";
  zoomEl.setAttribute("aria-label", "Zoom");
  zoomEl.innerHTML = ZOOM_ICON;
  root.appendChild(zoomEl);
  // The device's clipboard into the computer, for a hand with no keyboard: shown once a finger has touched the picture.
  const pasteEl = doc.createElement("button");
  pasteEl.className = "paste";
  pasteEl.setAttribute("aria-label", "Paste");
  pasteEl.innerHTML = PASTE_ICON;
  root.appendChild(pasteEl);
  // What has the keyboard while the person uses the picture: a field, not the picture, because a browser gives only a
  // field its input methods and (in every engine) its pastes. It lives as long as the view, so a new connection keeps
  // the keys. `inputmode=none`: a phone's own keyboard stays down (the app's keyboard button brings that one up).
  const keysEl = doc.createElement("textarea");
  keysEl.className = "keys";
  keysEl.setAttribute("aria-label", "Keyboard for the remote screen");
  for (const [name, value] of [["inputmode", "none"], ["autocapitalize", "off"], ["autocomplete", "off"], ["autocorrect", "off"], ["spellcheck", "false"]]) keysEl.setAttribute(name, value);
  // Android's keyboard shows itself, over half the picture, at the first key of a hardware keyboard in a field it can
  // write to. One it can't still hears every key; a paste then comes from the app (askPaste).
  keysEl.readOnly = /Android/.test(navigator.userAgent || "");
  root.appendChild(keysEl);
  container.appendChild(root);

  // The picture: pushed video (WebRTC) in a <video> element.
  let video = null;
  let picture = null;
  // A picture has been shown since the stream began.
  let shown = false;
  // The last picture, kept still while the view is paused (the app away) and while its next connection comes up:
  // coming back shows it at once instead of black, until the new stream's first frame takes its place.
  let still = null;
  let fbW = 0;
  let fbH = 0;
  const control = new TouchControl({ handle: true });
  const view = control.view;
  // The computer's video carries its own cursor: the arrow is not drawn twice (the handle still is). The offer says
  // so; an older computer's does not, and then a Mac's video has the cursor and the others' do not.
  let offeredCursor = undefined;
  let macComputer = false;
  const cursorInPicture = () => (offeredCursor === undefined ? macComputer : offeredCursor);
  let buttons = 0;
  const stats = { bytes: 0, updates: 0, since: performance.now() };
  let pendingInput = 0;
  const latencies = [];

  let idle = false;
  let presented = 0;
  let parkedThrough = null;
  let currentAttempt = 0;
  function live() {
    return !!video && !idle;
  }

  function sendPointer(x, y, mask) {
    const px = Math.max(0, Math.min(fbW - 1, Math.round(x)));
    const py = Math.max(0, Math.min(fbH - 1, Math.round(y)));
    if (mask) keys.settle(); // a click is with the modifiers held
    if (video) video.sendPointer(px, py, mask);
  }

  // A key press and release (down undefined), or one of them.
  function sendKey(keysym, code, down) {
    if (!video) return;
    if (down === undefined) {
      video.key(keysym, true);
      video.key(keysym, false);
    } else video.key(keysym, down);
  }

  function markInput() {
    if (!pendingInput) pendingInput = performance.now();
  }

  // ---- view and pointer ------------------------------------------------------

  function applyView() {
    const transform = `translate(${view.tx}px, ${view.ty}px) scale(${view.s})`;
    if (picture) picture.style.transform = transform;
    if (still) still.style.transform = transform;
    drawPointer();
    drawAgent(false);
    drawZoom();
  }

  function drawPointer() {
    const p = control.pointer;
    const on = fbW && p.shown && control.visible();
    const tip = control.toLocal(p);
    cursorEl.style.display = on && !cursorInPicture() ? "block" : "none";
    if (on) {
      cursorEl.style.transform = `translate(${tip.x}px, ${tip.y}px)${p.pressed ? " scale(.86)" : ""}`;
      cursorEl.classList.toggle("pressed", p.pressed);
    }
    const knob = on ? control.handlePlace() : null;
    knobEl.style.display = knob ? "block" : "none";
    if (knob) {
      knobEl.style.transform = `translate(${knob.x}px, ${knob.y}px)`;
      knobEl.classList.toggle("aimed", p.aimed);
    }
  }

  /** Where the agent's pointer is, in the picture; null: not shown. */
  let agentAt = null;
  let agentTimers = [];

  function drawAgent(glide) {
    if (!agentAt || !fbW) return agentEl.classList.remove("on");
    const at = control.toLocal({ x: agentAt.x * fbW, y: agentAt.y * fbH });
    if (!glide) agentEl.style.transition = "opacity .2s";
    agentEl.style.transform = `translate(${at.x}px, ${at.y}px)`;
    if (!glide) {
      void agentEl.getBoundingClientRect(); // it is there, not on its way there
      agentEl.style.transition = "";
    }
    agentEl.classList.add("on");
    return at;
  }

  /** The agent's pointer glides to where it acts, presses once it is there, and goes when nothing follows. */
  function agentPointed(point) {
    const shown = !!agentAt;
    agentAt = { x: point.x, y: point.y };
    agentTimers.forEach(clearTimeout);
    agentTimers = [setTimeout(() => { agentAt = null; drawAgent(); }, AGENT_REST_MS)];
    drawAgent(shown);
    if (point.act !== "press") return;
    agentTimers.push(setTimeout(() => {
      agentEl.classList.add("press");
      if (agentAt && fbW) ring(control.toLocal({ x: agentAt.x * fbW, y: agentAt.y * fbH }));
    }, shown ? AGENT_GLIDE_MS : 0), setTimeout(() => agentEl.classList.remove("press"), AGENT_GLIDE_MS + 160));
  }

  function drawZoom() {
    zoomEl.style.display = fbW && control.handle ? "flex" : "none";
    zoomEl.classList.toggle("in", !control.fitted());
    pasteEl.style.display = fbW && control.handle && touched && !typing ? "flex" : "none";
  }

  let lastZoomReport = 0;
  function reportZoom() {
    const zoom = view.fit ? view.s / view.fit : 1;
    if (Math.abs(zoom - lastZoomReport) < 0.01) return;
    lastZoomReport = zoom;
    post({ type: "zoom", zoom });
  }

  function fitView() {
    run(control.fitView());
    reportZoom();
  }

  function local(clientX, clientY) {
    const r = root.getBoundingClientRect();
    return { x: clientX - r.left, y: clientY - r.top };
  }

  function toRemote(clientX, clientY) {
    return control.toRemote(local(clientX, clientY));
  }

  // ---- pointer output ------------------------------------------------------

  let moveQueued = null;
  function queueMove(x, y) {
    const first = moveQueued === null;
    moveQueued = { x, y };
    if (!first) return;
    requestAnimationFrame(() => {
      if (!moveQueued) return;
      sendPointer(moveQueued.x, moveQueued.y, buttons);
      moveQueued = null;
    });
  }

  function flushMove() {
    if (moveQueued) sendPointer(moveQueued.x, moveQueued.y, buttons);
    moveQueued = null;
  }

  function click(x, y, button) {
    flushMove();
    sendPointer(x, y, buttons);
    markInput();
    if (button === "left") {
      sendPointer(x, y, buttons | 1);
      sendPointer(x, y, buttons);
      return;
    }
    // Menus that open on press close again on an instant release (Qt does),
    // so a right click holds the button briefly like a real one.
    sendPointer(x, y, buttons | 4);
    setTimeout(() => sendPointer(x, y, buttons), 90);
  }

  function setButton(x, y, down) {
    flushMove();
    buttons = down ? 1 : 0;
    sendPointer(x, y, buttons);
    markInput();
  }

  // RFB wheel: buttons 8/16 vertical and 32/64 horizontal, one press per notch.
  function wheel(x, y, dx, dy) {
    flushMove();
    const send = (mask, count) => {
      for (let i = 0; i < Math.min(count, 12); i++) {
        sendPointer(x, y, buttons | mask);
        sendPointer(x, y, buttons);
      }
    };
    if (dy) send(dy > 0 ? 16 : 8, Math.abs(dy));
    if (dx) send(dx > 0 ? 64 : 32, Math.abs(dx));
    markInput();
  }

  // What the touch control decided, done.
  function run(actions) {
    let viewChanged = false;
    let pointerChanged = false;
    for (const a of actions) {
      switch (a.type) {
        case "move": queueMove(a.x, a.y); break;
        case "button": setButton(a.x, a.y, a.down); break;
        case "click": click(a.x, a.y, a.button); break;
        case "wheel": wheel(a.x, a.y, a.dx, a.dy); break;
        case "scroll":
          flushMove();
          keys.settle();
          if (video) video.scroll(Math.round(a.x), Math.round(a.y), a.dx, a.dy);
          markInput();
          break;
        case "view": viewChanged = true; break;
        case "pointer": pointerChanged = true; break;
        case "ring": ring(a); break;
        case "haptic": post({ type: "haptic" }); break;
      }
    }
    if (viewChanged) applyView();
    else if (pointerChanged) drawPointer();
    schedule();
  }

  // The control's timers (a hold, a flick's frames).
  let timer = 0;
  function schedule() {
    clearTimeout(timer);
    const at = control.deadline();
    if (at === null) return;
    timer = setTimeout(() => {
      timer = 0;
      run(control.tick(performance.now()));
    }, Math.max(0, at - performance.now()));
  }

  // Where a tap landed, for a moment.
  function ring(point) {
    const el = doc.createElement("div");
    el.className = "ring";
    el.style.left = `${point.x}px`;
    el.style.top = `${point.y}px`;
    root.appendChild(el);
    setTimeout(() => el.remove(), 360);
  }

  zoomEl.addEventListener("pointerdown", (e) => e.stopPropagation());
  zoomEl.addEventListener("click", (e) => {
    e.stopPropagation();
    takeKeys();
    run(control.zoomButton());
    reportZoom();
  });

  // ---- touch and mouse ------------------------------------------------------

  pasteEl.addEventListener("pointerdown", (e) => e.stopPropagation());
  pasteEl.addEventListener("click", (e) => {
    e.stopPropagation();
    takeKeys();
    if (live()) askPaste("button");
  });

  // Desktop browsers with a real mouse get direct mouse semantics.
  function mouseEvent(e, phase) {
    const r = toRemote(e.clientX, e.clientY);
    const bit = e.button === 2 ? 4 : e.button === 1 ? 2 : 1;
    if (phase === "down") buttons |= bit;
    if (phase === "up") buttons &= ~bit;
    if (phase === "move") queueMove(r.x, r.y);
    else {
      flushMove();
      sendPointer(r.x, r.y, buttons);
      markInput();
    }
  }

  overlay.addEventListener("pointerdown", (e) => {
    e.preventDefault();
    if (!live()) return;
    try { overlay.setPointerCapture(e.pointerId); } catch {}
    const l = local(e.clientX, e.clientY);
    takeKeys(l);
    if (e.pointerType === "mouse") {
      // A right click may be for the remote's own Paste: it finds what the person copied here.
      if (e.button === 2 && video.clipboards) post({ type: "paste", why: "menu" });
      return mouseEvent(e, "down");
    }
    if (!touched) {
      touched = true;
      drawZoom();
    }
    // Each event's own stamp (as its moves have), never the time its handler ran: a busy page runs late.
    run(control.down(e.pointerId, l.x, l.y, e.timeStamp || performance.now()));
  });
  overlay.addEventListener("pointermove", (e) => {
    if (!live()) return;
    if (e.pointerType === "mouse") return mouseEvent(e, "move");
    // Every sample the touch screen took, not one per frame: the handle's speed is measured from them.
    const samples = e.getCoalescedEvents ? e.getCoalescedEvents() : [];
    for (const s of samples.length ? samples : [e]) {
      const l = local(s.clientX, s.clientY);
      run(control.move(e.pointerId, l.x, l.y, s.timeStamp || performance.now()));
    }
  });
  overlay.addEventListener("pointerup", (e) => {
    if (!live()) return;
    if (e.pointerType === "mouse") return mouseEvent(e, "up");
    const l = local(e.clientX, e.clientY);
    run(control.up(e.pointerId, l.x, l.y, e.timeStamp || performance.now()));
    reportZoom();
  });
  overlay.addEventListener("pointercancel", (e) => {
    if (!live()) return;
    if (e.pointerType === "mouse") return mouseEvent(e, "up");
    run(control.cancel(e.pointerId, e.timeStamp || performance.now()));
  });
  overlay.addEventListener("contextmenu", (e) => e.preventDefault());
  // A desktop mouse's wheel and trackpad: notches, as a wheel turns.
  let wheelRest = { x: 0, y: 0 };
  overlay.addEventListener("wheel", (e) => {
    e.preventDefault();
    if (!live()) return;
    if (e.ctrlKey) {
      const l = local(e.clientX, e.clientY);
      control.zoomAt(view.s * Math.exp(-e.deltaY / 200), l);
      applyView();
      reportZoom();
      return;
    }
    const r = toRemote(e.clientX, e.clientY);
    // A notch of the wheel (about 100 px, or 3 lines) is a notch on the screen.
    const unit = e.deltaMode === 1 ? 33 : 1;
    const step = Math.max(MIN_NOTCH_LOCAL, NOTCH_REMOTE * view.s);
    const notch = step / 100;
    wheelRest.x += e.deltaX * unit * notch;
    wheelRest.y += e.deltaY * unit * notch;
    const nx = Math.trunc(wheelRest.x / step);
    const ny = Math.trunc(wheelRest.y / step);
    wheelRest.x -= nx * step;
    wheelRest.y -= ny * step;
    if (nx || ny) wheel(r.x, r.y, nx, ny);
  }, { passive: false });

// ---- keys ----------------------------------------------------------------

  // A click or a tap gives the picture the keyboard, on every device: whatever keyboard it has then uses the computer
  // directly. noVNC reads the keys, RemoteKeys says what each is on the computer, and the browser keeps what only it
  // can do: an input method's composition and the paste.
  const apple = appleKeyboard(navigator.platform || "");
  const keys = new RemoteKeys((keysym, down) => sendKey(keysym, null, down), apple);
  const keyboard = new Keyboard(keysEl);
  // The key event noVNC is reading, for the modifiers it says are held.
  let reading = null;
  keyboard.onkeyevent = (keysym, code, down) => {
    keys.key(keysym || 0, code, down, down && reading ? reading : undefined);
    if (down) markInput();
  };
  keyboard.grab();
  // The app's own keyboard field has the keys (a phone's keyboard is up): a tap leaves them there.
  let typing = false;
  // A finger has touched the picture (it may have no keyboard to paste with).
  let touched = false;

  // `at`: where the person clicked, so an input method shows its candidates there.
  function takeKeys(at) {
    if (typing) return;
    if (at) {
      keysEl.style.left = `${Math.max(0, Math.min(root.clientWidth - 2, at.x))}px`;
      keysEl.style.top = `${Math.max(0, Math.min(root.clientHeight - 20, at.y))}px`;
    }
    if (doc.activeElement !== keysEl) keysEl.focus({ preventScroll: true });
  }

  keysEl.addEventListener("focus", () => post({ type: "keys", on: true }));
  keysEl.addEventListener("blur", () => post({ type: "keys", on: false }));

  // Nothing stays pressed on the computer.
  function releaseKeys() {
    keyboard.ungrab();
    keyboard.grab();
    keys.release();
    composing = false;
    keysEl.value = "";
    if (heldPaste) clearTimeout(heldPaste.timer);
    heldPaste = null;
  }
  globalThis.addEventListener("blur", releaseKeys);

  // Shortcuts that are the Mac's own, for its windows and apps: ⌘Q, ⌘H, ⌘M, ⌘`. (⌘Tab and ⌘Space never get here.)
  const macsOwn = (e) => apple && e.metaKey && !e.ctrlKey && !e.altKey && ["KeyQ", "KeyH", "KeyM", "Backquote"].includes(e.code);

  // The app's keys to the person's other computers (`others`): the app's, not the remote's, and what is held for them
  // is let go there (its release may never come here).
  let others = false;

  root.addEventListener("keydown", (e) => {
    reading = e;
    if (e.target !== keysEl) return;
    if (others && switchesComputer(e, apple)) {
      releaseKeys();
      return e.stopPropagation();
    }
    if (!live() || composes(e) || macsOwn(e)) return e.stopPropagation(); // the browser's, not noVNC's
    flushTyped();
    if (!keys.pastes(e)) return;
    // The browser gives its clipboard to the paste its own key makes, so that goes on (no preventDefault) and the
    // computer gets the clipboard and then the key.
    e.stopPropagation();
    if (heldPaste) return e.preventDefault();
    heldPaste = { chord: { insert: e.code === "Insert", shift: e.shiftKey && !keys.inTerminal }, timer: setTimeout(() => askPaste("key"), 250) };
  }, true);
  root.addEventListener("keydown", () => { reading = null; });
  // The release of a held-back V is not for the computer (noVNC never saw its press, so passes none on).

  // Typed by an input method, or by anything else that writes text without keys (dictation, the emoji panel).
  let composing = false;
  function flushTyped() {
    const text = keysEl.value;
    if (!text || composing) return;
    keysEl.value = "";
    if (live()) keys.bare(() => typeText(text));
  }
  keysEl.addEventListener("compositionstart", () => { composing = true; });
  keysEl.addEventListener("compositionend", () => {
    composing = false;
    setTimeout(flushTyped, 0); // WebKit writes the text before this event, others after
  });
  keysEl.addEventListener("input", (e) => { if (!e.isComposing) flushTyped(); });

  // ---- clipboard -----------------------------------------------------------

  // A paste under way: the keys that asked for it, until what to paste is known.
  let heldPaste = null;
  // The clipboard both sides have, as far as this view knows.
  let shared = null;

  // The app reads the device's clipboard: for the button, and where the browser gave the paste key nothing.
  function askPaste(why) {
    if (heldPaste) clearTimeout(heldPaste.timer);
    const chord = heldPaste ? heldPaste.chord : { insert: true, shift: true };
    heldPaste = { chord, why, timer: setTimeout(() => finishPaste(null), 3000) };
    post({ type: "paste", why });
  }

  // `content`: { text }, { png } or null (nothing here to paste: the computer's own clipboard, as its key does).
  function finishPaste(content) {
    const held = heldPaste;
    heldPaste = null;
    if (held) clearTimeout(held.timer);
    if (!live() || (!content && held && held.why === "button")) return;
    if (content && !give(content)) {
      // No clipboard to give it to: text is typed; a picture can't be.
      if (content.text) keys.bare(() => typeText(content.text));
      return;
    }
    pressPaste(held ? held.chord : { insert: true, shift: true });
    markInput();
  }

  function give(content) {
    if (!video.clipboard(content)) return false;
    shared = content.text || null;
    return true;
  }

  // The computer's own paste key, whatever is held here by now: Shift+Insert pastes in a terminal too.
  function pressPaste({ insert, shift }) {
    const mods = macComputer ? [KEYSYM.Command, ...(shift && !insert ? [KEYSYM.Shift] : [])] : insert ? [KEYSYM.Shift] : [KEYSYM.Control, ...(shift ? [KEYSYM.Shift] : [])];
    const key = insert && !macComputer ? KEYSYM.Insert : 0x76;
    keys.bare(() => {
      for (const k of mods) sendKey(k, null, true);
      sendKey(key, null);
      for (const k of mods.reverse()) sendKey(k, null, false);
    });
  }

  root.addEventListener("paste", (e) => {
    e.preventDefault();
    if (!live()) return;
    const data = e.clipboardData;
    const text = data ? data.getData("text/plain") : "";
    if (text) return finishPaste({ text });
    const picture = data ? [...data.files].find((file) => file.type.startsWith("image/")) : null;
    if (picture) return void pastePicture(picture);
    // An empty paste the key made: the app may see more of the clipboard than the page does.
    if (heldPaste) askPaste("key");
  });

  async function pastePicture(blob) {
    if (heldPaste) clearTimeout(heldPaste.timer);
    const png = await asPNG(blob).catch(() => null);
    if (!png || png.length > CLIPBOARD_MAX) {
      heldPaste = null;
      return post({ type: "pasteFailed" });
    }
    finishPaste({ png });
  }

  async function asPNG(blob) {
    if (blob.type !== "image/png") {
      const bitmap = await createImageBitmap(blob);
      const canvas = doc.createElement("canvas");
      canvas.width = bitmap.width;
      canvas.height = bitmap.height;
      canvas.getContext("2d").drawImage(bitmap, 0, 0);
      blob = await new Promise((done) => canvas.toBlob(done, "image/png"));
    }
    return new Uint8Array(await blob.arrayBuffer());
  }

  // What the app read: `why` as it was asked. For a right click it only becomes the computer's clipboard.
  async function fromApp({ why, text, image }) {
    if (!live()) return;
    if (why === "menu") {
      if (text && text !== shared) give({ text });
      return;
    }
    if (text) return finishPaste({ text });
    if (!image) return finishPaste(null);
    const [, type, base64] = /^data:([^;,]+);base64,(.*)$/s.exec(image) || [];
    if (!base64) return finishPaste(null);
    await pastePicture(new Blob([Uint8Array.from(atob(base64), (c) => c.charCodeAt(0))], { type }));
  }

  // The person copied something on the computer: it is theirs here too.
  function copied(content) {
    shared = content.text || null;
    if (content.text) return post({ type: "clipboard", text: content.text });
    const reader = new FileReader();
    reader.onload = () => post({ type: "clipboard", image: String(reader.result) });
    reader.readAsDataURL(new Blob([content.png], { type: "image/png" }));
  }

  // Full size, with the browser's own shortcuts (Ctrl+W, Ctrl+T) handed to the
  // remote where the browser allows it.
  function fullSize() {
    if (!root.requestFullscreen) return;
    root.requestFullscreen().then(() => {
      if (navigator.keyboard && navigator.keyboard.lock) navigator.keyboard.lock().catch(() => {});
    }, () => {});
  }
  doc.addEventListener("fullscreenchange", () => {
    if (!doc.fullscreenElement && navigator.keyboard && navigator.keyboard.unlock) navigator.keyboard.unlock();
  });

  function keysymFor(ch) {
    if (ch === "\n" || ch === "\r") return XK.Return;
    if (ch === "\t") return XK.Tab;
    const cp = ch.codePointAt(0);
    if (cp >= 0x20 && cp <= 0x7e) return cp;
    if (cp >= 0xa0 && cp <= 0xff) return cp;
    return 0x01000000 | cp;
  }

  function keysymNamed(name) {
    if (/^F([1-9]|1[0-2])$/.test(name)) return XK.F1 + Number(name.slice(1)) - 1;
    return XK[name] || 0;
  }

  function withModifiers(mods, action) {
    const held = (mods || []).map(keysymNamed).filter(Boolean);
    for (const k of held) sendKey(k, null, true);
    action();
    for (const k of held.reverse()) sendKey(k, null, false);
    markInput();
  }

  function typeText(text, mods) {
    for (const ch of text) {
      const keysym = keysymFor(ch);
      withModifiers(mods, () => sendKey(keysym, null));
    }
  }

  // ---- stats ---------------------------------------------------------------

  function remember(list, ms) {
    list.push(ms);
    if (list.length > 20) list.shift();
  }

  function median(list) {
    if (!list.length) return null;
    const sorted = [...list].sort((a, b) => a - b);
    return sorted[Math.floor(sorted.length / 2)];
  }

  // Called when a picture has been shown, to time input → picture.
  function onDrawn() {
    if (pendingInput) {
      const ms = performance.now() - pendingInput;
      pendingInput = 0;
      if (ms < 5000) {
        latencies.push(ms);
        if (latencies.length > 20) latencies.shift();
      }
    }
  }

  const statsTimer = setInterval(async () => {
    if (!live()) return;
    stats.bytes += await video.received();
    if (!live()) return;
    const now = performance.now();
    const seconds = (now - stats.since) / 1000;
    post({
      type: "stats",
      fps: stats.updates / seconds,
      kbps: (stats.bytes * 8) / 1000 / seconds,
      inputMs: median(latencies),
      width: fbW,
      height: fbH,
      freezes: video.quality.freezes,
      freezeMs: video.quality.freezeMs,
      dropped: video.quality.dropped,
      pair: video.quality.pair,
    });
    stats.updates = 0;
    stats.bytes = 0;
    stats.since = now;
    // An input that drew nothing (such as a click on empty desktop) must not
    // be paired with an unrelated later update.
    if (pendingInput && now - pendingInput > 3000) pendingInput = 0;
  }, 1000);

    // ---- lifecycle -----------------------------------------------------------

  function pictureSized(width, height) {
    // The same size (a stream again, over the picture kept still): the new video takes the view as it is.
    if (width === fbW && height === fbH) return applyView();
    fbW = width;
    fbH = height;
    // A new picture (a window laid out for the phone, or put back): nothing aimed at the old one counts.
    beforeKeyboard = null;
    tapped = false;
    control.viewport(root.clientWidth, root.clientHeight);
    run(control.picture(width, height));
    reportZoom();
  }

  // Pushed video: the computer offers, this page answers through the host.
  function startVideo(attempt) {
    const ticket = opening;
    currentAttempt = attempt;
    parkedThrough = null;
    presented = 0;
    keys.terminal = false; // until this connection says otherwise
    video = createVideoPicture(doc, {
      standby: idle,
      signal: (signal) => post({ type: "signal", signal }),
      // What the computer's offer says it can do: scroll by pixels, and whether its video carries its cursor.
      offered: (features) => {
        if (ticket !== opening) return;
        control.fineScroll = !!features.fineScroll;
        offeredCursor = typeof features.cursor === "boolean" ? features.cursor : undefined;
        drawPointer();
      },
      resized: (width, height) => {
        if (ticket !== opening) return;
        picture = video.element;
        pictureSized(width, height);
      },
      timing: (stage, ms) => {
        if (ticket === opening) post({ type: "timing", attempt, stage, ms });
      },
      // Only a presented picture can uncover the view. loadeddata can be earlier.
      frame: (metadata) => {
        if (ticket !== opening) return;
        if (metadata?.presentedFrames) presented = metadata.presentedFrames;
        if (idle) {
          if (parkedThrough !== null) post({ type: "parked", attempt, presented, through: parkedThrough });
          return;
        }
        stats.updates++;
        drawn = true;
        onDrawn();
        if (!shown && fbW) {
          shown = true;
          cover.style.display = "none";
          dropStill();
          post({
            type: "connected", attempt, width: fbW, height: fbH,
            decodeMs: metadata?.processingDuration != null ? metadata.processingDuration * 1000 : undefined,
            receiveMs: metadata?.receiveTime != null ? metadata.presentationTime - metadata.receiveTime : undefined,
          });
          picturesSoon();
        }
      },
      copied: (content) => {
        if (ticket === opening && !idle) copied(content);
      },
      terminal: (front) => {
        if (ticket === opening) keys.terminal = front;
      },
      failed: () => {
        if (ticket === opening) post({ type: "disconnected", clean: false });
      },
    });
    root.prepend(video.element);
  }

  // The video's picture now, drawn into a canvas in its place (same size and transform), over a new stream's video
  // until that one shows its first frame. False when there is none to keep.
  function holdPicture(element) {
    if (!shown || !fbW || !fbH || element.readyState < 2) return false;
    try {
      const canvas = doc.createElement("canvas");
      canvas.className = "still";
      canvas.width = fbW;
      canvas.height = fbH;
      canvas.style.width = `${fbW}px`;
      canvas.style.height = `${fbH}px`;
      canvas.style.transform = element.style.transform;
      const context = canvas.getContext("2d");
      context.drawImage(element, 0, 0, fbW, fbH);
      // A web view that cannot draw its video into a canvas leaves it empty: no still then (the wait shows over the
      // cover), never a black one passed off as the picture.
      if (!painted(context, fbW, fbH)) return false;
      dropStill();
      root.insertBefore(canvas, overlay);
      still = canvas;
      return true;
    } catch {
      return false;
    }
  }

  // Whether a 5x5 grid of the canvas has a pixel that is neither transparent nor black.
  function painted(context, width, height) {
    for (let i = 0; i < 5; i++) {
      for (let j = 0; j < 5; j++) {
        const d = context.getImageData(Math.floor(((i + 0.5) * width) / 5), Math.floor(((j + 0.5) * height) / 5), 1, 1).data;
        if (d[3] > 0 && d[0] + d[1] + d[2] > 24) return true;
      }
    }
    return false;
  }

  // What the view shows now, small, for the app to keep: the person comes back to this computer to this picture
  // (`others`). Only what is on screen, as it is placed, and only when something was drawn since the last one. Encoded off
  // the main thread (toBlob): the stream does not wait for it.
  const PICTURE_MS = 4000;
  const PICTURE_SIDE = 960;
  let drawn = false;
  let pictureTimer = 0;
  function tellPicture() {
    pictureTimer = 0;
    const element = picture;
    if (!others || !video || !element || !shown) return;
    pictureTimer = setTimeout(tellPicture, PICTURE_MS);
    if (!drawn || element.readyState < 2 || !root.clientWidth || !root.clientHeight) return;
    drawn = false;
    try {
      const scale = Math.min(globalThis.devicePixelRatio || 1, PICTURE_SIDE / Math.max(root.clientWidth, root.clientHeight));
      const canvas = doc.createElement("canvas");
      canvas.width = Math.round(root.clientWidth * scale);
      canvas.height = Math.round(root.clientHeight * scale);
      const context = canvas.getContext("2d");
      context.fillStyle = "#000";
      context.fillRect(0, 0, canvas.width, canvas.height);
      context.drawImage(element, view.tx * scale, view.ty * scale, fbW * view.s * scale, fbH * view.s * scale);
      if (!painted(context, canvas.width, canvas.height)) return;
      const ticket = opening;
      canvas.toBlob((blob) => {
        if (!blob) return;
        const reader = new FileReader();
        reader.onload = () => ticket === opening && post({ type: "picture", image: reader.result });
        reader.readAsDataURL(blob);
      }, "image/jpeg", 0.6);
    } catch {
      // A web view that cannot draw its video: the way back starts black, as it did.
    }
  }
  function picturesSoon() {
    if (others && !pictureTimer) pictureTimer = setTimeout(tellPicture, 400);
  }

  function dropStill() {
    if (!still) return;
    still.remove();
    still = null;
  }

  let opening = 0;
  function open(attempt, standby) {
    // A connection again: the picture there is stays until the new one shows.
    close(false, true);
    ++opening;
    idle = !!standby;
    startVideo(attempt);
  }

  function close(notify, hold) {
    opening++;
    releaseKeys();
    shared = null;
    const old = video;
    video = null;
    picture = null;
    buttons = 0;
    clearTimeout(timer);
    const kept = !!hold && ((old && holdPicture(old.element)) || still !== null);
    if (hold) post({ type: "still", on: kept });
    shown = false;
    if (!kept) {
      dropStill();
      cover.style.display = "";
      if (fbW || fbH) {
        fbW = fbH = 0;
        control.picture(0, 0);
      }
    }
    drawPointer();
    drawZoom();
    if (!old) return;
    old.close();
    if (notify) post({ type: "disconnected", clean: true });
  }

  function handle(message) {
    switch (message.type) {
      case "open": open(message.attempt, message.standby); break;
      case "reveal":
        idle = false;
        parkedThrough = null;
        video?.reveal();
        break;
      case "enableClipboard": video?.enableClipboard(); break;
      case "park":
        if (video && !idle) {
          releaseKeys();
          keysEl.blur();
          clearTimeout(timer);
          buttons = 0;
          idle = true;
          shown = false;
          tapped = false;
          cover.style.display = "";
          dropStill();
          parkedThrough = video.park();
          post({ type: "parked", attempt: currentAttempt, presented, through: parkedThrough });
        }
        break;
      case "close": close(false, !!message.hold); break;
      case "text": if (live()) typeText(message.text, message.mods); break;
      case "key": if (live()) withModifiers(message.mods, () => sendKey(keysymNamed(message.key), null)); break;
      case "signal": if (video) video.signal(message.signal); break;
      // The floating window is for watching: no pointer handle, no zoom button.
      case "controls":
        run(control.setHandle(!!message.on));
        drawZoom();
        break;
      case "agent": agentPointed(message); break;
      // The page's word on a press: it is the person's when their finger was just there, else the agent's.
      case "field": if (performance.now() - tappedAt < OWN_TAP_MS) post({ type: "field", on: message.on }); break;
      case "computer":
        macComputer = !!message.mac;
        keys.mac = macComputer;
        drawPointer();
        break;
      case "others":
        others = !!message.on;
        picturesSoon();
        break;
      case "align":
        control.align = message.align === "top" || message.align === "across" ? message.align : "center";
        if (control.fitted()) control.fitView();
        control.clamp();
        applyView();
        break;
      case "fullsize": fullSize(); break;
      // The app's keyboard field has the keys, or gave them back.
      case "typing":
        typing = !!message.on;
        drawZoom();
        break;
      // The person is back at the picture (a menu of its page closed, Reconnect): it has the keys again.
      case "keys":
        globalThis.focus();
        // WebKit moves the keyboard to this view only when an element is focused anew: the one that had it still counts
        // as focused here after the app took the keyboard.
        if (!typing && doc.activeElement === keysEl && !doc.hasFocus()) keysEl.blur();
        takeKeys();
        break;
      case "clipboard": void fromApp(message); break;
    }
  }

  // The view's size, for laying an agent's page out for it: on open and whenever it settles at a new size.
  let sizeTimer = 0;
  function reportSize() {
    clearTimeout(sizeTimer);
    sizeTimer = setTimeout(() => post({ type: "size", width: root.clientWidth, height: root.clientHeight, dpr: globalThis.devicePixelRatio || 1 }), 120);
  }
  reportSize();

  // A tap since the picture came: the keyboard keeps the point it clicked in sight.
  let tapped = false;
  let tappedAt = -Infinity;
  overlay.addEventListener("pointerup", () => { tapped = true; tappedAt = performance.now(); });
  let lastSize = { w: root.clientWidth, h: root.clientHeight };
  // The scale the view had before the keyboard came up, while it is up; null when it isn't.
  let beforeKeyboard = null;
  const resizeObserver = new ResizeObserver(() => {
    reportSize();
    const w = root.clientWidth;
    const h = root.clientHeight;
    const last = lastSize;
    lastSize = { w, h };
    if (!fbW) {
      control.viewport(w, h);
      return;
    }
    const wasFit = control.fitted();
    if (w === last.w && h < last.h) {
      // The keyboard came up: the picture keeps its size and the view moves so the field tapped last stays
      // in sight above it.
      if (beforeKeyboard === null) beforeKeyboard = { fit: wasFit, height: last.h };
      control.size(w, h);
      if (tapped) {
        const y = control.toLocal(control.pointer).y;
        if (y > h - KEYBOARD_MARGIN) view.ty -= y - (h - KEYBOARD_MARGIN);
        if (y < KEYBOARD_MARGIN) view.ty += KEYBOARD_MARGIN - y;
      }
      control.clamp();
      applyView();
      return;
    }
    if (w === last.w && h > last.h && beforeKeyboard) {
      const back = beforeKeyboard;
      control.size(w, h);
      if (h < back.height) {
        control.clamp();
        applyView();
        return;
      }
      beforeKeyboard = null;
      if (back.fit) return fitView();
      control.clamp();
      applyView();
      return;
    }
    beforeKeyboard = null;
    run(control.viewport(w, h));
    applyView();
  });
  resizeObserver.observe(root);

  return {
    handle(batch) { for (const message of batch) handle(message); },
    destroy() {
      close(false);
      clearInterval(statsTimer);
      clearTimeout(sizeTimer);
      clearTimeout(timer);
      resizeObserver.disconnect();
      globalThis.removeEventListener("blur", releaseKeys);
      container.removeChild(root);
    },
  };
}
