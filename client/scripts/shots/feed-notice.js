// Four views of one existing Feed, changed only by the local fixture.
await app.waitFor("id:box-cat", { timeout: 20000 });
await app.host.send("feed.now", { trouble: "Web search failed." });
await app.wait(500);
await app.press("id:box-cat");
await app.waitFor("id:feed-issue", { timeout: 5000 });
for (const [width, height, tone] of [[390,844,"light"],[390,844,"dark"],[1280,800,"light"],[1280,800,"dark"]]) {
  await app.setViewport(width, height);
  await app.setColorScheme(tone);
  await app.wait(700);
  await snap("notice-" + width + "-" + tone);
}
