// The craft scenes (craft plan 12-06 §6.3): the fixture app (the soft-final mock's scenario) at the sizes the mock was
// drawn at, one PNG per scene and size. client/scripts/craft-gate.sh runs it a few scenes at a time (`const SCENES =
// [...]` before this file; `nsh test` ends a run at 30 s), sets each scene beside its mock and diffs it against main's
// last run. Names: <scene>.<size>.png, sizes p390 (light), p390d (dark), t834 (tablet), d1280, d1280d.
const SIZES = [["p390", 390, 844, "light"], ["p390d", 390, 844, "dark"], ["t834", 834, 1194, "light"], ["d1280", 1280, 800, "light"], ["d1280d", 1280, 800, "dark"]];
const each = async (name, sizes = SIZES, before) => {
  for (const [key, w, h, scheme] of sizes) {
    await app.setViewport(w, h); await app.setColorScheme(scheme); await app.wait(300);
    if (before) await before();
    await app.screenshot(`${name}.${key}.png`);
  }
  await app.setViewport(390, 844); await app.setColorScheme("light"); await app.wait(200);
};
const go = async (url) => { await app.host.send("links.open", { url }); await app.wait(1000); };
const scenes = {
  brain: () => each("brain"),
  // The state control opens the tray on a phone and a tablet; the wide layout keeps it as its left pane (brain.d1280).
  tray: () => each("tray", SIZES.filter(([key]) => !key.startsWith("d")), async () => {
    if (!(await app.shows("id:tray-scrim"))) { await app.press("id:state-control"); await app.wait(600); }
  }),
  work: async () => { await go("mewla://brain/work/w-pricing"); await each("work"); },
  sessions: async () => { await go("mewla://sessions"); await each("sessions"); },
  // The mock's Session is Pricing page rework (fixture id `pricing`).
  session: async () => { await go("mewla://sessions/pricing"); await each("session"); },
  computer: async () => { await go("mewla://brain"); await app.press("id:home-cat"); await app.wait(800); await each("computer"); },
  calendar: async () => { await go("mewla://calendar"); await each("calendar"); },
};
await app.waitFor("id:work-card", { timeout: 20000 });
await app.wait(400);
for (const name of typeof SCENES === "undefined" ? Object.keys(scenes) : SCENES) await scenes[name]();
