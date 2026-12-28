// Xiaomi Band's mark (--entry ui/fixture/BandApp.tsx): its row among its neighbours and its page, phone light and dark.
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("text:Extensions", { timeout: 10000 });
await app.press("text:Extensions");
await app.waitFor("id:service-slack", { timeout: 10000 });
await app.wait(400);
await shot("1-list");
await app.press("id:extension-band");
await app.waitFor("id:band-switch", { timeout: 10000 });
await app.wait(500);
await shot("2-page");
