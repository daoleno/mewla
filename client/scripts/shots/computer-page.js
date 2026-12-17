// The computer page (--entry ui/fixture/ComputersMinisApp.tsx; owner 12-17): one left edge, each computer's system mark,
// one way into a computer (its page), Pair a button beside each group's title.
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("id:computers", { timeout: 10000 });
await app.wait(600);
await shot("computer-page");
