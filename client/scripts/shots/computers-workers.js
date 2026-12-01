// Brain's Workers on other computers (--entry ui/fixture/ComputersWorkersApp.tsx): the Work cards say which computer
// each runs on and since when one is not heard from; a Worker's page opens it on its computer, or says to pair it.
await app.waitFor("text:Render the demo video", { timeout: 20000 });
await app.wait(500);
await shot("1-cards");
await app.host.send("links.open", { url: "mewla://sessions/rw-8e2b7d41c09a5f3e6d" });
await app.waitFor("id:session-elsewhere", { timeout: 10000 });
await app.wait(300);
await shot("2-quiet-mac");
await app.host.send("links.open", { url: "mewla://sessions/rw-17c3e9d0b4a2f86e55" });
await app.waitFor("id:session-elsewhere", { timeout: 10000 });
await app.wait(300);
await shot("3-unpaired-studio");
