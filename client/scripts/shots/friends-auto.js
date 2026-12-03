// Friends posts by itself (shots.sh --entry ui/more/friends/testing/FriendsShots.tsx scripts/shots/friends-auto.js):
// Settings with Post by itself and What it shares, and the prompt Brain tuned. The auto post: friends-auto-post.js.
await app.waitFor("id:friends-prompt");
await shot("friends-settings");
await app.press("id:friends-prompt");
await app.waitFor("id:friends-prompt-text");
await shot("friends-prompt");
