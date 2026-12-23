// The phone's first screen, with --entry client/ui/fixture/FirstRunApp.tsx: the homepage's three steps, the terminal's
// command behind the quiet button, and the scanner. The smallest phone after it.
await app.waitFor("id:steps", { timeout: 20000 });
await shot("steps");
await app.setViewport(320, 640); await app.wait(400); await snap("steps-small");
await app.setViewport(390, 844);
await app.press("id:use-terminal"); await app.waitFor("id:install-command"); await app.wait(700);
await shot("terminal");
await app.press("id:next-scan"); await app.wait(700);
await shot("scan");
