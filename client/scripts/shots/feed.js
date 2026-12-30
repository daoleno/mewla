// The Feed (Labs): the cat on Brain's message box, the page a tap on it opens, a card discussed in its place, and what to
// bring more or less of; then what it cost, in Settings › Labs.
//   client/scripts/shots.sh --entry "$PWD/ui/fixture/FeedApp.tsx" scripts/shots/feed.js
await app.waitFor("id:box-cat", { timeout: 20000 });
await app.wait(900);
await shot("feed-cat");
await app.press("id:box-cat");
await app.waitFor("id:feed-list", { timeout: 5000 });
await app.wait(900);
await shot("feed");
// Read and unread among one another, several rounds on one day, and older days.
await app.press("id:page-back");
await app.host.send("feed.days");
await app.wait(400);
await app.press("id:box-cat");
await app.waitFor("id:feed-list", { timeout: 5000 });
await app.wait(900);
await shot("feed-days");
await app.setViewport(390, 2600);
await app.wait(900);
await snap("feed-days-long");
await app.setColorScheme("dark");
await app.wait(300);
await snap("feed-days-long-dark");
await app.setColorScheme("light");
await app.setViewport(390, 844);
await app.press("id:feed-discuss-fc-1");
await app.waitFor("id:about-work-chip", { timeout: 5000 });
await app.type("id:composer", "Is it sold here?");
await app.press("id:send");
await app.waitFor("id:feed-talk-fc-1", { timeout: 5000 });
await app.wait(900);
await shot("feed-asked");
await app.press("id:feed-steer");
await app.wait(500);
await shot("feed-steer");
await app.press("id:feed-steer-close");
await app.press("id:page-back");
await app.waitFor("id:home-cat", { timeout: 5000 });
await app.press("id:home-cat");
await app.waitFor("id:computer-settings", { timeout: 5000 });
await app.press("id:computer-settings");
await app.waitFor("id:labs-feed-cost", { timeout: 5000 });
await app.wait(900);
await app.scroll("id:settings", 500);
await app.wait(500);
await shot("feed-cost");
