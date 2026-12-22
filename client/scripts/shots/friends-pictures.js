// A post's picture: its preview while it loads, then the refresh glyph once its tries are used up; the next post's arrived
// (shots.sh --entry ui/more/friends/testing/FriendsPicturesShots.tsx).
await app.waitFor("id:friends-picture-loading");
await app.setViewport(390, 844);
await snap("friends-picture-loading");
await app.waitFor("id:friends-picture-retry", { timeout: 25000 });
await shot("friends-picture-failed");
