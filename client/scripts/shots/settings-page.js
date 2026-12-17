// Settings, whole (owner 12-17: regrouped, no Virtual screen switch): the cat's page › Settings, phone light and dark at
// full length and the desktop.
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("id:computer-settings", { timeout: 10000 });
await app.press("id:computer-settings");
await app.waitFor("id:settings", { timeout: 10000 });
for (const [scheme, w, h, name] of [["light", 390, 1700, "settings.phone"], ["dark", 390, 1700, "settings.dark"], ["light", 1280, 1100, "settings.desktop"]]) {
  await app.setViewport(w, h); await app.setColorScheme(scheme); await app.wait(500); await app.screenshot(name + ".png");
}
