// The agents on a computer's page (--entry ui/fixture/ComputersMinisApp.tsx): each one's version; Codex could not be
// updated and says so, with Try again.
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("id:computers", { timeout: 10000 });
await app.press("id:computer-s1");
await app.waitFor("id:computer-detail-agents", { timeout: 10000 });
await app.scrollTo?.("id:computer-agent-agy");
await app.wait(500);
await shot("agent-versions");
