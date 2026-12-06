// The chat scrolled up in a long thread, dark: the thread stays visible down to the composer, the jump button floats over it
// (owner 12-07: a solid canvas band behind it read as a black screen).
// client/scripts/shots.sh --entry ui/fixture/LiveTextApp.tsx scripts/shots/jump-band.js
await app.waitFor("id:brain-chat", { timeout: 20000 });
await app.wait(1500);
await app.setColorScheme("dark");
await app.scroll("id:brain-chat", -600);
await app.wait(800);
await app.waitFor("id:jump-latest", { timeout: 5000 });
await shot("jump-band");
