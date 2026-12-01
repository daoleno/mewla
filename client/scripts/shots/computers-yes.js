// Two computers wait for the person's yes (--entry ui/fixture/ComputersYesApp.tsx): the computer page's rows, then the
// one question from a computer's details.
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("text:Paired · waiting for your yes", { timeout: 10000 });
await app.wait(300);
await shot("4-waiting");
app.onDialog(() => null);
await app.press("id:computer-s2-info");
await app.waitFor("id:computer-waiting-s1", { timeout: 10000 });
await app.wait(300);
await shot("5-details");
