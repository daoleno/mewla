// The landing page's Agent Mail band, first phone (--entry ui/fixture/MailSessionApp.tsx): a Worker's Session where it took
// an address of its own and signed in with the mail that came. One viewport per scheme, `snap` (the page cuts these to 720x1557).
await app.waitFor("text:Docs refresh", { timeout: 20000 });
await app.wait(500);
await app.host.send("links.open", { url: "mewla://sessions/onlora" });
await app.waitFor("id:composer", { timeout: 15000 });
await app.wait(600);
await app.press("id:activity");
await app.wait(500);
await app.setViewport(390, 844);
await app.setColorScheme("light");
await app.wait(300);
await snap("mail-session-light");
await app.setColorScheme("dark");
await app.wait(300);
await snap("mail-session-dark");
