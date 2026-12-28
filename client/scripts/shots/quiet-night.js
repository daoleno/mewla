// client/scripts/shots.sh --entry client/ui/fixture/QuietNightApp.tsx client/scripts/shots/quiet-night.js
await app.waitFor("It is live: pictures up to 200 MB go through now. I sent three large ones to be sure.");
await app.wait(600);
await shot("quiet-night");
