// Agent Mail's states, part 4 (--entry ui/fixture/MailStatesApp.tsx): an address that closed by its date (Keep
// reopens it, Release ends it), the same page at desktop width in dark, then the computer gone while the page is open.
const day = 86400000;
await app.host.send("fixture.mail", { on: true, signedIn: true, boxes: [
  { address: "newsletter-test-r2v8ka@mewlamail.com", purpose: "newsletter test", owner: "worker-2", created_at_ms: Date.now() - 9 * day, expires_at_ms: Date.now() - 2 * day, messages: 3, unread: 0 },
] });
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("text:Extensions", { timeout: 10000 });
await app.press("text:Extensions");
await app.waitFor("text:Agent Mail", { timeout: 10000 });
await app.press("text:Agent Mail");
await app.waitFor("id:mailbox-newsletter-test-r2v8ka@mewlamail.com", { timeout: 10000 });
await app.wait(300);
await shot("8-address-closed");
await app.setViewport(1280, 800);
await app.setColorScheme("dark");
await app.wait(400);
await snap("8b-address-closed-desktop-dark");
await app.setViewport(390, 844);
await app.setColorScheme("light");
await app.host.send("fixture.mail", { down: true });
await app.wait(6000);
await shot("9-computer-gone");
