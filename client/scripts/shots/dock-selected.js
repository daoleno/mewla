// The left pane's dock with a place selected (owner 12-18: a soft well, not a solid ink chip), the web's wide layout and Mac's window, light and dark.
//   client/scripts/shots.sh -o DIR --entry $PWD/ui/fixture/PreviewScreenApp.tsx scripts/shots/dock-selected.js   (web)
//   client/scripts/shots.sh -o DIR --entry $PWD/ui/fixture/MacFixtureApp.tsx scripts/shots/dock-selected.js      (Mac)
await app.setViewport(1280, 800);
await app.waitFor("id:mac-dock", { timeout: 20000 });
for (const scheme of ["light", "dark"]) {
  await app.setColorScheme(scheme);
  await app.wait(500);
  for (const place of ["brain", "calendar"]) {
    await app.press(`id:mac-place-${place}`);
    await app.wait(500);
    await snap(`${scheme}-${place}`);
  }
}
await app.setColorScheme("light");
