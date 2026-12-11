// The home tray's title, section counts and project chips at the narrow widths (--entry ui/fixture/TraySqueezeApp.tsx),
// the owner's capture first (1 needs you, 1 new, 3 running, five projects, one of them long), then every count at once with two
// digits. Per width: the wide pane at its web minimum (1024 window, pane stepped down to 280), the phone tray at 390 and
// 320 (light and dark), and a narrow browser window; each as <count set>-<width>.<scheme>.png.
// The title is "Work" and the counts are on the section labels (owner 12-11); the pictures are the proof, the
// assertions are ui/tray/TrayTitle.test.tsx.
const sets = { owner: { needs: 1, fresh: 1, running: 3 }, busy: { needs: 12, fresh: 14, running: 17 }, solo: { needs: 0, fresh: 0, running: 3 } };
// One count alone only at the least width: it keeps its words.
const only = { solo: ["phone320"] };
const widths = [["web280", 1024, 800], ["phone390", 390, 844], ["phone320", 320, 700], ["web600", 600, 800]];
const fresh = async (set) => {
  await app.host.send("squeeze.set", set);
  await app.wait(400);
};
await app.waitFor("id:work-card", { timeout: 20000 });
for (const [name, set] of Object.entries(sets)) {
  for (const [label, w, h] of widths) {
    if (only[name] && !only[name].includes(label)) continue;
    await app.setViewport(w, h);
    if (w < 1024) {
      await app.host.send("links.open", { url: "mewla://sessions" });
      await app.waitFor("id:tray", { timeout: 10000 }).catch(() => {});
    }
    await fresh(set);
    for (const scheme of ["light", "dark"]) {
      await app.setColorScheme(scheme);
      await app.wait(150);
      await app.screenshot(`${name}-${label}.${scheme}.png`);
    }
    await app.setColorScheme("light");
  }
}

