// Agent Mail's states, part 2 (--entry ui/fixture/MailStatesApp.tsx): on, but the computer is signed out of its
// Mewla account (one action: Sign in); then the mail service out of reach (nothing to do: it keeps trying).
await app.host.send("fixture.mail", { on: true, signedIn: true, status: { signed_out: true, last_error: "not signed in" } });
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("text:Extensions", { timeout: 10000 });
await app.press("text:Extensions");
await app.waitFor("text:Agent Mail", { timeout: 10000 });
await app.press("text:Agent Mail");
await app.waitFor("id:mail-signed-out", { timeout: 10000 });
await app.wait(300);
await shot("5-signed-out");
await app.host.send("fixture.mail", { status: { last_error: "reach mail service: connection refused" } });
await app.waitFor("id:mail-unreachable", { timeout: 10000 });
await app.wait(300);
await shot("6-service-unreachable");
