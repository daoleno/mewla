// A compacted Session: one "Conversation compacted" row where the provider's summary was (client/ui/fixture/CompactSessionApp.tsx, with --entry).
await app.waitFor("text:Docs refresh", { timeout: 20000 });
await app.wait(500);
await app.host.send("links.open", { url: "mewla://sessions/tides" });
await app.waitFor("id:composer", { timeout: 15000 });
await app.wait(800);
await shot("compact-status");
