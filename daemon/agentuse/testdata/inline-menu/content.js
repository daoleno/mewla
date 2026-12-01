// A password manager's inline menu, as Bitwarden 2026.11 puts it into a page: when a field gets the focus, after a
// round trip to its background (~40 ms), two elements, a button and a list, each with a closed shadow root holding
// an iframe of the extension's own page, are added to <body> as popovers. A field focused again brings them back;
// typing in a field with the menu up does not; leaving the fields takes them away. After a form is sent, the next
// page shows a "save this login?" bar, also a frame of the extension's.
const hosts = [];
let field;

function frameHost(page, height) {
  const host = document.createElement('div');
  const shadow = host.attachShadow({ mode: 'closed' });
  const frame = document.createElement('iframe');
  frame.src = chrome.runtime.getURL(page);
  frame.style.cssText = `border:0;width:260px;height:${height}px;background:#fff`;
  shadow.appendChild(frame);
  host.setAttribute('popover', 'manual');
  host.style.cssText = 'position:fixed;margin:0;padding:0;border:0;box-shadow:0 2px 8px #0004';
  return host;
}

function open(el) {
  field = el;
  setTimeout(() => {
    if (document.activeElement !== field) return;
    if (!hosts.length) hosts.push(frameHost('menu.html', 32), frameHost('menu.html', 90));
    const r = field.getBoundingClientRect();
    hosts.forEach((host, i) => {
      if (!host.isConnected) { document.body.appendChild(host); host.showPopover(); }
      host.style.left = r.left + 'px';
      host.style.top = (r.bottom + 2 + i * 36) + 'px';
    });
  }, 40);
}

document.addEventListener('focusin', e => { if (e.target instanceof HTMLInputElement) open(e.target); }, true);
document.addEventListener('focusout', () => setTimeout(() => {
  if (!(document.activeElement instanceof HTMLInputElement)) hosts.forEach(host => host.remove());
}, 0), true);
document.addEventListener('submit', () => sessionStorage.setItem('inline-menu-sent', '1'), true);
if (sessionStorage.getItem('inline-menu-sent')) {
  sessionStorage.removeItem('inline-menu-sent');
  setTimeout(() => document.body.appendChild(frameHost('bar.html', 60)), 300);
}
