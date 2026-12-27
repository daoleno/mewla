// WeRead on the Extensions page (--entry ui/fixture/WeReadApp.tsx): the list, the page that asks for the key, and the
// account once connected.
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("text:Extensions", { timeout: 10000 });
await app.press("text:Extensions");
await app.waitFor("id:service-weread", { timeout: 10000 });
await app.wait(300);
await shot("1-list");
await app.press("id:service-weread");
await app.waitFor("id:weread-key", { timeout: 10000 });
await app.wait(300);
await shot("2-connect");
await app.type("id:weread-key", "wrk-made-up-for-a-picture");
await app.press("id:weread-connect");
await app.waitFor("id:connected-card", { timeout: 10000 });
await app.wait(300);
await shot("3-connected");
await app.press("id:connect-done");
await app.wait(500);
await shot("4-account");
