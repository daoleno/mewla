// A Provider's page (--entry ui/fixture/ProvidersApp.tsx) with what its requests used: the 30-day tiles, its recent
// requests (tokens, cache, cost when priced) and its recent errors.
await app.waitFor("text:Docs refresh", { timeout: 20000 });
await app.host.send("links.open", { url: "mewla://settings/model-providers" });
await app.waitFor("id:provider-conn_a", { timeout: 15000 });
await app.press("id:provider-conn_a");
await app.waitFor("id:provider-usage-totals", { timeout: 5000 });
await app.wait(500);
await shot("usage");
// The whole page on a phone, its recent errors too.
await app.setViewport(390, 2200);
await app.wait(400);
await snap("usage-phone-390");
await app.press("id:provider-usage-more");
await app.waitFor("id:provider-usage-request-5");
for (const [width, scale, scheme] of [
  [390, 1, "dark"], [363, 1, "dark"], [320, 1, "light"], [1280, 1, "light"],
  [390, 1.3, "light"], [320, 1.6, "dark"], [320, 2, "light"],
]) {
  await app.setViewport(width, scale > 1 ? 4200 : 2300);
  await app.setColorScheme(scheme);
  await app.host.send("fixture.text", scale);
  await app.wait(400);
  await snap(`requests-${width}-${scale}-${scheme}`);
}
