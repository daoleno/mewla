// A Codex turn whose cells call a stored helper, in Brain chat (client/ui/fixture/CodexHelperApp.tsx, with --entry):
// the run closed, then opened, then its "Run code ×2" step opened; and the same run in a Codex Session.
//   client/scripts/shots.sh --entry client/ui/fixture/CodexHelperApp.tsx client/scripts/shots/codex-helper.js
await app.waitFor("text:/^Not yet: the cart test/", { timeout: 20000 });
await app.wait(500);
await shot("codex-helper-closed");
await app.press("id:activity");
await app.wait(300);
await shot("codex-helper-open");
await app.host.send("links.open", { url: "mewla://sessions/helper-codex" });
await app.waitFor("text:/^Not yet: the cart test/", { timeout: 5000 });
await app.wait(300);
await shot("codex-helper-session");
