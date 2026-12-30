// Asked by Mewla's extension, when Chrome took an agent's page from it because
// a frame of another extension started loading there (a password manager's
// inline menu, kept in a closed shadow root): takes the frames of other
// extensions out of this frame, as Chrome gives the page back only once none
// is left (relay.js, heal).
chrome.runtime.onMessage.addListener((message, sender, reply) => {
  if (message?.type !== 'mewla-drop-foreign-frames' || sender.id !== chrome.runtime.id)
    return;
  // Only a frame that took some out answers: the first answer is what the extension hears.
  const dropped = dropForeignFrames();
  if (dropped)
    reply(dropped);
});

function dropForeignFrames() {
  const own = `chrome-extension://${chrome.runtime.id}/`;
  let dropped = 0;
  const visit = root => {
    for (const element of root.querySelectorAll('*')) {
      if (/^(IFRAME|FRAME|EMBED|OBJECT)$/.test(element.tagName)) {
        const src = String(element.src || element.data || '');
        if (src.startsWith('chrome-extension://') && !src.startsWith(own)) {
          element.remove();
          dropped++;
          continue;
        }
      }
      const shadow = chrome.dom.openOrClosedShadowRoot(element);
      if (shadow)
        visit(shadow);
    }
  };
  visit(document);
  return dropped;
}

// A press on a field that opens Chrome's own picker, in a page the extension draws larger than its own pixels for
// the person's phone (relay.js, layOut): Chrome would open the picker small and out of place, so the extension
// zooms the page first, which looks the same, and presses there again. Any other page, the person's own among
// them, is left alone.
if (window === top)
  addEventListener('mousedown', event => {
    const field = event.composedPath()[0]?.closest?.('select, input');
    if (!event.isTrusted || event.button !== 0 || !field || field.disabled || devicePixelRatio !== 1 || outerWidth < innerWidth * 1.2)
      return;
    const list = field.tagName === 'SELECT' && !field.multiple && field.size <= 1;
    if (!list && !(field.tagName === 'INPUT' && /^(date|time|datetime-local|month|week|color)$/.test(field.type)))
      return;
    event.preventDefault();
    chrome.runtime.sendMessage({ type: 'mewla-picker', x: event.clientX, y: event.clientY }).catch(() => {});
  }, true);
