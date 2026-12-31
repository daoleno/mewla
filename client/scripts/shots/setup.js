// The phone's first screen, with --entry client/ui/fixture/FirstRunApp.tsx: the homepage's three steps with each way on the
// computer, small phones, and the scanner.
await app.waitFor("id:steps", { timeout: 20000 });
await shot("steps");
for (const way of ["sh", "ps"]) { await app.press(`id:way-${way}`); await app.wait(300); await snap(`steps-${way}`); }
await app.press("id:way-mac");
for (const [w, h] of [[360, 640], [320, 640]]) { await app.setViewport(w, h); await app.wait(400); await snap(`steps-${w}`); }
await app.setViewport(390, 844);
await app.press("id:scan-now"); await app.wait(700);
await shot("scan");
