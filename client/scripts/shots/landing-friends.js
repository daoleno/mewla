// The landing page's Friends band, two phones (shots.sh --entry ui/more/friends/testing/LandingShots.tsx): the feed with the
// post the agent made by itself, then that post's page (Auto-posted, Delete). One viewport per scheme, `snap` (the page cuts these to 720x1557).
await app.waitFor("id:post-p1");
await app.setViewport(390, 844);
await app.wait(800);
await app.setColorScheme("light");
await app.wait(300);
await snap("friends-light");
await app.setColorScheme("dark");
await app.wait(300);
await snap("friends-dark");
await app.press("id:open-post-p1");
await app.waitFor("id:friends-post-delete");
await app.wait(800);
await snap("friends-post-dark");
await app.setColorScheme("light");
await app.wait(300);
await snap("friends-post-light");
