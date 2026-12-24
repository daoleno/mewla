// Brain's calls at work, then done (client/ui/fixture/ToolRowsApp.tsx, with --entry): one row for the run in progress,
// the newest call and how many run beside it, opened to the list; a long script in colour under its row, folded.
await app.waitFor("text:/Compare loss from here/", { timeout: 20000 });
await app.wait(400);
await shot("rows-working");
await app.press("text:/Compare loss from here/");
await app.wait(300);
await app.press("text:/On both minis at once/");
await app.wait(300);
await shot("rows-working-open");
await app.host.send("app.toolRows", { ended: true });
await app.waitFor("text:/It is the Wi-Fi/", { timeout: 5000 });
await app.wait(400);
await shot("rows-done-open");
await app.press("text:/^Ran 4 commands/");
await app.wait(300);
await shot("rows-done");
