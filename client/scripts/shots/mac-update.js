// Mewla for Mac's Settings › General, the version row's one update control in each state (owner 12-17).
// client/scripts/shots.sh --entry ui/fixture/MacUpdateShots.tsx scripts/shots/mac-update.js
const update = { version: "0.4.88", versionCode: 0, fileName: "", url: "", sha256: "", size: 0 };
const states = [
  ["1-up-to-date", { kind: "current" }],
  ["2-checking", { kind: "checking" }],
  ["3-downloading", { kind: "installing", update, progress: 0.42 }],
  ["4-ready", { kind: "ready", update, fileName: "" }],
  ["5-failed", { kind: "failed", update, message: "Mewla 0.4.88 did not start; still on 0.4.87" }],
  ["6-check-failed", { kind: "checkFailed" }],
];
await app.waitFor("id:mac-settings-version", { timeout: 20000 });
await app.setViewport(720, 760);
// The first event reaches the page late: one sent ahead, so each picture shows its own state.
await app.host.send("app.appUpdate", { kind: "current" });
await app.wait(1500);
for (const [name, state] of states) {
  await app.host.send("app.appUpdate", state);
  await app.wait(1500);
  await snap(name);
  await app.setColorScheme("dark");
  await app.wait(400);
  await snap(`${name}-dark`);
  await app.setColorScheme("light");
  await app.wait(800);
}
