import { expect, open, test } from "nsh/test";

// Phones and apps on a phone (owner 12-21 redesign), on the fixture computer of DeviceEditApp.tsx: three devices this
// week, Earlier 12, one a Session removed. On a device (`nsh test --target ios --device <udid>` in the iOS simulator, run
// from a capture directory; no host handlers: a device target refuses them) each step leaves a picture there, in light
// and in dark; headless, where nothing is drawn, the same steps are the test.
test("on a phone, Phones and apps is one row a device; a device's page; Revoke access and its Undo; in light and dark", async () => {
  const app = await open("./DeviceEditApp.tsx");
  const shot = (name: string) => app.screenshot(`devices-${name}.png`).then(() => true, () => false);
  for (const scheme of ["light", "dark"] as const) {
    await app.setColorScheme(scheme).catch(() => {});
    await app.waitFor("id:home-cat", { timeout: 120_000 });
    await app.press("id:home-cat");
    await app.waitFor("id:devices-removed", { timeout: 60_000 });
    expect(app.texts()).toContain("Earlier");
    expect(app.texts().some((t) => /removed by|claude/.test(t))).toBe(false);
    await app.wait(1500);
    await shot(`${scheme}-1-list`);
    await app.press("id:device-laptop");
    await app.waitFor("id:device-page");
    expect(app.accessibility("id:device-fact-from")?.label).toBe("From, 203.0.113.9 · remote access");
    await app.wait(1200);
    await shot(`${scheme}-2-device`);
    app.onDialog((dialog) => (dialog.title === "Revoke access for Chrome on macOS?" ? "Revoke" : null));
    await app.press("id:device-revoke");
    await app.waitFor("id:device-revoked", { timeout: 20_000 });
    await app.wait(800);
    await shot(`${scheme}-3-revoked-undo`);
    await app.press("id:device-revoked-undo");
    await app.waitFor("id:device-laptop", { timeout: 20_000 });
    await app.back();
    await app.waitFor("id:home-cat", { timeout: 20_000 });
  }
}, 300_000);
