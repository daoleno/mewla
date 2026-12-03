// Find in Brain (history/Find.tsx): ⋯ → Find, a Chinese word that lives in an earlier thread, the ☰ list, an English
// word in Brain's current thread, then Cancel back to the live chat. Phone 390 light/dark and desktop 1280 per shot.
await app.waitFor("id:brain-menu");
// The fixture's Calendar may ring a reminder near the real clock: put it away first.
await app.wait(800);
if (app.shows("id:alert-done")) { await app.press("id:alert-done"); await app.wait(400); }
await app.press("id:brain-menu");
await app.waitFor("id:brain-menu-find");
await app.press("id:brain-menu-find");
await app.waitFor("id:find-field");
await app.type("id:find-field", "技术栈");
await app.waitFor("id:find-lit-row");
await app.wait(400);
await shot("find-chinese");
await app.press("id:find-list");
await app.waitFor("id:find-hit");
await shot("find-list");
await app.press("id:find-list");
await app.press("id:find-clear");
await app.type("id:find-field", "deploy");
await app.waitFor("id:find-lit-row");
await app.wait(400);
await shot("find-english");
await app.press("id:find-cancel");
await app.waitFor("id:brain-chat");
await shot("find-cancelled");
