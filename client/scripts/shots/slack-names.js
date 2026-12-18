// A Slack card that predates names (--entry ui/fixture/SlackNamesApp.tsx): Connected, with one Reconnect to show names.
await app.waitFor("id:recover-slack-1", { timeout: 20000 });
// The scenario's Reminder sheet covers the page: Done puts it away.
if (app.shows("text:Done")) await app.press("text:Done");
await app.wait(600);
await shot("slack-names");
