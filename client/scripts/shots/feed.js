// The Feed (Labs): the cat on Brain's message box, the stream a tap on it opens, days of it, as a tablet has them,
// a card's own page with what was said there, one asked for less like, and what to bring
// more or less of.
//   client/scripts/shots.sh --entry "$PWD/ui/fixture/FeedApp.tsx" scripts/shots/feed.js
await app.waitFor("id:box-cat", { timeout: 20000 });
await app.wait(900);
await shot("feed-cat");
await app.host.send("feed.days");
await app.wait(400);
await app.press("id:box-cat");
await app.waitFor("id:feed-stream", { timeout: 5000 });
await app.wait(900);
await shot("feed");
await app.setViewport(820, 1180);
await app.wait(600);
await snap("feed-tablet");
await app.setViewport(390, 844);
await app.wait(300);
await app.press("id:feed-card-fc-1");
await app.waitFor("id:feed-card-page", { timeout: 5000 });
await app.type("id:composer", "Is it sold here?");
await app.press("id:send");
await app.waitFor("id:feed-talk", { timeout: 5000 });
await app.wait(900);
await shot("feed-card");
await app.press("id:feed-less");
await app.waitFor("id:feed-undo-fc-1", { timeout: 5000 });
await app.wait(500);
await snap("feed-less");
await app.press("id:feed-steer");
await app.wait(500);
await shot("feed-steer");
