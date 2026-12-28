// Brain offers a kind of phone data that is off (--entry ui/fixture/PhoneOfferApp.tsx): its button in the chat, and the
// kind on the Phone page, where the person connects it.
await app.waitFor("id:ask-connect", { timeout: 20000 });
await app.wait(500);
await shot("offer");
await app.press("id:ask-connect");
await app.waitFor("id:phone-wanted-connect", { timeout: 10000 });
await app.wait(600);
await shot("offer-sheet");
