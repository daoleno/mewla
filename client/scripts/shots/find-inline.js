// Find in Brain (history/Find.tsx): the words lit in the thread itself. 宏观 in a bullet whose item opens in bold
// (the owner's 12-04 case), in the person's own message (the row Find is at: bold on a shade), then ⌃ to the reply.
await app.waitFor("id:brain-menu");
// The fixture's Calendar may ring a reminder near the real clock: put it away first.
await app.wait(800);
if (app.shows("id:alert-done")) { await app.press("id:alert-done"); await app.wait(400); }
await app.press("id:brain-menu");
await app.waitFor("id:brain-menu-find");
await app.press("id:brain-menu-find");
await app.waitFor("id:find-field");
await app.type("id:find-field", "宏观");
await app.waitFor("id:find-lit-row");
await app.press("id:find-older");
await app.waitFor("text:2 of 2");
await app.wait(500);
await shot("find-inline-reply");
