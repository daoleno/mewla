// The left pane's toggle on the wide web layout (client/DESIGN.md "The wide layout" 14), with --entry ui/fixture/PreviewScreenApp.tsx:
// a 1280 x 800 window, the pane shown and hidden, light and dark; the toggle at the cat row's end when shown, at the window's left edge when hidden.
const both = async (left) => {
  const name = app.accessibility("id:pane-toggle-left")?.name ?? "";
  if (name.startsWith(left ? "Show" : "Hide")) await app.press("id:pane-toggle-left");
  await app.wait(400);
};
await app.setViewport(1280, 800);
await app.waitFor("id:pane-header", { timeout: 20000 });
for (const scheme of ["light", "dark"]) {
  await app.setColorScheme(scheme);
  await app.wait(500);
  await both(true);
  await snap(`${scheme}-1-shown`);
  await both(false);
  await snap(`${scheme}-2-hidden`);
  await both(true);
}
await app.setColorScheme("light");
