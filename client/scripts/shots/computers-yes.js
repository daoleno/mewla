// Computers wait for the person's yes (--entry ui/fixture/ComputersYesApp.tsx): the computer page's rows, then the
// yes itself, a switch under Who runs Workers here in the used computer's Settings › Permissions (nothing asks by itself).
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("text:Paired · waiting for your yes", { timeout: 10000 });
await app.wait(300);
await shot("4-waiting");
await app.press("id:computer-permissions");
await app.waitFor("id:permissions-page", { timeout: 10000 });
await app.wait(600);
await shot("5-permissions");
