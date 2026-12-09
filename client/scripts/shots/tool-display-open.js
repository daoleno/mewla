// tool-display.js with both runs opened, in Brain chat and the Claude and Codex Workers' Sessions (same --entry):
// a command, a read, a search, an edit, a fetch, a browser call, a failure and a long run, the agent's words between them as thoughts.
const openRuns = async () => {
  await app.press("text:/^Edited 1 file/");
  await app.wait(200);
  await app.press("text:/^Ran 7 commands/");
  await app.wait(300);
};
await app.waitFor("text:Run the whole suite.", { timeout: 20000 });
await app.wait(500);
await openRuns();
await shot("brain-open");
for (const id of ["tools-claude", "tools-codex"]) {
  await app.host.send("links.open", { url: `mewla://sessions/${id}` });
  await app.waitFor("text:Run the whole suite.", { timeout: 5000 });
  await app.wait(300);
  await openRuns();
  await shot(`${id}-open`);
}
