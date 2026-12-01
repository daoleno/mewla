// The computer away for hours (12-01: the daemon was down 06:47–08:40): the header says since when this phone last
// heard from it, and the tray's notice too (--entry ui/tray/testing/Harness.tsx).
await app.waitFor("id:state-control", { timeout: 20000 });
const heard = new Date(); heard.setHours(6, 47, 0, 0);
await app.host.send("app.lastHeardAt", heard.getTime());
await app.host.send("app.connection", "waiting");
await app.waitUntil(() => app.texts().some((text) => text.startsWith("Offline since")), { timeout: 10000 });
await app.press("id:state-control");
await app.waitFor("id:tray-notice", { timeout: 10000 });
await app.wait(300);
await shot("offline-since");
