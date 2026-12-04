// Friends in the Mac app's Settings › Labs (shots.sh --entry ui/more/friends/testing/MacLabsShots.tsx scripts/shots/friends-labs-mac.js).
await app.waitFor("id:friends-switch");
await app.setViewport(720, 760); await app.wait(300);
await snap("mac-labs");
