// The Feed asked for new things (Labs): the icon in the head turns while it looks, and what came meanwhile waits behind "2 new".
//   client/scripts/shots.sh --entry "$PWD/ui/fixture/FeedApp.tsx" scripts/shots/feed-looks.js
await app.waitFor("id:box-cat", { timeout: 20000 });
await app.press("id:box-cat");
await app.waitFor("id:feed-list", { timeout: 5000 });
await app.press("id:feed-again");
await app.waitFor("id:turning", { timeout: 5000 });
await app.wait(900);
await shot("feed-looks");
await app.waitFor("2 new", { timeout: 12000 });
await app.setViewport(390, 844);
await app.wait(300);
await shot("feed-new");
