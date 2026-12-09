// A Work's question with long choices (--entry ui/fixture/WorkChoiceWrapApp.tsx): the answer chips wrap inside the card,
// Chinese and English, the pick kept, short ones unchanged.
await app.waitFor("id:composer", { timeout: 20000 });
await app.host.send("links.open", { url: "mewla://brain/work/w-zh" });
await app.waitFor("id:work-ask", { timeout: 10000 });
await app.wait(500);
await shot("work-zh");
await app.press("id:work-ask >> id:work-pick");
await app.wait(300);
await app.host.send("links.open", { url: "mewla://brain/work/w-en" });
await app.wait(800);
await shot("work-en");
