// Agent Mail's states, part 3 (--entry ui/fixture/MailStatesApp.tsx): the computer answered a read with an error:
// it says so and offers Try again (no wait that ends in "didn't answer").
await app.host.send("fixture.mail", { on: true, signedIn: true, failRead: true });
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("text:Extensions", { timeout: 10000 });
await app.press("text:Extensions");
await app.waitFor("text:Agent Mail", { timeout: 10000 });
await app.press("text:Agent Mail");
await app.waitFor("id:mail-load-failed", { timeout: 10000 });
await app.wait(300);
await shot("7-read-failed");
