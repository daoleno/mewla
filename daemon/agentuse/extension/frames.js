// Asked by Mewla's extension, when Chrome took an agent's page from it because
// a frame of another extension started loading there (a password manager's
// inline menu, kept in a closed shadow root): takes the frames of other
// extensions out of this frame, as Chrome gives the page back only once none
// is left (relay.js, heal). It does nothing on its own, in the person's pages
// or anywhere else.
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
