// The landing page's Find in Brain band, two phones (default entry, ui/fixture/FixtureApp.tsx): ⋯ → Find, "deploy" lit in
// Brain's thread ("1 of 3"), then the ☰ list of the same hits by day. One viewport per scheme, `snap` (the page cuts these to 720x1557).
await app.waitFor("id:brain-menu");
await app.wait(800);
if (app.shows("id:alert-done")) { await app.press("id:alert-done"); await app.wait(400); }
await app.setViewport(390, 844);
await app.press("id:brain-menu");
await app.waitFor("id:brain-menu-find");
await app.press("id:brain-menu-find");
await app.waitFor("id:find-field");
await app.type("id:find-field", "deploy");
await app.waitFor("id:find-lit-row");
await app.wait(500);
await app.setColorScheme("light");
await app.wait(300);
await snap("find-light");
await app.setColorScheme("dark");
await app.wait(300);
await snap("find-dark");
await app.press("id:find-list");
await app.waitFor("id:find-hit");
await app.wait(400);
await snap("find-list-dark");
await app.setColorScheme("light");
await app.wait(300);
await snap("find-list-light");
