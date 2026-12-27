// The agents on a computer's page (--entry ui/fixture/ComputersMinisApp.tsx): each one's version; Codex could not be
// updated and says so; after Try again, pi says what its update waits for.
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("id:computers", { timeout: 10000 });
await app.press("id:computer-s1");
await app.waitFor("id:computer-detail-agents", { timeout: 10000 });
await app.waitFor("text:Version pinned in update settings");
await app.waitFor("id:computer-agent-agy-copy");
await app.waitFor("text:Reinstall 0.177.4, the last version that worked.");
await app.waitFor("id:computer-agent-codex-copy");
await app.press("id:computer-agent-codex-retry");
await app.waitFor("text:Updates once it is closed", { timeout: 10000 });
await app.waitFor("text:Mewla’s check failed, so try again or update the agent manually.");
await app.waitFor("id:computer-agent-grok-retry");
await app.scroll("id:computer-detail-agents", 220);
await app.wait(500);
await shot("agent-versions");
