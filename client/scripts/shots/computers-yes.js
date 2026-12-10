// Computers wait for the person's yes (--entry ui/fixture/ComputersYesApp.tsx): the computer page's rows, then
// workbench's details: it uses studio, studio may not use it back (Allow asks that, naming one direction).
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("text:Paired · waiting for your yes", { timeout: 10000 });
await app.wait(300);
await shot("4-waiting");
app.onDialog(() => null);
await app.press("id:computer-s1-info");
await app.waitFor("id:computer-not-using-s2", { timeout: 10000 });
await app.waitFor("id:computer-waiting-s3", { timeout: 10000 });
await app.wait(300);
await shot("5-details");
