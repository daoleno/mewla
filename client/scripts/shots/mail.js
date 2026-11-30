// Mail on the Extensions page (--entry ui/fixture/MailApp.tsx): the computer's addresses, one address's mail, and a
// message marked as from a third party with its code.
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("text:Extensions", { timeout: 10000 });
await app.press("text:Extensions");
await app.waitFor("text:Mail", { timeout: 10000 });
await app.press("text:Mail");
await app.waitFor("id:mailbox-sign-up-at-example-k7m2qa@mewlamail.com", { timeout: 10000 });
await app.wait(500);
await shot("1-addresses");
await app.press("id:mailbox-sign-up-at-example-k7m2qa@mewlamail.com");
await app.waitFor("id:mail-m2", { timeout: 5000 });
await app.wait(400);
await shot("2-address");
await app.press("id:mail-m2");
await app.waitFor("id:mail-text", { timeout: 5000 });
await app.wait(400);
await shot("3-message");
