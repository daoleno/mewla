// Agent Mail's status line and Extensions row (--entry ui/fixture/MailStatesApp.tsx): on but signed out (Needs
// sign-in again, the row's Sign in), then that sign-in under way while the computer can't reach Mewla.
const both = async (name) => { await shot(name); await app.setViewport(1280, 800); await app.setColorScheme("dark"); await app.wait(400); await snap(name + ".desktop-dark"); await app.setViewport(390, 844); await app.setColorScheme("light"); await app.wait(300); };
await app.host.send("fixture.mail", { on: true, signedIn: true, status: { signed_out: true, last_error: "not signed in" } });
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("text:Extensions", { timeout: 10000 });
await app.press("text:Extensions");
await app.waitFor("id:connect-mail", { timeout: 10000 });
await app.wait(300);
await both("s1-row-signed-out");
await app.press("id:service-mail");
await app.waitFor("id:mail-signed-out", { timeout: 10000 });
await app.wait(300);
await both("s2-signed-out");
await app.press("text:Sign in");
await app.waitFor("id:mail-sign-in-trouble", { timeout: 15000 });
await app.wait(300);
await both("s3-signing-in-unreachable");
