// The Feed asked for new things (Labs): the line on top while it looks, a card that came meanwhile, and New over what is
// read further down.
//   client/scripts/shots.sh --entry "$PWD/ui/fixture/FeedApp.tsx" scripts/shots/feed-looks.js
await app.waitFor("id:box-cat", { timeout: 20000 });
await app.press("id:box-cat");
await app.waitFor("id:feed-list", { timeout: 5000 });
await app.drag("id:feed-list", { y: 320 });
await app.waitFor("id:feed-line", { timeout: 5000 });
await app.wait(900);
await shot("feed-looks");
await app.waitFor("A pocket star map", { timeout: 12000 });
await app.setViewport(390, 844);
await app.scroll("id:feed-list", 420);
await app.waitFor("id:feed-new", { timeout: 12000 });
await app.wait(300);
await shot("feed-new");
