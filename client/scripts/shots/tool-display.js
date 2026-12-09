// The same tool calls in Brain chat and in Worker Sessions of Claude, Codex, Pi and agy (client/ui/fixture/ToolDisplayApp.tsx,
// with --entry): every one shows the same Ledger runs. tool-display-open.js opens them.
await app.waitFor("text:Run the whole suite.", { timeout: 20000 });
await app.wait(500);
await shot("brain");
for (const id of ["tools-claude", "tools-codex", "tools-pi", "tools-agy"]) {
  await app.host.send("links.open", { url: `mewla://sessions/${id}` });
  await app.waitFor("text:Run the whole suite.", { timeout: 5000 });
  await app.wait(300);
  await shot(id);
}
