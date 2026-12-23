// What Brain asks in its replies (--entry ui/fixture/AsksApp.tsx): the cards where they were asked, the line of one
// already settled, and their rows in Needs you.
await app.waitFor("id:ask-card", { timeout: 20000 });
await app.wait(500);
if (app.count("id:ask-card") !== 2) throw new Error("two asks are open");
if (app.texts().some((text) => text.includes("mewla-ask"))) throw new Error("a block shows as code");
await shot("asks");
