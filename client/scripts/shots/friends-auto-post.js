// A post made by itself, with Delete on its page (shots.sh --entry ui/more/friends/testing/FriendsPostShots.tsx).
await app.waitFor("id:friends-post-delete");
await shot("friends-auto-post");
