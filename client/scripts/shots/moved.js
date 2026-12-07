// The old app once its new app is ready (update/moved, --entry ui/fixture/MovedApp.tsx): the cat's dot, then Settings with the card first.   client/scripts/shots.sh --entry ui/fixture/MovedApp.tsx scripts/shots/moved.js
await app.waitFor("id:home-cat-update", { timeout: 20000 });
await app.wait(600);
await shot("1-cat-dot");
await app.press("id:home-cat");
await app.waitFor("id:settings-moved", { timeout: 10000 });
await app.wait(600);
await shot("2-card");
// The card's button lets it go; About's permanent row is proven in ui/update/MovedRows.test.tsx.
