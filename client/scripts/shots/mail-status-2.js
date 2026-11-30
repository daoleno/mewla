// Agent Mail's status line and Extensions row, part 2 (--entry ui/fixture/MailStatesApp.tsx): the mail service out
// of reach (Unavailable on both), then reachable again (Connected).
const both = async (name) => { await shot(name); await app.setViewport(1280, 800); await app.setColorScheme("dark"); await app.wait(400); await snap(name + ".desktop-dark"); await app.setViewport(390, 844); await app.setColorScheme("light"); await app.wait(300); };
await app.host.send("fixture.mail", { on: true, signedIn: true, status: { last_error: "reach mail service: connection refused" } });
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("text:Extensions", { timeout: 10000 });
await app.press("text:Extensions");
await app.waitFor("id:service-mail-state", { timeout: 10000 });
await app.wait(300);
await both("s4-row-unreachable");
await app.press("id:service-mail");
await app.waitFor("id:mail-unreachable", { timeout: 10000 });
await app.wait(300);
await both("s5-unreachable");
await app.host.send("fixture.mail", { status: {} });
await app.waitFor("id:mail-none", { timeout: 10000 });
await app.wait(500);
await both("s6-reachable-again");
