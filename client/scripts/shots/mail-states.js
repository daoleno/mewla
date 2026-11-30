// Agent Mail's states (--entry ui/fixture/MailStatesApp.tsx): each one says what is true and offers the one useful
// action. Off; signing in while the computer cannot reach Mewla; on with no addresses; an address and its mail
// arriving with the page open. The rest: mail-states-2.js (signed out, the service out of reach) and
// mail-states-3.js (a read that failed).
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("text:Extensions", { timeout: 10000 });
await app.press("text:Extensions");
await app.waitFor("text:Agent Mail", { timeout: 10000 });
await app.press("text:Agent Mail");
await app.waitFor("id:mail-turn-on", { timeout: 10000 });
await app.wait(400);
await shot("1-off");
await app.press("id:mail-turn-on");
await app.waitFor("id:mail-sign-in-trouble", { timeout: 10000 });
await app.wait(300);
await shot("2-signing-in-unreachable");
await app.host.send("fixture.mail", { approved: true });
await app.waitFor("id:mail-none", { timeout: 15000 });
await app.wait(400);
await shot("3-on-no-addresses");
await app.host.send("fixture.mail", { boxes: [{ address: "sign-up-at-example-k7m2qa@mewlamail.com", purpose: "sign-up at example.com", owner: "worker-1", created_at_ms: Date.now() - 60000, expires_at_ms: Date.now() + 7 * 86400000, messages: 1, unread: 1 }], mail: [{ id: "m1", address: "sign-up-at-example-k7m2qa@mewlamail.com", received_at_ms: Date.now(), from: "Example <no-reply@example.com>", subject: "Your sign-in code", size: 4200, codes: ["305718"], seen: false }] });
await app.waitFor("id:mailbox-sign-up-at-example-k7m2qa@mewlamail.com", { timeout: 10000 });
await app.wait(400);
await shot("4-address-and-mail-arrived");
