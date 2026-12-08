// The new app's first run, as mewla.ai/get/android shows it (--entry ui/fixture/GetAndroidApp.tsx): one phone-size picture per
// scheme, welcome and "Pair this phone?".   client/scripts/shots.sh --entry $PWD/ui/fixture/GetAndroidApp.tsx scripts/shots/get-android.js
const both = async (name) => {
  await app.setViewport(390, 844);
  for (const scheme of ["light", "dark"]) {
    await app.setColorScheme(scheme);
    await app.wait(400);
    await app.screenshot(`${name}-${scheme}.png`);
  }
};
await app.waitFor("id:scan-now", { timeout: 20000 });
await app.wait(800);
await both("welcome");
await app.host.send("app.showPairAsk");
await app.waitFor("id:pair-confirm", { timeout: 10000 });
await app.wait(600);
await both("confirm");
