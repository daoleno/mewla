// What a Session did on the computer, where the person looks (--entry ui/fixture/AgentTrailApp.tsx): the computer's
// Permissions with the computer a Session said yes to, then Outside agents with one a Session approved and one it removed.
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("id:computer-permissions", { timeout: 10000 });
await app.press("id:computer-permissions");
await app.waitFor("id:permissions-page", { timeout: 10000 });
await app.waitFor("text:Who runs Workers here", { timeout: 10000 });
await app.wait(600);
await shot("1-who-runs-workers");
await app.press("id:permissions-outside-agents");
await app.waitFor("id:revoked-a3", { timeout: 10000 });
await app.wait(300);
await shot("2-outside-agents");
