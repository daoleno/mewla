// A held piece of Brain's chat: client/scripts/shots.sh --entry client/ui/fixture/HoldApp.tsx scripts/shots/hold.js
await app.waitFor("id:reply");
await app.wait(600);
await shot("hold-thread");
