// Stats, where the time went (--entry ui/fixture/StatsApp.tsx): the fortnight's tiles, the week by hour, and where
// it went by project, kind of work and Work.
await app.waitFor("text:Docs refresh", { timeout: 20000 });
await app.wait(500);
await app.press("id:home-cat");
await app.waitFor("text:Stats", { timeout: 10000 });
await app.press("text:Stats");
await app.waitFor("id:stats-where", { timeout: 15000 });
await app.wait(600);
await shot("1-stats");
await app.scroll("id:stats", 640);
await app.wait(300);
await snap("1-where-390");
await app.press("id:where-dimension-kinds");
await app.wait(300);
await snap("2-kinds-390");
await app.press("id:where-dimension-works");
await app.wait(300);
await snap("3-works-390");
await app.press("id:when-metric-time");
await app.wait(300);
await snap("4-time-390");
