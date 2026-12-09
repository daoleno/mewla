// A file preview and an agent's Screen open together on the owner's Mac window (1512 x 860, the left pane at 280:
// a right pane of 1224), with --entry ui/fixture/PreviewScreenApp.tsx: Screen beside the thread, the preview opened
// with it (its table scrolled, the line above the screen moved), the preview alone, then a narrow (1280) and a wide
// (1728) window. Each frame is the viewport only.
const W = 1512, H = 860;
await app.setViewport(W, H);
await app.waitFor("id:screen-float", { timeout: 20000 });
await app.waitFor("id:screen-float-controls", { state: "gone", timeout: 10000 });
await app.wait(400);
await snap("1-screen");
// The Mac's default 1280 window: the strip at its least beside the thread, not over it.
await app.setViewport(1280, 800);
await app.wait(800);
await snap("1b-screen-1280");
await app.setViewport(W, H);
await app.wait(600);
await app.press("text:CUTS.md");
await app.waitFor("id:beside-pane >> id:file-markdown", { timeout: 10000 });
await app.wait(800);
await snap("2-preview-screen");
// The table's clipped column: its own scroll view goes sideways.
await app.scroll("text:Why", 400);
await app.wait(400);
await snap("2b-table-scrolled");
// The line above the screen, moved up: the screen taller, the preview shorter.
await app.drag("id:screen-handle-y", { x: 0, y: -160 });
await app.wait(500);
await snap("2c-line-moved");
await app.drag("id:screen-handle-y", { x: 0, y: 160 });
await app.setViewport(1280, 800);
await app.wait(800);
await snap("3-narrow-1280");
await app.setViewport(1728, 1080);
await app.wait(800);
await snap("4-wide-1728");
await app.setViewport(W, H);
await app.wait(600);
// Open, from the window below the preview: Screen's own page, then back.
await app.drag("id:screen-float-picture", { x: 0, y: 0 });
await app.waitFor("id:screen-float-controls");
await app.press("id:screen-float-open");
await app.waitFor("id:display-flaky", { timeout: 10000 });
await app.wait(600);
await snap("6-opened-screen");
await app.back();
await app.waitFor("id:screen-float", { timeout: 10000 });
await app.wait(600);
await app.drag("id:screen-float-picture", { x: 0, y: 0 });
await app.waitFor("id:screen-float-controls");
await app.press("id:screen-float-hide");
await app.wait(800);
await snap("5-preview-alone");
