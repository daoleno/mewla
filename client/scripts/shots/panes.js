// The desktop window's pane toggles (client/DESIGN.md "The wide layout" 14), with --entry ui/fixture/PreviewScreenApp.tsx:
// a 1512 x 860 window, a file open beside Brain's thread and an agent's screen below it. The four combinations, the
// keys, a 1280 window whose hidden pane makes room for the split, dark, the keyboard focus, and a narrow window where
// the pane goes by itself. Each frame is the viewport only; scripts/shots/panes-sheet.py composes them.
const W = 1512, H = 860;
await app.setViewport(W, H);
await app.waitFor("text:CUTS.md", { timeout: 20000 });
await app.press("text:CUTS.md");
await app.waitFor("id:beside-pane >> id:file-markdown", { timeout: 10000 });
await app.wait(900);
await snap("1-both-shown");
await app.press("id:pane-toggle-left");
await app.wait(500);
await snap("2-left-hidden");
await app.press("id:pane-toggle-right");
await app.wait(500);
await snap("3-both-hidden");
await app.press("id:pane-toggle-left");
await app.wait(500);
await snap("4-right-hidden");
// The keys: Ctrl+Shift+\ brings the right column back as it was (the file, the screen below it).
await app.keyboard.press("mod+shift+\\");
await app.wait(500);
await snap("5-keys-right-back");
// A 1280 window: with the left pane, the preview covers the thread; the pane hidden (Ctrl+\), the split has room.
await app.setViewport(1280, 800);
await app.wait(700);
await snap("6-1280-pane");
await app.keyboard.press("mod+\\");
await app.wait(700);
await snap("7-1280-hidden-split");
// Dark, both hidden.
await app.setViewport(W, H);
await app.keyboard.press("mod+shift+\\");
await app.setColorScheme("dark");
await app.wait(700);
await snap("8-dark-both-hidden");
await app.keyboard.press("mod+\\");
await app.keyboard.press("mod+shift+\\");
await app.wait(700);
await snap("9-dark-both-shown");
await app.setColorScheme("light");
// The keyboard: a press hides the pane; Shift+Tab gives the toggle the focus (its ring); Enter brings the pane back and
// the focus moves with the toggle to the pane's header; Space hides it again, the focus still on the toggle.
await app.press("id:pane-toggle-left");
await app.keyboard.press("tab");
await app.keyboard.press("shift+tab");
await app.wait(400);
await app.keyboard.press("enter");
await app.wait(500);
await snap("10-focus-ring");
await app.keyboard.press("space");
await app.wait(500);
await snap("10b-focus-kept");
// A narrow window: the pane goes by itself, no toggles; widened, the panes are as the person left them.
await app.press("id:pane-toggle-left");
await app.setViewport(700, 900);
await app.wait(700);
await snap("11-narrow");
await app.setViewport(W, H);
await app.wait(700);
await snap("12-widened-again");
// Big windows (the web's page scale above 1440): the toggles stay at the window's edges.
await app.setViewport(1920, 1080);
await app.wait(700);
await snap("13-1920");
await app.keyboard.press("mod+\\");
await app.keyboard.press("mod+shift+\\");
await app.setViewport(2560, 1440);
await app.wait(700);
await snap("14-2560-both-hidden");
