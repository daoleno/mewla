// Settings › Labs › Friends in a browser on the computer (1440) and at a phone's width (390)
// (shots.sh --entry ui/more/friends/testing/SettingsShots.tsx scripts/shots/friends-labs.js).
await app.waitFor("id:settings-friends");
await app.setViewport(1440, 900); await app.wait(300);
await snap("settings-1440");
await app.setViewport(390, 844); await app.wait(300);
await snap("settings-390");
await app.press("id:settings-friends");
await app.waitFor("id:friends-switch");
await app.wait(300);
await snap("friends-390");
