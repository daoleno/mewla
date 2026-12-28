// Extensions, Phone (--entry ui/fixture/PhoneDataApp.tsx, or PhoneNineKindsApp.tsx): one row per kind, a kind's own sheet,
// and Your data, once for all of them.
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("text:Extensions", { timeout: 10000 });
await app.press("text:Extensions");
await app.waitFor("id:service-phone", { timeout: 10000 });
await app.press("id:service-phone");
await app.waitFor("id:phone-your-data", { timeout: 10000 });
await app.wait(400);
await shot("1-page");
await app.press("id:phone-health");
await app.waitFor("id:health-disconnect", { timeout: 10000 });
await app.wait(500);
await shot("2-health");
await app.back();
await app.wait(500);
await app.press("id:phone-your-data");
await app.waitFor("id:phone-data-privacy", { timeout: 10000 });
await app.wait(500);
await shot("3-your-data");
