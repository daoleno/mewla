// The desktop window's pane toggles (client/DESIGN.md "The wide layout" 14), with --entry ui/fixture/PreviewScreenApp.tsx:
// a 1512 x 860 window and a file open beside Brain's thread. The agent's screen window is closed first (its ×), so
// every frame is what the person reads, not a screen waiting for its picture. Each frame is the viewport only.
//   l*: light, the four combinations, then both shown again: the file and the draft as they were.
//   d*: dark, the same four.
//   k*: the keyboard: the left toggle's ring, and Space showing and hiding the pane with the ring where it was.
//   w*: a 1280 window, one column (the preview over the thread) and, the pane hidden, two.
//   n*: a narrow window: the pane goes by itself; widened, the panes are as the person left them.
//   z*: 2560 (the web's page scale): the toggles on the same line, shown and hidden.
const W = 1512, H = 860;
const both = async (left, right) => {
  // Presses until the panes are as asked (the toggles say which they are by their accessible names).
  for (const [side, want] of [["left", left], ["right", right]]) {
    const name = app.accessibility(`id:pane-toggle-${side}`)?.name ?? "";
    if (name.startsWith(want ? "Show" : "Hide")) await app.press(`id:pane-toggle-${side}`);
  }
  await app.wait(400);
};
await app.setViewport(W, H);
await app.waitFor("text:CUTS.md", { timeout: 20000 });
await app.press("text:CUTS.md");
await app.waitFor("id:beside-pane >> id:file-markdown", { timeout: 10000 });
await app.waitFor("id:screen-float-hide", { timeout: 10000 });
await app.press("id:screen-float-hide");
await app.waitUntil(() => !app.shows("id:screen-float"));
await app.type("id:composer", "Keep the security part in the short one");
await app.wait(600);
await snap("l1-both-shown");
await both(false, true);
await snap("l2-left-hidden");
await both(false, false);
await snap("l3-both-hidden");
await both(true, false);
await snap("l4-right-hidden");
await both(true, true);
await snap("l5-both-again");
await app.setColorScheme("dark");
await app.wait(500);
await snap("d1-both-shown");
await both(false, true);
await snap("d2-left-hidden");
await both(false, false);
await snap("d3-both-hidden");
await both(true, false);
await snap("d4-right-hidden");
await both(true, true);
await app.setColorScheme("light");
await app.wait(300);
// Keyboard: a press hides the pane; Tab then Shift+Tab bring the focus back to its toggle (its ring); Space shows the
// pane and the ring stays where it was; Space hides it again.
await app.press("id:pane-toggle-left");
await app.keyboard.press("tab");
await app.keyboard.press("shift+tab");
await app.wait(300);
await snap("k1-ring-hidden");
await app.keyboard.press("space");
await app.wait(400);
await snap("k2-space-shown-ring-kept");
await app.keyboard.press("space");
await app.wait(400);
await snap("k3-space-hidden-ring-kept");
// 1280: with the pane, one column (the preview over the thread); hidden, the thread and the preview side by side.
await app.setViewport(1280, 800);
await both(true, true);
await app.wait(400);
await snap("w1-1280-one-column");
await both(false, true);
await snap("w2-1280-two-columns");
await both(true, true);
// Narrow: the pane leaves by itself, no toggles; widened, as the person left it.
await app.setViewport(W, H);
await both(false, true);
await app.setViewport(700, 900);
await app.wait(600);
await snap("n1-narrow-700");
await app.setViewport(W, H);
await app.wait(600);
await snap("n2-widened");
await both(true, true);
// 2560: the page's scale; the left toggle on one line shown and hidden.
await app.setViewport(2560, 1440);
await app.wait(600);
await snap("z1-2560-shown");
await both(false, true);
await snap("z2-2560-left-hidden");
