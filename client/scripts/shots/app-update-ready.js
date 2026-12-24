// The app's code that came over the air and waits (update/packageUpdate), in Settings → About:
// client/scripts/shots.sh --entry ui/fixture/AppUpdateApp.tsx scripts/shots/app-update-ready.js
await app.waitFor("id:home-cat-update", { timeout: 20000 });
await app.host.send("app.fixtureUpdate", { kind: "packageReady", update: { version: "0.5.12" } });
await app.press("id:home-cat");
await app.waitFor("id:settings-about", { timeout: 10000 });
await app.scroll("id:settings", 900);
await app.wait(600);
await shot("ready");
