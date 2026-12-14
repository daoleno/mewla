// Settings › Permissions (--entry ui/fixture/PermissionsApp.tsx): the computer page's Needs fixing line, then its
// Open, which lands on that permission in the computer's Permissions page.
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("id:fix-permissions", { timeout: 15000 });
await app.wait(400);
await shot("1-computer");
await app.press("id:fix-permissions-button");
await app.waitFor("id:permissions-screen_recording", { timeout: 10000 });
await app.wait(800);
await shot("2-permissions");
