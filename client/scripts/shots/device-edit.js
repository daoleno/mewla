// Phones and apps (owner 12-21 redesign; --entry ui/fixture/DeviceEditApp.tsx): one picture a step. The list (three this
// week, Earlier 12, one removed); Earlier open; a device's page; renamed (the alert itself is the platform's: the lane
// phone shows it); Revoke access, back on the list with Undo; undone; Clear.
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("id:this-mac-devices", { timeout: 10000 });
await app.waitFor("id:devices-removed", { timeout: 10000 });
await app.wait(500);
await shot("1-list");
await app.press("id:devices-earlier");
await app.waitFor("id:device-web-6");
await app.wait(300);
await shot("2-earlier");
await app.press("id:devices-earlier");
await app.press("id:device-laptop");
await app.waitFor("id:device-page");
await app.wait(400);
await shot("3-device");
await app.back();
await app.waitFor("id:this-mac-devices");
app.onDialog((dialog) => (dialog.title === "Revoke access for Chrome on macOS?" ? "Revoke" : null));
await app.press("id:device-laptop");
await app.waitFor("id:device-page");
await app.press("id:device-revoke");
await app.waitFor("id:device-revoked");
await app.wait(400);
await shot("4-revoked-undo");
await app.press("id:device-revoked-undo");
await app.waitFor("id:device-laptop");
await app.wait(300);
await shot("5-undone");
await app.press("id:devices-clear-removed");
await app.waitUntil(() => !app.shows("id:devices-removed"));
await app.wait(300);
await shot("6-cleared");
