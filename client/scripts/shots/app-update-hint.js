// This app's update on a phone (update/hint, --entry ui/fixture/AppUpdateApp.tsx): the ink dot on home's cat, then
// the cat's tap opening Settings with the update first.   client/scripts/shots.sh --entry ui/fixture/AppUpdateApp.tsx scripts/shots/app-update-hint.js
await app.waitFor("id:home-cat-update", { timeout: 20000 });
await app.wait(600);
await shot("1-cat-dot");
await app.press("id:home-cat");
await app.waitFor("id:settings-update", { timeout: 10000 });
await app.wait(600);
await shot("2-update");
